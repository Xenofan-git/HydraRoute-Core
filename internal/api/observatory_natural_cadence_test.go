package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"hydraroute.local/core/internal/health"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

// The HTTP destination is local to the existing fixture. No host network
// changes, public controls, production processes, or accelerated due times.
func testNaturalCadence(t *testing.T, ctx context.Context, s *Server, sup *hrruntime.Supervisor, cfg health.Settings, address, target string, online *atomic.Bool, hits *atomic.Int64) {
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
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Second}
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
	wait := func(label string, timeout time.Duration, f func() bool) {
		t.Helper()
		until := time.Now().Add(timeout)
		for time.Now().Before(until) && ctx.Err() == nil {
			if f() {
				t.Logf("%s at %.1fs, requests=%d, direct=%d, PID=%d", label, time.Since(start).Seconds(), hits.Load(), controls.Load(), sup.Status().PID)
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("%s: %+v", label, read())
	}
	// Start with all local endpoints unavailable, then hold offline for the actual
	// 60-second sentinel cadence. Direct requests share the HTTP hit counter.
	wait("offline", 30*time.Second, func() bool { return read()["mode"] == "offline" })
	before := time.Now()
	base := hits.Load() - controls.Load()
	wait("natural sentinel and renewed lease", 90*time.Second, func() bool {
		d := read()
		return time.Since(before) > 45*time.Second && d["paused"] == true && d["managed"] == true && count("adaptive_sentinel_completed") >= 1
	})
	if n := hits.Load() - controls.Load() - base; n != 2 {
		t.Fatal("unexpected proxy requests while paused", n)
	}
	if sup.Status().PID != pid {
		t.Fatal("unexpected restart")
	}
	// Recover and then repeat a local service outage. No forced probe requests.
	online.Store(true)
	wait("first recovery", 25*time.Second, func() bool { return read()["mode"] == "normal" && count("observatory_probe_completed") == 1 })
	online.Store(false)
	wait("second offline", 45*time.Second, func() bool { return read()["mode"] == "offline" })
	online.Store(true)
	wait("second recovery", 25*time.Second, func() bool { return read()["mode"] == "normal" && count("observatory_probe_completed") == 2 })
	if sup.Status().PID != pid {
		t.Fatal("unexpected restart")
	}
	if count("wan_recovered") != 2 || count("observatory_probe_queued") != 2 {
		t.Fatal("unexpected events", count("wan_recovered"), count("observatory_probe_queued"))
	}
	st, err := xrayapi.GetProbeSchedule(ctx, address)
	if err != nil || st.Paused || st.LeaseRemaining <= 0 {
		t.Fatal(st, err)
	}
	if os.Getenv("HR_TEST_ROUND_STATUS") == "1" {
		d := read()
		r, ok := d["round"].(map[string]any)
		if !ok || r["measured"] != float64(6) || r["alive"] != float64(6) || d["classification_source"] != "full_round" {
			t.Fatal("atomic telemetry missing", d)
		}
	}
	cancel()
	<-done
	flush, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := s.diagnostics.Close(flush); err != nil {
		t.Fatal(err)
	}
	ds := s.diagnostics.Status()
	if ds.Dropped != 0 || ds.WriteErrors != 0 || ds.Pending != 0 {
		t.Fatal(ds)
	}
	records, err := s.diagnostics.Recent(200)
	if err != nil {
		t.Fatal(err)
	}
	samples := 0
	var peakRSS uint64
	var peakCPU float64
	for _, r := range records {
		if r.Kind == "health_sample" {
			var d diagnosticHealthSample
			if json.Unmarshal(r.Data, &d) != nil {
				t.Fatal("invalid sample")
			}
			samples++
			if d.XrayRSSBytes > peakRSS {
				peakRSS = d.XrayRSSBytes
			}
			if d.CPUPercent != nil && *d.CPUPercent > peakCPU {
				peakCPU = *d.CPUPercent
			}
		}
	}
	if samples < 10 || peakRSS == 0 {
		t.Fatal("missing diagnostic samples", samples, peakRSS)
	}
	t.Logf("natural cadence PASS: two recoveries; same PID=%d, samples=%d, peak RSS=%d bytes, peak host CPU=%.1f%%, async journal drained without losses", pid, samples, peakRSS, peakCPU)
}
