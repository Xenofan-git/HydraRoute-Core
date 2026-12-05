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
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"hydraroute.local/core/internal/health"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

func TestAdaptiveIntervalAndRoundDeadline(t *testing.T) {
	cfg := health.DefaultSettings()
	if adaptiveInterval(cfg, "normal") != 180 || adaptiveInterval(cfg, "offline") != 10 {
		t.Fatal("legacy defaults")
	}
	cfg.NormalSeconds = 240
	cfg.DegradedSeconds = 90
	cfg.ProxiesSeconds = 40
	cfg.OfflineSeconds = 15
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if adaptiveInterval(cfg, "normal") != 240 || adaptiveInterval(cfg, "degraded") != 90 || adaptiveInterval(cfg, "proxies_unavailable") != 40 || adaptiveInterval(cfg, "offline") != 15 {
		t.Fatal("custom intervals ignored")
	}
	cfg.OfflineSeconds = 21
	if cfg.Validate() == nil {
		t.Fatal("invalid offline accepted")
	}
	for n, want := range map[int]time.Duration{1: 25 * time.Second, 16: 25 * time.Second, 17: 35 * time.Second, 160: 115 * time.Second, 500: 335 * time.Second} {
		if got := observatoryRoundDeadline(n); got != want {
			t.Fatal(n, got, want)
		}
	}
}

// Real Xray with 160 synthetic freedom nodes, local HTTP only.
func TestRealObservatoryBoundedWorkers(t *testing.T) {
	binary := os.Getenv("HR_TEST_BOUNDED_XRAY")
	if binary == "" {
		t.Skip("bounded Xray fixture not configured")
	}
	const nodes = 160
	var active, peak, hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		hits.Add(1)
		w.WriteHeader(204)
	}))
	defer target.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	outbounds := []any{}
	expected := map[string]bool{}
	for i := 0; i < nodes; i++ {
		tag := fmt.Sprintf("lab-node-%03d", i)
		expected[tag] = true
		outbounds = append(outbounds, map[string]any{"tag": tag, "protocol": "freedom"})
	}
	config := map[string]any{
		"log":         map[string]any{"loglevel": "warning"},
		"api":         map[string]any{"tag": "api", "services": []string{"ObservatoryService"}},
		"inbounds":    []any{map[string]any{"tag": "api-in", "listen": "127.0.0.1", "port": port, "protocol": "dokodemo-door", "settings": map[string]any{"address": "127.0.0.1"}}},
		"outbounds":   outbounds,
		"routing":     map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"api-in"}, "outboundTag": "api"}}},
		"observatory": map[string]any{"subjectSelector": []string{"lab-node-"}, "probeUrl": target.URL, "probeInterval": "180s", "enableConcurrency": true},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := hrruntime.NewSupervisor(binary, filepath.Join(t.TempDir(), "private", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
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
	pid := sup.Status().PID
	start := time.Now()
	// Request during initial round; tracked ticket must cover a subsequent full round.
	var ticket uint64
	for deadline := time.Now().Add(5 * time.Second); ; {
		ticket, err = xrayapi.TriggerProbeTracked(ctx, addr)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		done, tags, e := xrayapi.GetProbeProgress(ctx, addr)
		if e == nil && done >= ticket {
			if !completedExpectedTags(expected, tags) {
				t.Fatal("incomplete round", len(tags))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tracked round timed out", hits.Load(), peak.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
	items, err := xrayapi.GetOutboundStatus(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	alive, known := adaptiveCounts(expected, items, time.Now(), time.Minute)
	if alive != nodes || known != nodes || peak.Load() > 16 || hits.Load() < nodes || active.Load() != 0 || sup.Status().PID != pid {
		t.Fatal(alive, known, peak.Load(), hits.Load(), active.Load(), pid, sup.Status().PID)
	}
	t.Logf("nodes=%d alive=%d total requests=%d peak simultaneous HTTP=%d elapsed=%s unchanged PID=%d", nodes, alive, hits.Load(), peak.Load(), time.Since(start), pid)
}
