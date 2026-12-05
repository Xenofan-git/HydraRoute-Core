package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/proxy"
	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/profiles"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

// Opt-in real Xray fixture: all application and probe traffic remains on
// loopback. Test the actual retained outbound, not just cached alive flags.
func TestRealSubscriptionHandoffLifecycle(t *testing.T) {
	binary := os.Getenv("HR_TEST_HANDOFF_XRAY")
	if binary == "" {
		t.Skip("isolated handoff Xray fixture not configured")
	}
	for _, strategy := range []string{"leastPing", "random", "roundRobin"} {
		t.Run(strategy, func(t *testing.T) { runRealSubscriptionHandoffLifecycle(t, binary, strategy) })
	}
}

func runRealSubscriptionHandoffLifecycle(t *testing.T, binary, originalStrategy string) {
	var available atomic.Bool
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Fixture-Node", "old")
		w.WriteHeader(204)
	}))
	defer old.Close()
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !available.Load() {
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = c.Close()
			}
			return
		}
		w.Header().Set("X-Fixture-Node", "new")
		w.WriteHeader(204)
	}))
	defer next.Close()
	listen := func() net.Listener {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	a, b := listen(), listen()
	apiPort, profilePort := a.Addr().(*net.TCPAddr).Port, b.Addr().(*net.TCPAddr).Port
	a.Close()
	b.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", apiPort)
	proxyAddr := fmt.Sprintf("127.0.0.1:%d", profilePort)
	build := func(key, target, strategy string) []byte {
		outbound, _ := json.Marshal(map[string]any{"protocol": "freedom", "settings": map[string]any{"redirect": strings.TrimPrefix(target, "http://")}})
		result, err := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "pool", Enabled: true, Port: uint16(profilePort), Strategy: strategy, Nodes: []compiler.Node{{Key: key, Outbound: outbound}}}}})
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]any
		if err = json.Unmarshal(result, &config); err != nil {
			t.Fatal(err)
		}
		for _, raw := range config["inbounds"].([]any) {
			in := raw.(map[string]any)
			if in["tag"] == "hr_api_in" {
				in["port"] = apiPort
			}
		}
		obs := config["observatory"].(map[string]any)
		obs["probeUrl"] = old.URL
		obs["probeInterval"] = "180s"
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	previous, replacement := build("old", old.URL, originalStrategy), build("new", next.URL, originalStrategy)
	oldTag, newTag := compiler.OutboundTag("pool", "old"), compiler.OutboundTag("pool", "new")
	sup, err := hrruntime.NewSupervisor(binary, filepath.Join(t.TempDir(), "private", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err = sup.Prepare(ctx, previous); err != nil {
		t.Fatal(err)
	}
	if err = sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = sup.Stop(c)
	})
	dir := filepath.Join(t.TempDir(), "state")
	s := NewWithStateDir(sup, dir)
	s.observatoryAddress = addr
	waitRound := func(after uint64, tag string, wantAlive bool) xrayapi.RoundStatus {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			r, e := xrayapi.GetRoundStatus(ctx, addr)
			if e == nil && r.Sequence > after {
				measured, alive := false, false
				for _, v := range r.Measured {
					if v == tag {
						measured = true
					}
				}
				for _, v := range r.Alive {
					if v == tag {
						alive = true
					}
				}
				if measured && alive == wantAlive {
					return r
				}
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("round not observed: tag=%s alive=%t", tag, wantAlive)
		return xrayapi.RoundStatus{}
	}
	request := func(want string) {
		t.Helper()
		d, e := proxy.SOCKS5("tcp", proxyAddr, nil, proxy.Direct)
		if e != nil {
			t.Fatal(e)
		}
		dial, ok := d.(proxy.ContextDialer)
		if !ok {
			t.Fatal("context dialer missing")
		}
		tr := &http.Transport{DialContext: dial.DialContext, DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
		resp, e := client.Get(old.URL)
		if e != nil {
			t.Fatal(e)
		}
		resp.Body.Close()
		if got := resp.Header.Get("X-Fixture-Node"); got != want {
			t.Fatalf("routed through %q, want %q", got, want)
		}
	}
	trigger := func() {
		t.Helper()
		if _, e := xrayapi.TriggerProbeTracked(ctx, addr); e != nil {
			t.Fatal(e)
		}
	}
	_ = waitRound(0, oldTag, true)
	request("old")
	prepared, records, err := s.stageSubscriptionHandoffs(ctx, previous, replacement, []profiles.Profile{{ID: "pool", Enabled: true}})
	if err != nil || len(records) != 1 {
		t.Fatal(err, len(records))
	}
	if err = saveHandoffRecords(dir, records); err != nil {
		t.Fatal(err)
	}
	if err = sup.ValidateCandidate(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	if err = sup.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err = sup.Prepare(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	if err = sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	hold := records[0].RetainedTag
	r := waitRound(0, newTag, false)
	request("old")
	s.pollSubscriptionHandoffs(ctx)
	trigger()
	r = waitRound(r.Sequence, newTag, false)
	s.pollSubscriptionHandoffs(ctx)
	request("old")
	if pending, e := s.activeHandoffs(); e != nil || len(pending) != 1 {
		t.Fatal("reserve lost during failure", e)
	}
	t.Log("PASS real Xray serves old outbound while new pool fails")
	// Restart both runtime and Core's coordinator while reserve is pending.
	if err = sup.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err = sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s = NewWithStateDir(sup, dir)
	s.observatoryAddress = addr
	r = waitRound(0, newTag, false)
	s.pollSubscriptionHandoffs(ctx)
	request("old")
	if pending, e := s.activeHandoffs(); e != nil || len(pending) != 1 || pending[0].RetainedTag != hold {
		t.Fatal("restart lost reserve", e)
	}
	t.Log("PASS retained fallback and metadata survive runtime/coordinator restart")
	available.Store(true)
	trigger()
	r = waitRound(r.Sequence, newTag, true)
	s.pollSubscriptionHandoffs(ctx)
	s.pollSubscriptionHandoffs(ctx)
	if pending, e := s.activeHandoffs(); e != nil || len(pending) != 1 {
		t.Fatal("one cycle or duplicate polling removed reserve", e)
	}
	trigger()
	r = waitRound(r.Sequence, newTag, true)
	s.pollSubscriptionHandoffs(ctx)
	if pending, e := s.activeHandoffs(); e != nil || len(pending) != 0 {
		t.Fatal("confirmed handoff not finalized", e)
	}
	final, err := sup.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(final), hold) {
		t.Fatal("retained outbound still present")
	}
	c, err := decodeHandoffConfig(final)
	if err != nil {
		t.Fatal(err)
	}
	var strategy struct{ Type string }
	_ = json.Unmarshal(c.balancers[0]["strategy"], &strategy)
	if strategy.Type != originalStrategy || handoffString(c.balancers[0]["fallbackTag"]) != newTag {
		t.Fatal("original strategy/new fallback not restored")
	}
	_ = waitRound(0, newTag, true)
	request("new")
	t.Log("PASS two distinct successful cycles remove reserve and restore original strategy; new outbound serves requests")
}
