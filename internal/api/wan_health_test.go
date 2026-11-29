package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"hydraroute.local/core/internal/health"
)

func TestWANRecoveryThresholdAndTrigger(t *testing.T) {
	cfg := health.DefaultSettings()
	cfg.WANEnabled = true
	var w wanRecovery
	check := func(n int, want string, lost, recovered bool) {
		t.Helper()
		l, r := w.observe(cfg, n, 3)
		if l != lost || r != recovered || w.snapshot(cfg).State != want {
			t.Fatalf("n=%d state=%s lost=%v recovered=%v", n, w.snapshot(cfg).State, l, r)
		}
	}
	check(2, "healthy", false, false)
	check(0, "checking", false, false)
	check(1, "healthy", false, false)
	check(0, "checking", false, false)
	check(0, "degraded", true, false)
	check(1, "degraded", false, false)
	check(0, "degraded", false, false)
	check(1, "degraded", false, false)
	check(1, "healthy", false, true)
	if !w.wantsTrigger() {
		t.Fatal("missing trigger")
	}
	w.finishTrigger(nil)
	check(1, "healthy", false, false)
	if w.wantsTrigger() {
		t.Fatal("duplicate trigger")
	}
	check(0, "checking", false, false)
	check(0, "degraded", true, false)
	check(1, "degraded", false, false)
	check(1, "healthy", false, true)
	for i := 0; i < 3; i++ {
		if w.finishTrigger(status.Error(codes.Unavailable, "test")) != (i == 2) {
			t.Fatal("retry limit")
		}
	}
	if w.wantsTrigger() {
		t.Fatal("unbounded retry")
	}
	check(0, "checking", false, false)
	check(0, "degraded", true, false)
	check(1, "degraded", false, false)
	check(1, "healthy", false, true)
	w.finishTrigger(status.Error(codes.Unimplemented, "test"))
	if w.wantsTrigger() {
		t.Fatal("unsupported RPC retried")
	}
	w.reset()
	if w.snapshot(cfg).State != "checking" {
		t.Fatal("reset")
	}
	cfg.WANEnabled = false
	if w.snapshot(cfg).State != "disabled" {
		t.Fatal("opt-out")
	}
}

func TestWANProbeLocalOutage(t *testing.T) {
	var online atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if online.Load() {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	targets := []string{server.URL, server.URL}
	online.Store(true)
	if n := probeWAN(context.Background(), server.Client(), targets); n != 2 {
		t.Fatalf("online=%d", n)
	}
	online.Store(false)
	if n := probeWAN(context.Background(), server.Client(), targets); n != 0 {
		t.Fatalf("offline=%d", n)
	}
	online.Store(true)
	if n := probeWAN(context.Background(), server.Client(), targets); n != 2 {
		t.Fatalf("recovered=%d", n)
	}
}
