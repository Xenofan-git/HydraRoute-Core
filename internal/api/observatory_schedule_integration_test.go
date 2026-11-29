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

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

// Opt-in real Xray, loopback only. No production services or external endpoints.
func TestRealObservatoryScheduleLease(t *testing.T) {
	binary := os.Getenv("HR_TEST_SCHEDULER_XRAY")
	if binary == "" {
		t.Skip("scheduler fixture not configured")
	}
	var hits atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(204) }))
	defer target.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	config := map[string]any{
		"log":         map[string]any{"loglevel": "warning"},
		"api":         map[string]any{"tag": "api", "services": []string{"ObservatoryService"}},
		"inbounds":    []any{map[string]any{"tag": "api-in", "listen": "127.0.0.1", "port": port, "protocol": "dokodemo-door", "settings": map[string]any{"address": "127.0.0.1"}}},
		"outbounds":   []any{map[string]any{"tag": "lab-node-a", "protocol": "freedom"}, map[string]any{"tag": "lab-node-b", "protocol": "freedom"}},
		"routing":     map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"api-in"}, "outboundTag": "api"}}},
		"observatory": map[string]any{"subjectSelector": []string{"lab-node-"}, "probeUrl": target.URL, "probeInterval": "1s", "enableConcurrency": true},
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
	waitHits := func(want int64) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if hits.Load() >= want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("hits=%d want >=%d", hits.Load(), want)
	}
	quiet := func(d time.Duration) {
		t.Helper()
		before := hits.Load()
		time.Sleep(d)
		if hits.Load() != before {
			t.Fatalf("unexpected periodic probe: %d -> %d", before, hits.Load())
		}
	}
	waitHits(2)
	for deadline := time.Now().Add(3 * time.Second); ; {
		_, err = xrayapi.GetProbeSchedule(ctx, addr)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err = xrayapi.SetProbeSchedule(ctx, addr, 0, false, 10); status.Code(err) != codes.InvalidArgument {
		t.Fatal("bad interval accepted", err)
	}
	pause, err := xrayapi.SetProbeSchedule(ctx, addr, 1, true, 6)
	if err != nil || !pause.Paused || pause.LeaseRemaining <= 0 {
		t.Fatal(pause, err)
	}
	time.Sleep(150 * time.Millisecond)
	quiet(1300 * time.Millisecond)
	before := hits.Load()
	ticket, err := xrayapi.TriggerProbeTracked(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	waitHits(before + 2)
	for deadline := time.Now().Add(3 * time.Second); ; {
		n, tags, e := xrayapi.GetProbeProgress(ctx, addr)
		if e == nil && n >= ticket && len(tags) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("manual round not complete")
		}
		time.Sleep(20 * time.Millisecond)
	}
	quiet(1200 * time.Millisecond)
	t.Log("paused: no periodic hits, explicit tracked round completed")
	if _, err = xrayapi.SetProbeSchedule(ctx, addr, 1, true, 2); err != nil {
		t.Fatal(err)
	}
	before = hits.Load()
	waitHits(before + 2)
	state, err := xrayapi.GetProbeSchedule(ctx, addr)
	if err != nil || state.Paused || state.LeaseRemaining != 0 || state.Interval != time.Second {
		t.Fatal(state, err)
	}
	t.Log("expired lease: baseline interval resumed automatically")
	if _, err = xrayapi.SetProbeSchedule(ctx, addr, 5, false, 10); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	quiet(1300 * time.Millisecond)
	before = hits.Load()
	if _, err = xrayapi.SetProbeSchedule(ctx, addr, 0, false, 0); err != nil {
		t.Fatal(err)
	}
	waitHits(before + 2)
	if sup.Status().PID != pid {
		t.Fatal("Xray restarted")
	}
	t.Logf("dynamic interval and explicit release verified; unchanged PID=%d", pid)
}
