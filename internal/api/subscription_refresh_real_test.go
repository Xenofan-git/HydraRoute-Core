package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/proxy"
	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/state"
	"hydraroute.local/core/internal/xrayapi"
)

// Local SOCKS fixture that never dials a destination. It only returns a
// synthetic HTTP response after a successful SOCKS5 greeting and CONNECT.
func handoffSOCKSFixture(t *testing.T, name string, available *atomic.Bool) string {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(8 * time.Second))
				read := func(n int) ([]byte, bool) { b := make([]byte, n); _, e := io.ReadFull(c, b); return b, e == nil }
				b, ok := read(2)
				if !ok || b[0] != 5 {
					return
				}
				if _, ok = read(int(b[1])); !ok {
					return
				}
				if _, e = c.Write([]byte{5, 0}); e != nil {
					return
				}
				b, ok = read(4)
				if !ok || b[0] != 5 || b[1] != 1 {
					return
				}
				n := 0
				switch b[3] {
				case 1:
					n = 4
				case 4:
					n = 16
				case 3:
					b, ok = read(1)
					if !ok {
						return
					}
					n = int(b[0])
				default:
					return
				}
				if _, ok = read(n + 2); !ok {
					return
				}
				if !available.Load() {
					_, _ = c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				if _, e = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); e != nil {
					return
				}
				req, e := http.ReadRequest(bufio.NewReader(c))
				if e != nil {
					return
				}
				if req.Body != nil {
					_ = req.Body.Close()
				}
				_, _ = fmt.Fprintf(c, "HTTP/1.1 204 No Content\r\nX-Fixture-Node: %s\r\nConnection: close\r\n\r\n", name)
			}(c)
		}
	}()
	return l.Addr().String()
}

// Exercise the real refresh HTTP handler, encrypted profile store, compiler,
// real Xray and retained outbound traffic. A fixture-only executable wrapper
// rewrites the probe URL and API listener to local test endpoints. It never
// changes the production compiler or touches host routing.
func TestRealProviderRefreshAPIAndCleanupFailure(t *testing.T) {
	for _, strategy := range []string{"leastPing", "random", "roundRobin"} {
		t.Run(strategy, func(t *testing.T) { testRealProviderRefreshAPIAndCleanupFailure(t, strategy) })
	}
}

func testRealProviderRefreshAPIAndCleanupFailure(t *testing.T, strategy string) {
	binary := os.Getenv("HR_TEST_HANDOFF_XRAY")
	if binary == "" {
		t.Skip("isolated Xray fixture not configured")
	}
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	var oldAvailable, newAvailable atomic.Bool
	oldAvailable.Store(true)
	oldAddr := handoffSOCKSFixture(t, "old", &oldAvailable)
	newAddr := handoffSOCKSFixture(t, "new", &newAvailable)
	a, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	b, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		a.Close()
		t.Fatal(e)
	}
	apiPort, profilePort := a.Addr().(*net.TCPAddr).Port, b.Addr().(*net.TCPAddr).Port
	a.Close()
	b.Close()
	apiAddr := fmt.Sprintf("127.0.0.1:%d", apiPort)
	socksAddr := fmt.Sprintf("127.0.0.1:%d", profilePort)
	marker := filepath.Join(dir, "fail-cleanup")
	wrapper := filepath.Join(dir, "xray-fixture")
	script := fmt.Sprintf(`#!/usr/bin/python3
import json, os, sys
args=sys.argv[1:]
i=args.index("-config")+1
with open(args[i]) as f: cfg=json.load(f)
hold=any(o.get("tag","").startswith("hr_handoff_") for o in cfg.get("outbounds",[]))
if "-test" not in args and os.path.exists(%q) and not hold:
 sys.exit(42)
for entry in cfg.get("inbounds",[]):
 if entry.get("tag")=="hr_api_in": entry["port"]=%d
if "observatory" in cfg:
 cfg["observatory"]["probeUrl"]="http://127.0.0.1:9/probe"
 cfg["observatory"]["probeInterval"]="180s"
target=os.path.join(os.path.dirname(args[i]),"fixture-effective.json")
fd=os.open(target,os.O_WRONLY|os.O_CREAT|os.O_TRUNC,0o600)
with os.fdopen(fd,"w") as f: json.dump(cfg,f)
args[i]=target
os.execv(%q,[%q]+args)
`, marker, apiPort, binary, binary)
	if e = os.WriteFile(wrapper, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	sup, e := hrruntime.NewSupervisor(wrapper, filepath.Join(dir, "private", "config.json"))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sup.Stop(c)
	})
	s := NewWithStateDir(sup, stateDir)
	s.observatoryAddress = apiAddr
	p := profiles.Profile{ID: "pool", SourceID: "provider", Enabled: true, Port: uint16(profilePort), Strategy: strategy, SubscriptionURL: "https://example.org/fixture", CachedSubscription: "socks5://" + oldAddr + "#old", LastSubscriptionUpdate: 100}
	if e = s.profileStore.Save(p); e != nil {
		t.Fatal(e)
	}
	if e = service.SaveSelection(stateDir, state.Profile{ID: p.ID, SourceID: p.SourceID, PickMode: "manual", Picked: []parser.ServerKey{{Source: p.SourceID, Name: "old"}}}); e != nil {
		t.Fatal(e)
	}

	p2 := p
	p2.ID = "pool2"
	portListener, listenErr := net.Listen("tcp4", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	p2.Port = uint16(portListener.Addr().(*net.TCPAddr).Port)
	portListener.Close()
	if e = s.profileStore.Save(p2); e != nil {
		t.Fatal(e)
	}
	if _, e = s.refreshProfilesCachedLocked(ctx); e != nil {
		t.Fatal(e)
	}
	if e = sup.Start(ctx); e != nil {
		t.Fatal(e)
	}
	oldConfig, e := sup.SnapshotConfig()
	if e != nil {
		t.Fatal(e)
	}
	oldTags := appliedMonitorPools(oldConfig)[p.ID]
	if len(oldTags) != 1 {
		t.Fatal(oldTags)
	}
	waitRound := func(after uint64, tag string, alive bool) xrayapi.RoundStatus {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			r, e := xrayapi.GetRoundStatus(ctx, apiAddr)
			if e == nil && r.Sequence > after {
				measured, good := false, false
				for _, v := range r.Measured {
					if v == tag {
						measured = true
					}
				}
				for _, v := range r.Alive {
					if v == tag {
						good = true
					}
				}
				if measured && good == alive {
					return r
				}
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("missing completed round for %s alive=%t", tag, alive)
		return xrayapi.RoundStatus{}
	}
	request := func(want string) {
		t.Helper()
		d, e := proxy.SOCKS5("tcp", socksAddr, nil, proxy.Direct)
		if e != nil {
			t.Fatal(e)
		}
		tr := &http.Transport{DialContext: d.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		client := http.Client{Transport: tr, Timeout: 5 * time.Second}
		resp, e := client.Get("http://127.0.0.1:9/probe")
		if e != nil {
			t.Fatal(e)
		}
		_ = resp.Body.Close()
		if got := resp.Header.Get("X-Fixture-Node"); got != want {
			t.Fatalf("request went to %q, want %q", got, want)
		}
	}
	trigger := func() {
		t.Helper()
		if _, e := xrayapi.TriggerProbeTracked(ctx, apiAddr); e != nil {
			t.Fatal(e)
		}
	}
	call := func(req *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: code=%d want=%d body=%s", req.Method, req.URL.Path, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	initialRound := waitRound(0, oldTags[0], true)
	initialPID := sup.Status().PID
	response := call(localGet("/v1/profiles/ping?profile_id=pool"), 200)
	if !strings.Contains(response.Body.String(), `"done":true`) || !strings.Contains(response.Body.String(), `"ping":{"alive":true`) || strings.Contains(response.Body.String(), `"error":`) {
		t.Fatal("manual picker result incomplete", response.Body.String())
	}
	afterRound, e := xrayapi.GetRoundStatus(ctx, apiAddr)
	if e != nil || afterRound.Sequence <= initialRound.Sequence || sup.Status().PID != initialPID {
		t.Fatal("manual picker did not complete new cycle without restart", e, afterRound.Sequence, initialRound.Sequence)
	}
	// The next request must start a new round even before Health Monitor
	// observes completion of the first manual ticket.
	firstTicket := s.manualProbe.ticket
	response = call(localGet("/v1/profiles/ping?profile_id=pool"), 200)
	if !strings.Contains(response.Body.String(), `"done":true`) || strings.Contains(response.Body.String(), `"error":`) {
		t.Fatal("second manual picker result incomplete", response.Body.String())
	}
	secondRound, e := xrayapi.GetRoundStatus(ctx, apiAddr)
	if e != nil || s.manualProbe.ticket <= firstTicket || secondRound.Sequence <= afterRound.Sequence || sup.Status().PID != initialPID {
		t.Fatal("repeat request reused a completed ticket", e)
	}
	s.pollManualRound(ctx)
	if s.manualProbe.status != "completed" {
		t.Fatal("manual operation not confirmed", s.manualProbe.status)
	}
	t.Log("PASS server picker manual round advances Observatory sequence without restarting Xray")
	request("old")
	newBody := "socks5://" + newAddr + "#new\nhysteria2://test@edge.example:443?unknown_option=1#invalid"
	entered, release := make(chan struct{}), make(chan struct{})
	var fetches atomic.Int32
	s.subscriptionFetcher = func(c context.Context, _ string) (string, error) {
		if fetches.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-c.Done():
				return "", c.Err()
			}
		}
		return newBody, nil
	}
	first, second := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, localPost("/v1/profiles/refresh", `{}`))
		first <- rr
	}()
	<-entered
	go func() {
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, localPost("/v1/profiles/refresh", `{}`))
		second <- rr
	}()
	rr := <-second
	if rr.Code != 409 {
		t.Fatal("busy request did not fail promptly", rr.Code)
	}
	close(release)
	rr = <-first
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if fetches.Load() != 2 {
		t.Fatal("concurrent refresh not rejected", rr.Code, fetches.Load(), rr.Body.String())
	}
	records, e := s.activeHandoffs()
	if e != nil || len(records) != 2 {
		t.Fatal("no transition", records, e)
	}
	h := records[0]
	if h.RetainedName != "old" || len(h.NewTags) != 1 {
		t.Fatal(h)
	}
	got, e := s.profileStore.Get(p.ID)
	if e != nil || got.CachedSubscription != newBody {
		t.Fatal("new source not committed", e)
	}
	var preview service.ProfilePreview
	rr = call(localPost("/v1/profiles/preview", `{"profile_id":"pool"}`), 200)
	if e = json.Unmarshal(rr.Body.Bytes(), &preview); e != nil || len(preview.Nodes) != 1 || preview.SkippedLinks != 1 {
		t.Fatal("preview", e, rr.Body.String())
	}
	r := waitRound(0, h.NewTags[0], false)
	request("old")
	var observed observatoryStatusResponse
	rr = call(localGet("/v1/observatory/status?profile_id=pool"), 200)
	if e = json.Unmarshal(rr.Body.Bytes(), &observed); e != nil || observed.Handoff == nil || !observed.Handoff.UsingFallback || observed.BalancerDisplayName != "old" {
		t.Fatal("missing reserve in connection status", e, rr.Body.String())
	}
	rr = call(localGet("/v1/monitor/profiles"), 200)
	if !strings.Contains(rr.Body.String(), `"current_kind":"reserve"`) {
		t.Fatal("missing reserve in monitor", rr.Body.String())
	}
	t.Log("PASS full refresh API, mixed provider source, actual retained route, current-server display and duplicate refresh rejection")

	// Repeated provider rotations must reuse one reserve, including total outage.
	initialReserve := h.RetainedTag
	secondReserve := records[1].RetainedTag
	secondPoolTag := records[1].NewTags[0]
	for generation := 2; generation <= 10; generation++ {
		newBody = fmt.Sprintf("socks5://%s#new-%d\nhysteria2://test@edge.example:443?unknown_option=1#invalid", newAddr, generation)
		if generation == 6 {
			oldAvailable.Store(false)
		}
		call(localPost("/v1/profiles/refresh", `{"profile_id":"pool"}`), 200)
		records, e = s.activeHandoffs()
		if e != nil || len(records) != 2 || records[0].RetainedTag != initialReserve || len(records[0].NewTags) != 1 {
			t.Fatal("reserve accumulated or lost", generation, records, e)
		}
		if records[1].RetainedTag != secondReserve || records[1].NewTags[0] != secondPoolTag {
			t.Fatal("unrelated pending profile changed")
		}
		h = records[0]
		r = waitRound(0, h.NewTags[0], false)
		s.pollSubscriptionHandoffs(ctx)
		if h.RetainedTag != initialReserve {
			t.Fatal("reserve changed")
		}
		if generation < 6 {
			request("old")
		}
		files, bytesOnDisk := 0, int64(0)
		e = filepath.WalkDir(stateDir, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				files++
				bytesOnDisk += info.Size()
				if strings.HasPrefix(entry.Name(), ".") {
					t.Errorf("temporary file left: %s", entry.Name())
				}
			}
			return nil
		})
		if e != nil || files > 14 || bytesOnDisk > 65536 {
			t.Fatal("unbounded state", files, bytesOnDisk, e)
		}
		selection, e := service.LoadSelection(stateDir, p.ID)
		if e != nil || len(selection.Picked) != 1 {
			t.Fatal("stale selection accumulation", selection, e)
		}
		var memory goruntime.MemStats
		goruntime.ReadMemStats(&memory)
		var usage syscall.Rusage
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
		rss := "unknown"
		if proc, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", sup.Status().PID)); err == nil {
			for _, line := range strings.Split(string(proc), "\n") {
				if strings.HasPrefix(line, "VmRSS:") {
					rss = strings.TrimSpace(strings.TrimPrefix(line, "VmRSS:"))
				}
			}
		}
		t.Logf("generation=%d reserve_per_profile=1 picked=1 files=%d bytes=%d heap_bytes=%d goroutines=%d core_cpu_user=%d.%06d core_cpu_system=%d.%06d xray_rss=%s", generation, files, bytesOnDisk, memory.HeapAlloc, goruntime.NumGoroutine(), usage.Utime.Sec, usage.Utime.Usec, usage.Stime.Sec, usage.Stime.Usec, rss)
	}
	t.Log("PASS ten sequential unavailable-pool updates, including all nodes unavailable; bounded files/state/selection")
	beforeNoop, _ := sup.SnapshotConfig()
	pidBeforeNoop := sup.Status().PID
	roundBeforeNoop, _ := xrayapi.GetRoundStatus(ctx, apiAddr)
	progressBeforeNoop := s.handoffProgress[h.RetainedTag]
	oldDownload, _ := s.profileStore.Get(p.ID)
	time.Sleep(time.Until(time.Unix(oldDownload.LastSubscriptionUpdate+1, 0)))
	rr = call(localPost("/v1/profiles/refresh", `{"profile_id":"pool"}`), 200)
	afterNoop, _ := sup.SnapshotConfig()
	roundAfterNoop, _ := xrayapi.GetRoundStatus(ctx, apiAddr)
	currentDownload, _ := s.profileStore.Get(p.ID)
	if !strings.Contains(rr.Body.String(), `"status":"unchanged"`) || sup.Status().PID != pidBeforeNoop || !bytes.Equal(beforeNoop, afterNoop) || roundBeforeNoop.Sequence != roundAfterNoop.Sequence || progressBeforeNoop != s.handoffProgress[h.RetainedTag] || currentDownload.LastSubscriptionUpdate <= oldDownload.LastSubscriptionUpdate {
		t.Fatal("unchanged subscription disturbed runtime, measurement, progress or timestamp", rr.Body.String())
	}
	t.Log("PASS unchanged download advances timestamp with exact PID/config/round/progress retained")
	for _, invalid := range []string{"", "broken subscription", "hysteria2://test@edge.example:443?unknown_option=1#invalid"} {
		goodBody := newBody
		newBody = invalid
		call(localPost("/v1/profiles/refresh", `{"profile_id":"pool"}`), 422)
		newBody = goodBody
		got, _ := s.profileStore.Get(p.ID)
		config, _ := sup.SnapshotConfig()
		if got.CachedSubscription != goodBody || !bytes.Equal(beforeNoop, config) || sup.Status().PID != pidBeforeNoop {
			t.Fatal("bad response changed generation")
		}
	}
	t.Log("PASS empty/corrupt/all-unsupported subscription preserves previous generation")
	// A running Core may be recreated after a process restart; no confirmations
	// are trusted across that boundary, and the same exact reserve survives.
	if e = sup.Stop(ctx); e != nil {
		t.Fatal(e)
	}
	_, configPath := sup.Paths()
	if _, e = RecoverSubscriptionStartup(stateDir, configPath); e != nil {
		t.Fatal(e)
	}
	sup, e = hrruntime.NewSupervisor(wrapper, configPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = sup.Restore(ctx); e != nil {
		t.Fatal(e)
	}
	if e = sup.Start(ctx); e != nil {
		t.Fatal(e)
	}
	s = NewWithStateDir(sup, stateDir)
	s.observatoryAddress = apiAddr
	s.subscriptionFetcher = func(context.Context, string) (string, error) { return newBody, nil }
	records, e = s.activeHandoffs()
	if e != nil || len(records) != 2 || records[0].RetainedTag != initialReserve || len(s.handoffProgress) != 0 {
		t.Fatal("restart lost reserve or reused confirmations", e)
	}
	h = records[0]
	r = waitRound(0, h.NewTags[0], false)
	oldAvailable.Store(true)
	trigger()
	r = waitRound(r.Sequence, h.RetainedTag, true)
	request("old")
	t.Log("PASS Core coordinator and Xray restart during all-node outage, recovery restores reserve route")
	// Supported manual escape: edit filters/selection while retaining the reserve.
	call(localPut("/v1/profiles", `{"id":"pool","filter_keep":"new"}`), 200)
	call(localPut("/v1/profiles", `{"id":"pool","filter_exclude":"new"}`), 422)
	edited, _ := s.profileStore.Get(p.ID)
	if edited.FilterKeep != "new" || edited.FilterExclude != "" {
		t.Fatal("manual edit rollback failed")
	}
	t.Log("PASS manual filter edit during pending transition; empty replacement is rejected atomically")

	before, e := sup.SnapshotConfig()
	if e != nil {
		t.Fatal(e)
	}
	for _, req := range []*http.Request{
		localPost("/v1/profiles", `{}`),
		localPut("/v1/selections", `{}`),
		localPut("/v1/routing", `{}`),
		localPost("/v1/config", `{}`),
		localPost("/v1/subscriptions/compile", `{}`),
		localPut("/v1/dns", `{}`),
		localPost("/v1/dns/service", `{"action":"stop"}`),
		localPut("/v1/observatory/settings", `{"probe_interval_seconds":120}`),
		localPut("/v1/l7/settings", `{}`),
	} {
		call(req, 409)
	}
	unchanged, e := sup.SnapshotConfig()
	if e != nil || !bytes.Equal(before, unchanged) {
		t.Fatal("mutation changed prepared generation", e)
	}
	t.Log("PASS nine incompatible generation mutation paths reject changes without replacing config")
	// Prime the coordinator with the current failed round.
	s.pollSubscriptionHandoffs(ctx)
	newAvailable.Store(true)
	trigger()
	r = waitRound(r.Sequence, h.NewTags[0], true)
	s.pollSubscriptionHandoffs(ctx)
	if e = os.WriteFile(marker, []byte("1"), 0600); e != nil {
		t.Fatal(e)
	}
	trigger()
	r = waitRound(r.Sequence, h.NewTags[0], true)
	s.pollSubscriptionHandoffs(ctx)
	if !sup.Status().Running || time.Until(s.handoffRetryAt) < 45*time.Second {
		t.Fatal("failed cleanup did not restore runtime or set cooldown", sup.Status())
	}
	after, e := sup.SnapshotConfig()
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("cleanup did not restore exact previous config", e)
	}
	if pending, e := s.activeHandoffs(); e != nil || len(pending) != 2 {
		t.Fatal("reserve lost on failed cleanup", e)
	}
	if _, e = os.Stat(filepath.Join(stateDir, subscriptionTxnName)); !os.IsNotExist(e) {
		t.Fatal("rollback journal not cleared", e)
	}
	pid := sup.Status().PID
	s.pollSubscriptionHandoffs(ctx)
	if sup.Status().PID != pid {
		t.Fatal("cooldown allowed restart")
	}
	t.Log("PASS injected real replacement startup failure restores exact generation and blocks repeated restart")
	if e = os.Remove(marker); e != nil {
		t.Fatal(e)
	}
	// Restarting the coordinator must not erase the persisted cooldown.
	retryRecords, e := s.activeHandoffs()
	if e != nil || len(retryRecords) != 2 || time.Until(retryRecords[0].RetryAfter) < 40*time.Second {
		t.Fatal("retry deadline not durable", e)
	}
	restarted := NewWithStateDir(sup, stateDir)
	restarted.observatoryAddress = apiAddr
	restarted.pollSubscriptionHandoffs(ctx)
	if sup.Status().PID != pid {
		t.Fatal("Core restart bypassed cleanup cooldown")
	}
	s.handoffRetryAt = time.Time{} // advance both durable and memory test clocks
	for i := range retryRecords {
		retryRecords[i].RetryAfter = time.Time{}
	}
	if e = saveHandoffRecords(stateDir, retryRecords); e != nil {
		t.Fatal(e)
	}
	r = waitRound(0, h.NewTags[0], true)
	s.pollSubscriptionHandoffs(ctx)
	trigger()
	r = waitRound(r.Sequence, h.NewTags[0], true)
	s.pollSubscriptionHandoffs(ctx)
	trigger()
	r = waitRound(r.Sequence, h.NewTags[0], true)
	s.pollSubscriptionHandoffs(ctx)
	if pending, e := s.activeHandoffs(); e != nil || len(pending) != 0 {
		t.Fatal("cleanup recovery not complete", e)
	}
	_ = waitRound(0, h.NewTags[0], true)
	request("new")
	call(localGet("/v1/monitor/profiles"), 200)
	t.Log("PASS retry after cooldown finalizes reserve and new pool carries requests")
}
