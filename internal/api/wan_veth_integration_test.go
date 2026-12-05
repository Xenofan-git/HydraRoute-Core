package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/net/proxy"
	"hydraroute.local/core/internal/health"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

// Opt-in: caller MUST run this in a disposable, isolated network namespace.
// The fixture's veth and HTTP target are created and removed by the lab script.
func TestWANVethBalancerRecovery(t *testing.T) {
	binary, target, iface := os.Getenv("HR_TEST_TRIGGER_XRAY"), os.Getenv("HR_TEST_VETH_TARGET"), os.Getenv("HR_TEST_VETH_IFACE")
	if binary == "" || target == "" || iface == "" {
		t.Skip("isolated veth fixture not configured")
	}
	if iface != "hrcwan0" {
		t.Fatal("unexpected fixture interface")
	}
	own, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	host, err := os.Readlink("/proc/1/ns/net")
	if err != nil || own == host {
		t.Fatal("refusing to change interface outside isolated network namespace")
	}
	link := func(state string) {
		t.Helper()
		if out, err := exec.Command("/usr/sbin/ip", "link", "set", "dev", iface, state).CombinedOutput(); err != nil {
			t.Fatalf("link %s: %v: %s", state, err, out)
		}
	}
	freePort := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	apiPort, socksPort := freePort(), freePort()
	for socksPort == apiPort {
		socksPort = freePort()
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(apiPort))
	config := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"api": map[string]any{"tag": "api", "services": []string{"ObservatoryService"}},
		"inbounds": []any{
			map[string]any{"tag": "api-in", "listen": "127.0.0.1", "port": apiPort, "protocol": "dokodemo-door", "settings": map[string]any{"address": "127.0.0.1"}},
			map[string]any{"tag": "socks-in", "listen": "127.0.0.1", "port": socksPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth"}},
		},
		"outbounds": []any{map[string]any{"tag": "blocked", "protocol": "blackhole"}, map[string]any{"tag": "lab-node-a", "protocol": "freedom"}, map[string]any{"tag": "lab-node-b", "protocol": "freedom"}},
		"routing": map[string]any{
			"balancers": []any{map[string]any{"tag": "lab-balancer", "selector": []string{"lab-node-"}, "strategy": map[string]any{"type": "leastPing"}, "fallbackTag": "blocked"}},
			"rules":     []any{map[string]any{"type": "field", "inboundTag": []string{"api-in"}, "outboundTag": "api"}, map[string]any{"type": "field", "inboundTag": []string{"socks-in"}, "balancerTag": "lab-balancer"}},
		},
		"observatory": map[string]any{"subjectSelector": []string{"lab-node-"}, "probeUrl": target, "probeInterval": "180s", "enableConcurrency": true},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := hrruntime.NewSupervisor(binary, filepath.Join(t.TempDir(), "private", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	if err = sup.Prepare(ctx, data); err != nil {
		t.Fatal(err)
	}
	if err = sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sup.Stop(c)
	})
	s := NewWithStateDir(sup, t.TempDir())
	s.observatoryAddress = address
	settings := health.DefaultSettings()
	settings.WANEnabled = true
	adaptive := os.Getenv("HR_TEST_ADAPTIVE") == "1"
	settings.AdaptiveEnabled = adaptive
	if err = s.healthMonitor.Configure(settings); err != nil {
		t.Fatal(err)
	}
	pid := sup.Status().PID
	wait := func(after int64, alive bool) int64 {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
			call, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			states, err := xrayapi.GetOutboundStatus(call, address)
			cancel()
			if err == nil {
				fresh := 0
				var latest int64
				for _, v := range states {
					if (v.Tag == "lab-node-a" || v.Tag == "lab-node-b") && v.Alive == alive && v.LastTryTime > after {
						fresh++
						if v.LastTryTime > latest {
							latest = v.LastTryTime
						}
					}
				}
				if fresh == 2 {
					return latest
				}
			}
			time.Sleep(150 * time.Millisecond)
		}
		t.Fatalf("no fresh observations: alive=%v after=%d", alive, after)
		return 0
	}
	directTransport := &http.Transport{DisableKeepAlives: true}
	defer directTransport.CloseIdleConnections()
	direct := &http.Client{Transport: directTransport, Timeout: 2 * time.Second}
	dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(socksPort)), nil, proxy.Direct)
	if err != nil {
		t.Fatal(err)
	}
	socksTransport := &http.Transport{DisableKeepAlives: true, DialContext: dialer.(proxy.ContextDialer).DialContext}
	defer socksTransport.CloseIdleConnections()
	socks := &http.Client{Transport: socksTransport, Timeout: 3 * time.Second}
	sample := func(want int) {
		t.Helper()
		n := probeWAN(ctx, direct, []string{target})
		if n != want {
			t.Fatalf("direct sample=%d want=%d", n, want)
		}
		s.applyWANResult(ctx, settings, n, 1)
	}
	checkSOCKS := func(want bool) {
		t.Helper()
		res, err := socks.Get(target)
		ok := err == nil && res.StatusCode >= 200 && res.StatusCode < 300
		if res != nil {
			res.Body.Close()
		}
		if ok != want {
			t.Fatalf("SOCKS success=%v want=%v error=%v", ok, want, err)
		}
	}
	assertMode := func(want string, paused bool) {
		t.Helper()
		s.updateAdaptiveSchedule(ctx, settings)
		state, err := xrayapi.GetProbeSchedule(ctx, address)
		if err != nil || s.adaptive.mode != want || state.Paused != paused || state.LeaseRemaining <= 0 {
			t.Fatalf("mode=%s want=%s schedule=%+v err=%v", s.adaptive.mode, want, state, err)
		}
		t.Logf("adaptive mode=%s paused=%t interval=%s", want, paused, state.Interval)
	}
	first := wait(0, true)
	sample(1)
	if adaptive {
		assertMode("normal", false)
	}
	checkSOCKS(true)
	t.Logf("UP: both subjects alive, SOCKS success, PID=%d", pid)
	time.Sleep(1100 * time.Millisecond)
	link("down")
	sample(0)
	sample(0)
	if s.wanHealth.snapshot(settings).State != "degraded" {
		t.Fatal("WAN not degraded")
	}
	checkSOCKS(false)
	// Explicit fixture-only probe to establish both subjects dead before restoration.
	if err = xrayapi.TriggerProbe(ctx, address); err != nil {
		t.Fatal(err)
	}
	dead := wait(first, false)
	if adaptive {
		assertMode("offline", true)
		assertMode("offline", true)
	}
	t.Logf("DOWN: both subjects dead, SOCKS failed, observation=%d", dead)
	time.Sleep(1100 * time.Millisecond)
	link("up")
	sample(1)
	if adaptive {
		if !s.wanHealth.early {
			t.Fatal("first WAN success not queued")
		}
		// First success must already initiate the tracked round, before threshold 2.
		_ = wait(dead, true)
		waitForTrackedWANEvent(t, s)
	}
	if s.wanHealth.snapshot(settings).State != "degraded" {
		t.Fatal("premature recovery")
	}
	sample(1)
	fresh := wait(dead, true)
	checkSOCKS(true)
	sample(1)
	if sup.Status().PID != pid {
		t.Fatal("Xray restarted")
	}
	waitForTrackedWANEvent(t, s)
	if adaptive {
		assertMode("normal", false)
		settings.AdaptiveEnabled = false
		if err = s.healthMonitor.Configure(settings); err != nil {
			t.Fatal(err)
		}
		s.updateAdaptiveSchedule(ctx, settings)
		state, err := xrayapi.GetProbeSchedule(ctx, address)
		if err != nil || state.Paused || state.LeaseRemaining != 0 || state.Interval != 180*time.Second {
			t.Fatal("disable did not release", state, err)
		}
	}
	counts := map[string]int{}
	for _, event := range s.events.List(100, 0) {
		counts[event.Type]++
	}
	for _, kind := range []string{"wan_unreachable", "wan_recovered", "observatory_probe_queued"} {
		if counts[kind] != 1 {
			t.Fatalf("event %s count=%d", kind, counts[kind])
		}
	}
	if os.Getenv("HR_TEST_TRACKED") == "1" && counts["observatory_probe_completed"] != 1 {
		t.Fatal("invalid tracked completion count")
	}
	t.Logf("RESTORED: both subjects alive, SOCKS success, observation=%d, unchanged PID=%d, exact event counts", fresh, pid)
}
