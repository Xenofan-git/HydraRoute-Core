package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/compiler"
)

// This acceptance test uses only synthetic categories and local HTTP traffic.
// The existing upstream fixture receives only localhost or loopback addresses.
func TestXrayMixedRoutingLoopback(t *testing.T) {
	runMixedRoutingLoopback(t, false, "")
}
func TestXrayIPIfNonMatchCatchallLoopback(t *testing.T) {
	runMixedRoutingLoopback(t, true, "IPIfNonMatch")
}
func TestXrayAutomaticIPLoopback(t *testing.T) {
	runMixedRoutingLoopback(t, true, "")
}
func TestXrayIPOnDemandLoopback(t *testing.T) {
	runMixedRoutingLoopback(t, true, "IPOnDemand")
}
func TestXrayAsIsLoopback(t *testing.T) {
	runMixedRoutingLoopback(t, true, "AsIs")
}
func runMixedRoutingLoopback(t *testing.T, ipOnly bool, strategy string) {
	if os.Getenv("HRCORE_XRAY_INTEGRATION") != "1" {
		t.Skip("set HRCORE_XRAY_INTEGRATION=1")
	}
	binary := os.Getenv("XRAY_BINARY")
	if binary == "" {
		t.Fatal("XRAY_BINARY is required")
	}
	probe := newProbeServer()
	defer probe.http.Close()
	upstream := startSOCKSUpstream(t, 0)
	localHTTP := func(host string) *httptest.Server {
		t.Helper()
		listener, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
		_ = server.Listener.Close()
		server.Listener = listener
		server.Start()
		t.Cleanup(server.Close)
		return server
	}
	direct := localHTTP("127.0.0.2")
	blocked := localHTTP("127.0.0.3")

	// Reserve the API port before launching, and never reuse an occupied port.
	ln, err := net.Listen("tcp", "127.0.0.1:16285")
	if err != nil {
		t.Skipf("test API port unavailable: %v", err)
	}
	_ = ln.Close()
	profilePort, sharedPort := freeTCPPort(t), freeTCPPort(t)
	for profilePort == sharedPort || sharedPort == xrayAPIPort || profilePort == xrayAPIPort {
		profilePort, sharedPort = freeTCPPort(t), freeTCPPort(t)
	}
	node, _ := json.Marshal(map[string]any{"protocol": "socks", "settings": map[string]any{"servers": []any{map[string]any{"address": "127.0.0.1", "port": upstream.listener.Addr().(*net.TCPAddr).Port}}}})
	req := compiler.CompileRequest{
		Profiles: []compiler.Profile{{ID: "local", Enabled: true, Port: profilePort, Strategy: "random", Nodes: []compiler.Node{{Key: "loopback", Outbound: node}}}},
		Routing: &compiler.RoutingConfig{Enabled: true, Port: sharedPort, DefaultAction: "block", Rules: []compiler.RoutingRule{
			{ID: "first", Name: "First", Enabled: true, MatchType: "mixed", Values: []string{"geosite:test", "127.0.0.1/32"}, Action: "profile", ProfileID: "local"},
			{ID: "later", Name: "Later", Enabled: true, MatchType: "domain", Values: []string{"full:localhost"}, Action: "block"},
			{ID: "direct", Name: "Direct", Enabled: true, MatchType: "ip", Values: []string{"127.0.0.2/32"}, Action: "direct"},
			{ID: "disabled", Name: "Disabled", Enabled: false, MatchType: "ip", Values: []string{"127.0.0.3/32"}, Action: "direct"},
		}},
	}
	req.Routing.DomainStrategy = strategy
	if ipOnly {
		req.Routing.Rules[0].MatchType = "ip"
		req.Routing.Rules[0].Values = []string{"127.0.0.1/32"}
		req.Routing.Rules[1].Enabled = false
	}
	data, err := compiler.Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err = json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if ipOnly {
		// Explicit local static answer; no dependence on external DNS.
		cfg["dns"] = map[string]any{"hosts": map[string]any{"localhost": "127.0.0.1"}}
	}
	// The probe target is replaced only in the isolated fixture, never in the product.
	cfg["observatory"].(map[string]any)["probeUrl"] = probe.http.URL + "/probe"
	cfg["observatory"].(map[string]any)["probeInterval"] = "60s"
	dir := t.TempDir()
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	item := append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 3), field(2, []byte("localhost"))...)
	geo := field(1, append(field(1, []byte("TEST")), field(2, item)...))
	if err = os.WriteFile(filepath.Join(dir, "geosite.dat"), geo, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	data, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "XRAY_LOCATION_ASSET="+dir)
	validation := exec.Command(binary, "run", "-test", "-config", path)
	validation.Env = env
	if out, err := validation.CombinedOutput(); err != nil {
		t.Fatalf("native validation: %v %s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-config", path)
	cmd.Env = env
	log, err := os.Create(filepath.Join(dir, "runtime.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", sharedPort), 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			out, _ := os.ReadFile(log.Name())
			t.Fatalf("listener unavailable: %s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// HTTP via SOCKS with remote hostname preserved. All addresses are localhost.
	ask := func(port uint16, target string, viaProfile, wantBlocked bool) {
		t.Helper()
		proxy, _ := url.Parse(fmt.Sprintf("socks5h://127.0.0.1:%d", port))
		tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
		before := upstream.userHits.Load()
		r, err := client.Get(target)
		if wantBlocked {
			if err == nil {
				_ = r.Body.Close()
				t.Fatalf("unexpected success: %d", r.StatusCode)
			}
			if upstream.userHits.Load() != before {
				t.Fatal("blocked request reached profile")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		wantHits := before
		if viaProfile {
			wantHits++
		}
		if r.StatusCode != 204 || upstream.userHits.Load() != wantHits {
			t.Fatalf("expected local profile route: HTTP %d, hits before=%d after=%d", r.StatusCode, before, upstream.userHits.Load())
		}
	}
	ask(sharedPort, probe.http.URL+"/user", true, false)
	hostURL := strings.Replace(probe.http.URL, "127.0.0.1", "localhost", 1) + "/user"
	if ipOnly {
		// Current Xray IPIfNonMatch semantics: explicit catch-all wins before
		// the second DNS-resolution pass. Document, do not silently alter it.
		if strategy == "IPOnDemand" || strategy == "" {
			ask(sharedPort, hostURL, true, false)
			t.Log("PASS IPOnDemand: native Xray uses local DNS answer before catch-all")
		} else {
			ask(sharedPort, hostURL, false, true)
			t.Log("PASS expected non-resolution behavior:", strategy)
		}
		ask(profilePort, hostURL, true, false)
	} else {
		ask(sharedPort, strings.Replace(probe.http.URL, "127.0.0.1", "localhost", 1)+"/user", true, false)
	}
	ask(profilePort, probe.http.URL+"/user", true, false)
	ask(sharedPort, direct.URL+"/user", false, false)
	ask(sharedPort, blocked.URL+"/user", false, true)
	ask(profilePort, blocked.URL+"/user", true, false)
	if !ipOnly {
		t.Log("PASS literal IP union, GeoSite exact host, earlier rule precedence, DIRECT, disabled rule, default BLOCK, independent profile listener; all traffic loopback")
	}
}
