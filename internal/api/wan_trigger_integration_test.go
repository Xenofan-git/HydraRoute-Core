package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"hydraroute.local/core/internal/health"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

// Opt-in integration fixture: real patched Xray, private state, loopback only.
// No public resources or production services are contacted.
func TestWANRecoveryTriggersRealXray(t *testing.T) {
	binary := os.Getenv("HR_TEST_TRIGGER_XRAY")
	if binary == "" {
		t.Skip("HR_TEST_TRIGGER_XRAY not set")
	}
	var hits atomic.Int64
	gate := make(chan struct{})
	var gateClosed atomic.Bool
	release := func() {
		if gateClosed.CompareAndSwap(false, true) {
			close(gate)
		}
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 6 && os.Getenv("HR_TEST_TRACKED") == "1" {
			select {
			case <-gate:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(204)
	}))
	defer target.Close()
	defer release()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	config := map[string]any{
		"log":         map[string]any{"loglevel": "warning"},
		"api":         map[string]any{"tag": "api", "services": []string{"ObservatoryService"}},
		"inbounds":    []any{map[string]any{"tag": "api-in", "listen": "127.0.0.1", "port": port, "protocol": "dokodemo-door", "settings": map[string]any{"address": "127.0.0.1"}}},
		"outbounds":   []any{map[string]any{"tag": "lab-node-a", "protocol": "freedom"}, map[string]any{"tag": "lab-node-b", "protocol": "freedom"}},
		"routing":     map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"api-in"}, "outboundTag": "api"}}},
		"observatory": map[string]any{"subjectSelector": []string{"lab-node-a", "lab-node-b"}, "probeUrl": target.URL, "probeInterval": "180s", "enableConcurrency": true},
	}
	data, _ := json.Marshal(config)
	sup, err := hrruntime.NewSupervisor(binary, filepath.Join(t.TempDir(), "private", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = sup.Prepare(ctx, data); err != nil {
		t.Fatal(err)
	}
	if err = sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sup.Stop(stop)
	})
	s := NewWithStateDir(sup, t.TempDir())
	s.observatoryAddress = address
	settings := health.DefaultSettings()
	settings.WANEnabled = true
	settings.AdaptiveEnabled = false
	if err = s.healthMonitor.Configure(settings); err != nil {
		t.Fatal(err)
	}
	pid := sup.Status().PID
	wait := func(after int64) int64 {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			call, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			states, err := xrayapi.GetOutboundStatus(call, address)
			cancel()
			if err == nil {
				fresh := 0
				var newest int64
				for _, v := range states {
					if (v.Tag == "lab-node-a" || v.Tag == "lab-node-b") && v.Alive && v.LastTryTime > after {
						fresh++
						if v.LastTryTime > newest {
							newest = v.LastTryTime
						}
					}
				}
				if fresh == 2 {
					return newest
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("no fresh observation after %d; HTTP hits=%d", after, hits.Load())
		return 0
	}
	first := wait(0)
	// Ensure Xray's second-resolution observation timestamp can advance.
	time.Sleep(1100 * time.Millisecond)
	s.applyWANResult(ctx, settings, 3, 3)
	s.applyWANResult(ctx, settings, 0, 3)
	s.applyWANResult(ctx, settings, 0, 3)
	if s.wanHealth.snapshot(settings).State != "degraded" {
		t.Fatal("WAN not degraded")
	}
	s.applyWANResult(ctx, settings, 1, 3)
	if hits.Load() != 2 {
		t.Fatal("premature trigger")
	}
	s.applyWANResult(ctx, settings, 1, 3)
	second := wait(first)
	if second <= first || hits.Load() != 4 || sup.Status().PID != pid {
		t.Fatalf("unexpected fresh probe/PID: %d -> %d; hits=%d; pid=%d", first, second, hits.Load(), sup.Status().PID)
	}
	s.applyWANResult(ctx, settings, 1, 3)
	time.Sleep(300 * time.Millisecond)
	if hits.Load() != 4 {
		t.Fatal("duplicate trigger")
	}
	waitForTrackedWANEvent(t, s)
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
	t.Logf("confirmed recovery: observation %d -> %d, hits=%d, unchanged PID=%d", first, second, hits.Load(), pid)
	if os.Getenv("HR_TEST_TRACKED") != "1" {
		if counts["observatory_probe_unverifiable"] != 1 || counts["observatory_probe_completed"] != 0 {
			t.Fatal("legacy compatibility incorrectly certified completion")
		}
		return
	}
	previous, _, err := xrayapi.GetProbeProgress(ctx, address)
	if err != nil || previous == 0 {
		t.Fatal(previous, err)
	}
	ticket, err := xrayapi.TriggerProbeTracked(ctx, address)
	if err != nil || ticket <= previous {
		t.Fatal(ticket, err)
	}
	for deadline := time.Now().Add(3 * time.Second); hits.Load() < 6 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() != 6 {
		t.Fatal("second tracked round did not start")
	}
	time.Sleep(100 * time.Millisecond)
	if done, _, err := xrayapi.GetProbeProgress(ctx, address); err != nil || done >= ticket {
		t.Fatal("partially finished round certified", done, err)
	}
	release()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		done, tags, err := xrayapi.GetProbeProgress(ctx, address)
		if err == nil && done >= ticket {
			if !completedExpectedTags(map[string]bool{"lab-node-a": true, "lab-node-b": true}, tags) || sup.Status().PID != pid {
				t.Fatal("wrong completed subjects or PID")
			}
			t.Logf("tracked round %d confirmed only after gated subject finished; previous=%d", ticket, previous)
			s.wanHealth.mu.Lock()
			epoch := s.wanHealth.epoch
			s.wanHealth.mu.Unlock()
			expected := map[string]bool{"lab-node-a": true, "lab-node-b": true}
			s.verifyObservatoryRoundWithin(ctx, settings, pid, epoch, address, ticket+1, expected, 200*time.Millisecond)
			s.verifyObservatoryRoundWithin(ctx, settings, pid, epoch, address, ticket, map[string]bool{"missing-node": true}, time.Second)
			s.wanHealth.mu.Lock()
			s.wanHealth.epoch++
			s.wanHealth.mu.Unlock()
			// A previous generation must never emit a new completion event.
			s.verifyObservatoryRoundWithin(ctx, settings, pid, epoch, address, ticket, expected, time.Second)
			counts := map[string]int{}
			for _, e := range s.events.List(100, 0) {
				counts[e.Type]++
			}
			for _, kind := range []string{"observatory_probe_timeout", "observatory_probe_incomplete", "observatory_probe_completed"} {
				if counts[kind] != 1 {
					t.Fatalf("event %s count=%d", kind, counts[kind])
				}
			}
			t.Log("timeout, wrong subject set and obsolete generation handled without false completion")

			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("gated round never completed")
}
