package api

import (
	"hydraroute.local/core/internal/health"
	"hydraroute.local/core/internal/xrayapi"
	"testing"
	"time"
)

func TestAdaptiveModes(t *testing.T) {
	for _, tc := range []struct {
		previous, wan       string
		raw, start, recover bool
		alive, known, total int
		want                string
	}{
		{"", "healthy", true, false, false, 8, 10, 10, "normal"},
		{"", "healthy", true, false, false, 4, 10, 10, "degraded"},
		{"", "healthy", true, false, false, 8, 8, 10, "degraded"},
		{"", "healthy", true, false, false, 0, 10, 10, "proxies_unavailable"},
		{"", "degraded", false, false, false, 0, 10, 10, "offline"},
		{"", "degraded", false, false, false, 1, 10, 10, "direct_limited"},
		{"", "degraded", false, false, false, 0, 9, 10, "unknown"},
		{"", "degraded", false, true, false, 0, 0, 10, "starting"},
		{"offline", "degraded", false, false, false, 0, 0, 10, "offline"},
		{"offline", "degraded", true, false, true, 0, 10, 10, "recovering"},
		{"offline", "degraded", true, false, false, 0, 0, 10, "unknown"},
		{"offline", "degraded", false, false, false, 0, 0, 0, "unknown"},
	} {
		if got := adaptiveMode(tc.previous, tc.wan, tc.raw, tc.start, tc.recover, tc.alive, tc.known, tc.total); got != tc.want {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}
func TestAdaptiveFreshCounts(t *testing.T) {
	now := time.Unix(1000, 0)
	items := []xrayapi.OutboundStatus{{Tag: "a", Alive: true, LastTryTime: 990}, {Tag: "a", Alive: false, LastTryTime: 980}, {Tag: "b", Alive: false, LastTryTime: 100}, {Tag: "c", Alive: true, LastTryTime: 1001}, {Tag: "unknown", Alive: true, LastTryTime: 999}, {Tag: "d", Alive: false, LastTryTime: 999}}
	alive, known := adaptiveCounts(map[string]bool{"a": true, "b": true, "c": true, "d": true}, items, now, 100*time.Second)
	if alive != 1 || known != 2 {
		t.Fatal(alive, known)
	}
}
func TestAdaptiveEarlyRecoveryNoDuplicate(t *testing.T) {
	cfg := health.DefaultSettings()
	cfg.WANEnabled = true
	cfg.AdaptiveEnabled = true
	var w wanRecovery
	w.observe(cfg, 1, 3)
	w.observe(cfg, 0, 3)
	w.observe(cfg, 0, 3)
	_, recovered := w.observe(cfg, 1, 3)
	if recovered || !w.wantsTrigger() {
		t.Fatal("first success did not queue")
	}
	w.finishTrigger(nil)
	_, recovered = w.observe(cfg, 1, 3)
	if !recovered || w.wantsTrigger() {
		t.Fatal("duplicate on confirmed recovery")
	}
	cfg.WANEnabled = false
	if cfg.Validate() == nil {
		t.Fatal("invalid settings accepted")
	}
}

func TestValidFullRound(t *testing.T) {
	now := time.Now()
	expected := map[string]bool{"a": true, "b": true}
	good := xrayapi.RoundStatus{Sequence: 1, CompletedAt: now.Add(-time.Second), Measured: []string{"a", "b"}, Alive: []string{"a"}}
	if !validFullRound(good, expected, now) {
		t.Fatal("valid rejected")
	}
	bad := good
	bad.Measured = []string{"a", "b", "b"}
	if validFullRound(bad, expected, now) {
		t.Fatal("duplicate measured accepted")
	}
	bad = good
	bad.Alive = []string{"unknown"}
	if validFullRound(bad, expected, now) {
		t.Fatal("foreign alive accepted")
	}
	bad = good
	bad.CompletedAt = now.Add(time.Hour)
	if validFullRound(bad, expected, now) {
		t.Fatal("future accepted")
	}
	bad = good
	bad.Running = true
	if validFullRound(bad, expected, now) {
		t.Fatal("missing running timestamp accepted")
	}
	if !validFullRound(xrayapi.RoundStatus{}, expected, now) {
		t.Fatal("initial state rejected")
	}
}

func TestClassificationUsesAtomicRound(t *testing.T) {
	now := time.Now()
	old := xrayapi.RoundStatus{Sequence: 1, CompletedAt: now.Add(-time.Second), Measured: []string{"a", "b"}, Alive: []string{"a", "b"}, Running: true}
	alive, known, source := classificationCounts(old, true, false, 0, 2, now, time.Minute)
	if alive != 2 || known != 2 || source != "full_round" {
		t.Fatal(alive, known, source)
	}
	if got := adaptiveMode("normal", "degraded", false, false, false, alive, known, 2); got != "direct_limited" {
		t.Fatal(got)
	}
	old.Alive = nil
	old.Sequence++
	alive, known, source = classificationCounts(old, true, false, 0, 2, now, time.Minute)
	if adaptiveMode("direct_limited", "degraded", false, false, false, alive, known, 2) != "offline" || source != "full_round" {
		t.Fatal(alive, known, source)
	}
	alive, known, source = classificationCounts(old, false, false, 0, 2, now, time.Minute)
	if alive != 0 || known != 0 || source != "unavailable" {
		t.Fatal(alive, known, source)
	}
	alive, known, source = classificationCounts(old, true, false, 2, 2, now.Add(time.Hour), time.Minute)
	if known != 0 || source != "unavailable" {
		t.Fatal(alive, known, source)
	}
	alive, known, source = classificationCounts(old, false, true, 1, 2, now, time.Minute)
	if alive != 1 || known != 2 || source != "legacy" {
		t.Fatal(alive, known, source)
	}
}
