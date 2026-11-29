package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"hydraroute.local/core/internal/health"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

// Opt-in soak on local test endpoints only. Models loss of LTE data-plane
// reachability using connection resets and nonresponsive HTTP endpoints.
// No modem, host interface, routes, firewall or external service is modified.
func testLTESoak(t *testing.T, ctx context.Context, s *Server, sup *hrruntime.Supervisor, cfg health.Settings, address, target string, online, stall *atomic.Bool, hits *atomic.Int64, nodes int) {
	t.Helper()
	cfg.NormalSeconds = 30
	cfg.DegradedSeconds = 10
	cfg.ProxiesSeconds = 5
	cfg.OfflineSeconds = 5
	cfg.IntervalSeconds = 5
	cfg.TimeoutSeconds = 2
	cfg.ControlIDs = "yandex"
	if err := s.healthMonitor.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	var controls atomic.Int64
	tr := &http.Transport{DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: time.Second}
	s.wanControlProbe = func(c context.Context, _ health.Control) bool {
		controls.Add(1)
		return probeWAN(c, client, []string{target}) == 1
	}
	if err := s.diagnostics.SetExtended(true); err != nil {
		t.Fatal(err)
	}
	s.diagnostics.StartAsync()
	c, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.runHealthMonitor(c) }()
	defer func() {
		cancel()
		<-done
		flush, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = s.diagnostics.Close(flush)
	}()
	pid := sup.Status().PID
	start := time.Now()
	read := func() map[string]any {
		w := httptest.NewRecorder()
		s.smartHealthEndpoint(w, localGet("/v1/health/smart"))
		var d map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return d
	}
	count := func(kind string) int {
		n := 0
		for _, e := range s.events.List(500, 0) {
			if e.Type == kind {
				n++
			}
		}
		return n
	}
	wait := func(label string, timeout time.Duration, f func(map[string]any) bool) {
		t.Helper()
		until := time.Now().Add(timeout)
		for time.Now().Before(until) && ctx.Err() == nil {
			d := read()
			if sup.Status().PID != pid || !sup.Status().Running {
				t.Fatal("unexpected Xray restart", pid, sup.Status())
			}
			if f(d) {
				t.Logf("%s at %.1fs; PID=%d; proxy requests=%d; WAN checks=%d", label, time.Since(start).Seconds(), pid, hits.Load()-controls.Load(), controls.Load())
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("%s timeout: %+v", label, read())
	}
	normal := func(d map[string]any) bool {
		r, ok := d["round"].(map[string]any)
		return d["mode"] == "normal" && d["healthy"] == float64(nodes) && d["managed"] == true && d["classification_source"] == "full_round" && ok && r["measured"] == float64(nodes) && r["alive"] == float64(nodes)
	}
	offline := func(d map[string]any) bool {
		r, ok := d["round"].(map[string]any)
		return d["mode"] == "offline" && d["paused"] == true && d["managed"] == true && d["classification_source"] == "full_round" && ok && r["measured"] == float64(nodes) && r["alive"] == float64(0)
	}
	wait("initial normal", 30*time.Second, normal)
	// Exactly one observed negative WAN sample: recover before the second.
	lostBefore := count("wan_unreachable")
	online.Store(false)
	wait("single failed WAN sample", 10*time.Second, func(d map[string]any) bool { return d["wan_positive"] == float64(0) })
	online.Store(true)
	wait("transient failure cleared", 35*time.Second, normal)
	if count("wan_unreachable") != lostBefore {
		t.Fatal("single failure incorrectly confirmed outage")
	}
	t.Log("PASS transient interruption did not confirm WAN loss")
	for cycle := 1; cycle <= 4; cycle++ {
		stalled := cycle == 3
		stall.Store(stalled)
		online.Store(false)
		outage := time.Now()
		wait("confirmed offline", 65*time.Second, offline)
		t.Logf("cycle %d outage detection %.2fs; stalled=%v", cycle, time.Since(outage).Seconds(), stalled)
		if cycle == 1 {
			base := hits.Load() - controls.Load()
			sentinelBase := count("adaptive_sentinel_completed")
			hold := time.Now()
			wait("two natural sentinel checks", 145*time.Second, func(d map[string]any) bool {
				return offline(d) && count("adaptive_sentinel_completed") >= sentinelBase+2
			})
			if delta := hits.Load() - controls.Load() - base; delta != 4 {
				t.Fatal("unexpected proxy probes during pause", delta)
			}
			t.Logf("PASS prolonged offline %.2fs, 4 proxy requests, lease renewed", time.Since(hold).Seconds())
		}
		baseRecovery := hits.Load() - controls.Load()
		online.Store(true)
		stall.Store(false)
		recovery := time.Now()
		wait("confirmed normal and full refresh", 30*time.Second, func(d map[string]any) bool { return normal(d) && count("observatory_probe_completed") == cycle })
		if delta := hits.Load() - controls.Load() - baseRecovery; delta != int64(nodes) {
			t.Fatalf("cycle %d expected exactly %d recovery requests, got %d", cycle, nodes, delta)
		}
		t.Logf("cycle %d recovery %.2fs; exactly %d requests", cycle, time.Since(recovery).Seconds(), nodes)
	}
	if count("wan_unreachable") != 4 || count("wan_recovered") != 4 || count("observatory_probe_queued") != 4 {
		t.Fatal("unexpected recovery counters", count("wan_unreachable"), count("wan_recovered"), count("observatory_probe_queued"))
	}
	st, err := xrayapi.GetProbeSchedule(ctx, address)
	if err != nil || st.Paused || st.LeaseRemaining <= 0 {
		t.Fatal(st, err)
	}
	cancel()
	<-done
	flush, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := s.diagnostics.Close(flush); err != nil {
		t.Fatal(err)
	}
	records, err := s.diagnostics.Recent(200)
	if err != nil {
		t.Fatal(err)
	}
	var minRSS, maxRSS, firstRSS, lastRSS uint64
	var maxCPU float64
	samples := 0
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if r.Kind != "health_sample" {
			continue
		}
		var d diagnosticHealthSample
		if json.Unmarshal(r.Data, &d) != nil {
			t.Fatal("invalid sample")
		}
		samples++
		if d.XrayRSSBytes > 0 {
			if firstRSS == 0 {
				firstRSS = d.XrayRSSBytes
			}
			lastRSS = d.XrayRSSBytes
			if minRSS == 0 || d.XrayRSSBytes < minRSS {
				minRSS = d.XrayRSSBytes
			}
			if d.XrayRSSBytes > maxRSS {
				maxRSS = d.XrayRSSBytes
			}
		}
		if d.CPUPercent != nil && *d.CPUPercent > maxCPU {
			maxCPU = *d.CPUPercent
		}
	}
	if samples < 25 || maxRSS == 0 {
		t.Fatal("missing diagnostics", samples, maxRSS)
	}
	ds := s.diagnostics.Status()
	if ds.WriteErrors != 0 || ds.Dropped != 0 || ds.Pending != 0 {
		t.Fatal("diagnostic write issues", ds)
	}
	t.Logf("LTE SOAK PASS: nodes=%d duration=%.2fs outages=4 recoveries=4 unchanged PID=%d samples=%d RSS first/min/max/last=%d/%d/%d/%d host CPU peak=%.1f%% write_errors=%d dropped=%d async queue drained", nodes, time.Since(start).Seconds(), pid, samples, firstRSS, minRSS, maxRSS, lastRSS, maxCPU, ds.WriteErrors, ds.Dropped)
}
