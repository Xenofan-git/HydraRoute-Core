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
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"hydraroute.local/core/internal/health"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
)

func TestSentinelSelectionAndValidation(t *testing.T) {
	expected := map[string]bool{"d": true, "b": true, "a": true, "c": true, "e": true}
	tags, next := selectSentinels(expected, 0)
	if !reflect.DeepEqual(tags, []string{"a", "b"}) || next != 2 {
		t.Fatal(tags, next)
	}
	tags, next = selectSentinels(expected, next)
	if !reflect.DeepEqual(tags, []string{"c", "d"}) || next != 4 {
		t.Fatal(tags, next)
	}
	tags, next = selectSentinels(expected, next)
	if !reflect.DeepEqual(tags, []string{"e", "a"}) || next != 1 {
		t.Fatal(tags, next)
	}
	if tags, _ = selectSentinels(map[string]bool{"a": true}, 0); len(tags) != 1 {
		t.Fatal(tags)
	}
	if !validSentinelResult([]string{"a", "b"}, []string{"b", "a"}, []string{"a"}) {
		t.Fatal("valid rejected")
	}
	for _, r := range []struct{ m, a []string }{{[]string{"a"}, nil}, {[]string{"a", "a"}, nil}, {[]string{"a", "b"}, []string{"c"}}, {[]string{"a", "b"}, []string{"a", "a"}}} {
		if validSentinelResult([]string{"a", "b"}, r.m, r.a) {
			t.Fatal(r)
		}
	}
}

func TestRealOfflineSentinels(t *testing.T) {
	binary := os.Getenv("HR_TEST_SENTINEL_XRAY")
	if binary == "" {
		t.Skip("sentinel fixture not configured")
	}
	soak := os.Getenv("HR_TEST_LTE_SOAK") == "1"
	nodes := 6
	if soak {
		nodes = 32
		if os.Getenv("HR_TEST_LTE_LARGE") == "1" {
			nodes = 64
		}
	}
	var hits atomic.Int64
	var online, stall, manualHold atomic.Bool
	manualRelease := make(chan struct{})
	online.Store(soak)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if manualHold.Load() {
			select {
			case <-manualRelease:
			case <-r.Context().Done():
				return
			}
		}
		if !online.Load() {
			if stall.Load() {
				select {
				case <-r.Context().Done():
				case <-time.After(8 * time.Second):
				}
				return
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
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
		tag := fmt.Sprintf("lab-node-%02d", i)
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
	budget := 220 * time.Second
	if soak {
		budget = 8 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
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
	s := NewWithStateDir(sup, t.TempDir())
	s.observatoryAddress = addr
	cfg := health.DefaultSettings()
	cfg.WANEnabled = true
	cfg.AdaptiveEnabled = true
	if err = s.healthMonitor.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	wait := func(label string, f func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if f() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal(label, "timeout")
	}
	if soak {
		testLTESoak(t, ctx, s, sup, cfg, addr, target.URL, &online, &stall, &hits, nodes)
		return
	}
	if os.Getenv("HR_TEST_NATURAL_CADENCE") == "1" {
		testNaturalCadence(t, ctx, s, sup, cfg, addr, target.URL, &online, &hits)
		return
	}
	wait("initial dead", func() bool {
		items, e := xrayapi.GetOutboundStatus(ctx, addr)
		a, k := adaptiveCounts(expected, items, time.Now(), time.Minute)
		return e == nil && a == 0 && k == nodes
	})
	s.applyWANResult(ctx, cfg, 0, 1)
	s.applyWANResult(ctx, cfg, 0, 1)
	s.updateAdaptiveSchedule(ctx, cfg)
	if s.adaptive.mode != "offline" {
		t.Fatal(s.adaptive.mode)
	}
	state, e := xrayapi.GetProbeSchedule(ctx, addr)
	if e != nil || !state.Paused {
		t.Fatal(state, e)
	}
	roundTelemetry := os.Getenv("HR_TEST_ROUND_STATUS") == "1"
	var initialRound xrayapi.RoundStatus
	if roundTelemetry {
		initialRound, e = xrayapi.GetRoundStatus(ctx, addr)
		if e != nil || initialRound.Sequence == 0 || len(initialRound.Measured) != nodes || len(initialRound.Alive) != 0 || !initialRound.Paused || !initialRound.NextAt.IsZero() {
			t.Fatal(initialRound, e)
		}
	}
	baseline, _, e := xrayapi.GetProbeProgress(ctx, addr)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = xrayapi.TriggerSentinels(ctx, addr, []string{"not-selected"}); e == nil {
		t.Fatal("unknown accepted")
	}
	if _, e = xrayapi.TriggerSentinels(ctx, addr, []string{"lab-node-00", "lab-node-00"}); e == nil {
		t.Fatal("duplicate accepted")
	}
	if _, e = xrayapi.TriggerSentinels(ctx, addr, []string{"lab-node-00", "lab-node-01", "lab-node-02"}); e == nil {
		t.Fatal("oversized accepted")
	}
	baseHits := hits.Load()
	s.adaptive.next = time.Now().Add(-time.Second)
	s.updateAdaptiveSchedule(ctx, cfg)
	ticket := s.adaptive.sentinelTicket
	if ticket == 0 {
		t.Fatal("sentinel not queued")
	}
	wait("failed sentinel", func() bool {
		n, m, a, e := xrayapi.GetSentinelProgress(ctx, addr)
		return e == nil && n == ticket && len(m) == 2 && len(a) == 0
	})
	s.updateAdaptiveSchedule(ctx, cfg)
	if s.adaptive.mode != "offline" || s.adaptive.sentinelTicket != 0 || hits.Load()-baseHits != 2 {
		t.Fatal(s.adaptive.mode, s.adaptive.sentinelTicket, hits.Load()-baseHits)
	}
	if n, _, _ := xrayapi.GetProbeProgress(ctx, addr); n != baseline {
		t.Fatal("partial cycle certified full round")
	}
	t.Log("offline: exactly two selected requests; no full-round completion")
	if roundTelemetry {
		r, e := xrayapi.GetRoundStatus(ctx, addr)
		if e != nil || r.Sequence != initialRound.Sequence || !r.CompletedAt.Equal(initialRound.CompletedAt) || len(r.Alive) != 0 {
			t.Fatal("sentinel mutated full round", r, e)
		}
	}
	// Keep WAN controls failed but restore proxy target.
	online.Store(true)
	baseHits = hits.Load()
	s.adaptive.next = time.Now().Add(-time.Second)
	s.updateAdaptiveSchedule(ctx, cfg)
	ticket = s.adaptive.sentinelTicket
	wait("positive sentinel", func() bool {
		n, m, a, e := xrayapi.GetSentinelProgress(ctx, addr)
		return e == nil && n == ticket && len(m) == 2 && len(a) == 2
	})
	if hits.Load()-baseHits != 2 {
		t.Fatal("unexpected extra probes")
	}
	s.updateAdaptiveSchedule(ctx, cfg)
	if s.adaptive.mode != "recovering" {
		t.Fatal(s.adaptive.mode)
	}
	state, e = xrayapi.GetProbeSchedule(ctx, addr)
	if e != nil || !state.Paused {
		t.Fatal(state, e)
	}
	wait("full refresh", func() bool {
		n, tags, e := xrayapi.GetProbeProgress(ctx, addr)
		return e == nil && n > baseline && completedExpectedTags(expected, tags)
	})
	s.updateAdaptiveSchedule(ctx, cfg)
	if s.adaptive.mode != "direct_limited" || s.adaptive.sentinelRefresh != 0 || s.adaptive.sentinelFull.IsZero() {
		t.Fatal(s.adaptive.mode)
	}
	state, e = xrayapi.GetProbeSchedule(ctx, addr)
	if e != nil || state.Paused {
		t.Fatal(state, e)
	}

	if hits.Load()-baseHits != int64(nodes+2) || sup.Status().PID != pid {
		t.Fatal(hits.Load()-baseHits, sup.Status().PID, pid)
	}
	if roundTelemetry {
		r, e := xrayapi.GetRoundStatus(ctx, addr)
		if e != nil || r.Sequence != initialRound.Sequence+1 || len(r.Measured) != nodes || len(r.Alive) != nodes || r.Paused || r.NextAt.IsZero() || r.Duration < 0 {
			t.Fatal("full round telemetry", r, e)
		}
		if !s.adaptive.roundValid || s.adaptive.round.Sequence != r.Sequence || s.adaptive.classificationSource != "full_round" {
			t.Fatal("cache not updated")
		}
		t.Logf("atomic round %d measured=%d alive=%d duration=%s next=%s", r.Sequence, len(r.Measured), len(r.Alive), r.Duration, r.NextAt.Format(time.RFC3339Nano))
	}
	if _, e = xrayapi.TriggerSentinels(ctx, addr, []string{"lab-node-00"}); e == nil {
		t.Fatal("sentinel accepted while unpaused")
	}
	// Manual UI action: actual tracked round and separate completion, no
	// duplicate queueing or extra probe from the read-only status endpoint.
	call := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		if method == "POST" {
			s.mux.ServeHTTP(w, localPost(path, "{}"))
		} else {
			s.mux.ServeHTTP(w, localGet(path))
		}
		return w
	}
	rr := call("GET", "/v1/health/smart")
	var dto map[string]any
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &dto) != nil || dto["mode"] != "direct_limited" || dto["managed"] != true || dto["counts_valid"] != true {
		t.Fatal(rr.Code, rr.Body.String())
	}
	before := hits.Load()
	// Keep the actual round in flight until the duplicate request has been
	// rejected. A completed round may legitimately be followed by a new one.
	manualHold.Store(true)
	defer func() {
		select {
		case <-manualRelease:
		default:
			close(manualRelease)
		}
	}()
	if rr = call("POST", "/v1/health/probe"); rr.Code != 202 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if rr = call("POST", "/v1/health/probe"); rr.Code != 409 {
		t.Fatal("duplicate accepted", rr.Code)
	}
	close(manualRelease)
	manualHold.Store(false)
	wait("manual completion", func() bool { s.pollManualRound(ctx); return s.manualProbe.status == "completed" })
	if rr = call("GET", "/v1/health/smart"); rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &dto) != nil || dto["manual_status"] != "completed" || dto["last_tracked_full"] == nil || hits.Load()-before != int64(nodes) {
		t.Fatal(rr.Code, rr.Body.String(), hits.Load()-before)
	}
	s.adaptive.leaseUntil = time.Now().Add(-time.Second)
	rr = call("GET", "/v1/health/smart")
	if json.Unmarshal(rr.Body.Bytes(), &dto) != nil || dto["managed"] != false || dto["counts_valid"] != false || dto["mode"] != "unknown" {
		t.Fatal("expired lease shown as current", rr.Body.String())
	}
	t.Log("Smart Health API: manual round confirmed, duplicate blocked, expired lease hidden")

	t.Logf("proxy path restored while direct WAN controls fail: two selected + six full requests, unchanged PID=%d", pid)
}
