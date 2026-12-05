package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/state"
	"hydraroute.local/core/internal/xrayapi"
)

func generationFixture(t *testing.T) (*Server, profiles.Profile, subscriptionHandoff) {
	t.Helper()
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	bin, _ := s.supervisor.Paths()
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nif [ \"$2\" = -test ]; then exit 0; fi\nexec sleep 20\n"), 0700); err != nil {
		t.Fatal(err)
	}
	p := txnFixtureProfile("pool", "new")
	p.Strategy = "random"
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.refreshProfilesCachedLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	next, _ := s.supervisor.SnapshotConfig()
	old := bytes.ReplaceAll(next, []byte(appliedMonitorPools(next)[p.ID][0]), []byte(compiler.OutboundTag(p.ID, "old")))
	oldTag := appliedMonitorPools(old)[p.ID][0]
	now := time.Now()
	data, h, err := prepareSubscriptionHandoff(old, next, p.ID, oldTag, []xrayapi.OutboundStatus{{Tag: oldTag, Alive: true, DelayMS: 1, LastTryTime: now.Unix()}}, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h.CreatedAt = now.Add(-time.Hour)
	if err = saveHandoffRecords(s.stateDir, []subscriptionHandoff{*h}); err != nil {
		t.Fatal(err)
	}
	if err = s.supervisor.Prepare(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	return s, p, *h
}

func TestPendingGenerationAcceptsNewEndpointsAndManualSelection(t *testing.T) {
	s, p, h := generationFixture(t)
	body := strings.ReplaceAll(p.CachedSubscription, "edge.example", "changed.example")
	s.subscriptionFetcher = func(context.Context, string) (string, error) { return body, nil }
	before, _ := s.supervisor.SnapshotConfig()
	result, err := s.refreshProfilesLocked(context.Background())
	if err != nil || result["status"] != "prepared" {
		t.Fatal(result, err)
	}
	after, _ := s.supervisor.SnapshotConfig()
	records, err := s.activeHandoffs()
	if err != nil || len(records) != 1 || records[0].RetainedTag != h.RetainedTag || records[0].GenerationAt.Equal(h.GenerationAt) || bytes.Equal(before, after) {
		t.Fatal("same identity endpoint change was missed", records, err)
	}
	body += "\n" + strings.ReplaceAll(body, "#new", "#extra")
	if _, err = s.refreshProfilesLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	req := localPut("/v1/profiles", `{"id":"pool","pick_mode":"manual","picked":[{"source":"source","name":"extra"}],"excluded":[{"source":"source","name":"new"}]}`)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	records, err = s.activeHandoffs()
	if err != nil || len(records) != 1 || records[0].RetainedTag != h.RetainedTag || len(records[0].NewTags) != 1 {
		t.Fatal(records, err)
	}
	got, _ := s.profileStore.Get(p.ID)
	preview, err := service.PreviewProfileCached(context.Background(), got, s.stateDir)
	if err != nil || len(preview.Nodes) != 2 {
		t.Fatal(preview, err)
	}
	views := s.handoffViews(false, nil)
	if views[p.ID] == nil || !views[p.ID].NeedsAttention {
		t.Fatal("missing prolonged transition advice")
	}
}

func TestPendingGenerationFailedCommitAndCancellationPreserveSnapshot(t *testing.T) {
	s, p, _ := generationFixture(t)
	before, _ := s.supervisor.SnapshotConfig()
	original, _ := os.ReadFile(filepath.Join(s.stateDir, "profiles", p.ID+".profile"))
	for _, mode := range []string{"fetch", "cancel", "compile"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.subscriptionFetcher = func(context.Context, string) (string, error) {
				switch mode {
				case "fetch":
					return "", errors.New("fixture unavailable")
				case "cancel":
					cancel()
					return p.CachedSubscription, nil
				default:
					return p.CachedSubscription, nil
				}
			}
			if mode == "compile" {
				if err := service.SaveSelection(s.stateDir, state.Profile{ID: p.ID, SourceID: "different", PickMode: "auto"}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.refreshProfilesLocked(ctx); err == nil {
				t.Fatal("accepted failed operation")
			}
			after, _ := s.supervisor.SnapshotConfig()
			raw, _ := os.ReadFile(filepath.Join(s.stateDir, "profiles", p.ID+".profile"))
			if !bytes.Equal(before, after) || !bytes.Equal(original, raw) {
				t.Fatal("failure mutated committed generation")
			}
			if mode == "compile" {
				if err := service.DeleteSelection(s.stateDir, p.ID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSubscriptionOperationsRespondPromptlyWhenBusy(t *testing.T) {
	s, _, _ := generationFixture(t)
	s.opMu.Lock()
	defer s.opMu.Unlock()
	for _, req := range []*http.Request{
		localPost("/v1/profiles/refresh", `{}`),
		localPut("/v1/profiles", `{"id":"pool","filter_keep":"new"}`),
		localPost("/v1/profiles/preview", `{"profile_id":"pool"}`),
		localPut("/v1/routing", `{}`),
		localPost("/v1/runtime", `{"action":"stop"}`),
	} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { rr := httptest.NewRecorder(); s.mux.ServeHTTP(rr, req); done <- rr }()
		select {
		case rr := <-done:
			if rr.Code != 409 {
				t.Fatalf("%s: %d %s", req.URL, rr.Code, rr.Body.String())
			}
		case <-time.After(time.Second):
			t.Fatal("API queued behind long operation", req.URL)
		}
	}
}

func TestProviderSelectionsRemainBoundedAcrossRotations(t *testing.T) {
	s, p, _ := generationFixture(t)
	oldKey := parser.ServerKey{Source: p.SourceID, Name: "new"}
	excluded := parser.ServerKey{Source: p.SourceID, Name: "excluded"}
	if err := service.SaveSelection(s.stateDir, state.Profile{ID: p.ID, SourceID: p.SourceID, PickMode: "manual", Picked: []parser.ServerKey{oldKey}, Excluded: []parser.ServerKey{excluded}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		next := p
		next.CachedSubscription = strings.ReplaceAll(p.CachedSubscription, "#"+oldKey.Name, fmt.Sprintf("#node-%d", i))
		change, err := refreshedProviderSelection(s.stateDir, p, next)
		if err != nil || change == nil || len(change.next.Picked) != 1 || len(change.next.Excluded) != 1 || change.next.Excluded[0] != excluded {
			t.Fatal(i, change, err)
		}
		if err := service.SaveSelection(s.stateDir, change.next); err != nil {
			t.Fatal(err)
		}
		oldKey = change.next.Picked[0]
		p = next
	}
}

func TestSubscriptionStartupPrunesOnlyPrivateTemporaryFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	config := filepath.Join(t.TempDir(), "private", "config.json")
	for _, folder := range []string{dir, filepath.Join(dir, "profiles"), filepath.Join(dir, "observatory"), filepath.Dir(config)} {
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{filepath.Join(dir, ".subscription-txn-orphan"), filepath.Join(dir, ".handoff-orphan"), filepath.Join(dir, ".hydraroute-state-orphan"), filepath.Join(dir, "profiles", ".profile-orphan"), filepath.Join(dir, "observatory", ".status-orphan"), filepath.Join(filepath.Dir(config), ".hrcore-config-orphan.json")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("partial write"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	safe := filepath.Join(dir, "unrelated")
	if err := os.WriteFile(safe, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(safe, filepath.Join(dir, ".handoff-link")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if recovered, err := RecoverSubscriptionStartup(dir, config); recovered || err != nil {
			t.Fatal(recovered, err)
		}
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("orphan survived", path, err)
		}
	}
	if b, err := os.ReadFile(safe); err != nil || string(b) != "keep" {
		t.Fatal("unrelated file changed")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".handoff-link")); err != nil {
		t.Fatal("symlink was followed")
	}
}

func TestEquivalentSubscriptionConfigDoesNotHideServerChanges(t *testing.T) {
	s, _, h := generationFixture(t)
	before, _ := s.supervisor.SnapshotConfig()
	base, err := subscriptionBaseConfig(before, []subscriptionHandoff{h})
	if err != nil {
		t.Fatal(err)
	}
	var pretty bytes.Buffer
	if err = json.Indent(&pretty, base, "", "  "); err != nil {
		t.Fatal(err)
	}
	if !equivalentSubscriptionConfig(base, pretty.Bytes()) {
		t.Fatal("formatting changed runtime meaning")
	}
	changed := bytes.ReplaceAll(base, []byte("edge.example"), []byte("other.example"))
	if equivalentSubscriptionConfig(base, changed) {
		t.Fatal("endpoint change ignored")
	}
}

func TestMetadataCommitFailureRestoresBytesWithoutRuntimeRestart(t *testing.T) {
	s, p, h := generationFixture(t)
	other := p
	other.ID = "second"
	other.Port++
	if err := s.profileStore.Save(other); err != nil {
		t.Fatal(err)
	}
	originals := map[string][]byte{}
	for _, id := range []string{p.ID, other.ID} {
		originals[id], _ = os.ReadFile(filepath.Join(s.stateDir, "profiles", id+".profile"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.supervisor.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.supervisor.Stop(context.Background())
	pid := s.supervisor.Status().PID
	before, _ := s.supervisor.SnapshotConfig()
	base, err := subscriptionBaseConfig(before, []subscriptionHandoff{h})
	if err != nil {
		t.Fatal(err)
	}
	p.LastSubscriptionUpdate = 200
	other.Strategy = "invalid"
	_, err = s.applySubscriptionGeneration(ctx, service.CompileResult{Config: base}, []profiles.Profile{p, other}, nil, []subscriptionHandoff{h})
	if err == nil {
		t.Fatal("invalid second profile committed")
	}
	if s.supervisor.Status().PID != pid {
		t.Fatal("cache-only rollback restarted runtime")
	}
	for id, expected := range originals {
		actual, e := os.ReadFile(filepath.Join(s.stateDir, "profiles", id+".profile"))
		if e != nil || !bytes.Equal(actual, expected) {
			t.Fatal("encrypted profile not restored exactly", id, e)
		}
	}
	if _, err := os.Stat(filepath.Join(s.stateDir, subscriptionTxnName)); !os.IsNotExist(err) {
		t.Fatal("rollback journal not cleared", err)
	}
}

// Dashboard reads must not compete for the exclusive configuration operation
// lock. Only committed settings are published under the short settings lock.
func TestDashboardSettingsReadsDuringConfigurationOperation(t *testing.T) {
	s, _, _ := generationFixture(t)
	s.opMu.Lock()
	defer s.opMu.Unlock()
	for _, path := range []string{"/v1/l7/settings", "/v1/observatory/settings", "/v1/profiles", "/v1/routing", "/v1/runtime", "/v1/refresh/status", "/healthz", "/v1/geodata/status", "/v1/watchlist/status", "/v1/health/monitor", "/v1/health/settings", "/v1/events?limit=50", "/v1/health/diagnostics?limit=50"} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func(path string) { rr := httptest.NewRecorder(); s.mux.ServeHTTP(rr, localGet(path)); done <- rr }(path)
		select {
		case rr := <-done:
			if rr.Code != 200 {
				t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
			}
		case <-time.After(time.Second):
			t.Fatalf("read blocked behind configuration operation: %s", path)
		}
	}
}

// Saving shared routing during a valid transition must preserve the exact
// retained outbound and never retire it before fresh Observatory confirmation.
func TestRoutingSaveDuringPendingHandoff(t *testing.T) {
	s, p, h := generationFixture(t)
	defer s.closeWatchlist()
	before, err := s.supervisor.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	old, err := decodeHandoffConfig(before)
	if err != nil {
		t.Fatal(err)
	}
	retained := func(c handoffConfig) []byte {
		for _, o := range c.outbounds {
			if handoffString(o["tag"]) == h.RetainedTag {
				return handoffJSON(o)
			}
		}
		return nil
	}
	oldReserve := retained(old)
	if len(oldReserve) == 0 {
		t.Fatal("fixture reserve missing")
	}
	s.subscriptionFetcher = func(context.Context, string) (string, error) { return "", errors.New("unexpected provider fetch") }
	save := func(body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, localPut("/v1/routing", body))
		return rr
	}
	enabled := `{"enabled":true,"listen":"127.0.0.1","port":16232,"default_action":"direct","rules":[{"id":"geo","name":"Geo","enabled":true,"match_type":"domain","values":["geosite:google"],"action":"profile","profile_id":"pool"}]}`
	for _, body := range []string{enabled, strings.Replace(enabled, "\"enabled\":true", "\"enabled\":false", 1), enabled} {
		rr := save(body)
		if rr.Code != 200 {
			t.Fatalf("routing save %d %s", rr.Code, rr.Body.String())
		}
		cfg, found, err := s.routingStore.Load()
		if err != nil || !found || cfg.Enabled != strings.HasPrefix(body, `{"enabled":true`) {
			t.Fatal("routing not persisted", err)
		}
		data, err := s.supervisor.SnapshotConfig()
		if err != nil {
			t.Fatal(err)
		}
		next, err := decodeHandoffConfig(data)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(oldReserve, retained(next)) {
			t.Fatal("reserve changed")
		}
		if !sameSubscriptionPool(before, data, p.ID) {
			t.Fatal("pool changed")
		}
		records, err := s.activeHandoffs()
		if err != nil || len(records) != 1 || records[0].RetainedTag != h.RetainedTag {
			t.Fatal("handoff lost", err)
		}
		var root map[string]any
		if err := json.Unmarshal(data, &root); err != nil {
			t.Fatal(err)
		}
		hasShared := false
		for _, v := range root["inbounds"].([]any) {
			in := v.(map[string]any)
			if in["port"] == float64(16232) {
				hasShared = true
			}
		}
		if hasShared != cfg.Enabled {
			t.Fatal("shared listener mismatch")
		}
	}
	committed, _ := s.supervisor.SnapshotConfig()
	saved, _, _ := s.routingStore.Load()
	invalid := strings.Replace(enabled, "\"profile_id\":\"pool\"", "\"profile_id\":\"missing\"", 1)
	if rr := save(invalid); rr.Code != 422 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	after, _ := s.supervisor.SnapshotConfig()
	afterCfg, _, _ := s.routingStore.Load()
	a, _ := json.Marshal(saved)
	b, _ := json.Marshal(afterCfg)
	if !bytes.Equal(committed, after) || !bytes.Equal(a, b) {
		t.Fatal("invalid edit changed committed routing")
	}
	if err := os.WriteFile(filepath.Join(s.stateDir, subscriptionTxnName), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if rr := save(enabled); rr.Code != 409 {
		t.Fatal("pending transaction accepted", rr.Code)
	}
	if err := os.Remove(filepath.Join(s.stateDir, subscriptionTxnName)); err != nil {
		t.Fatal(err)
	}
	if err := saveHandoffRecords(s.stateDir, nil); err != nil {
		t.Fatal(err)
	}
	if rr := save(enabled); rr.Code != 409 {
		t.Fatal("orphaned reserve accepted", rr.Code)
	}
}

// DNS-only changes must keep every non-DNS field of the prepared generation,
// including the exact retained fallback, and still reject inconsistent state.
func TestDNSChangesDuringPendingHandoff(t *testing.T) {
	s, _, h := generationFixture(t)
	defer s.closeWatchlist()
	if err := s.supervisor.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.supervisor.Stop(context.Background())
	before, err := s.supervisor.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	var original map[string]json.RawMessage
	if err = json.Unmarshal(before, &original); err != nil {
		t.Fatal(err)
	}
	delete(original, "dns")
	baseline, _ := json.Marshal(original)
	call := func(action string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, localPost("/v1/dns/service", fmt.Sprintf(`{"action":%q}`, action)))
		return rr
	}
	// Use an available local UDP/TCP port.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := s.dns.Config()
	c.Port = pc.LocalAddr().(*net.UDPAddr).Port
	pc.Close()
	if err = s.dns.Save(c); err != nil {
		t.Fatal(err)
	}
	defer s.dns.Stop()
	assertState := func(enabled bool) {
		t.Helper()
		if !s.supervisor.Status().Running {
			t.Fatal("Xray no longer running")
		}
		raw, e := s.supervisor.SnapshotConfig()
		if e != nil {
			t.Fatal(e)
		}
		var cfg map[string]json.RawMessage
		if e = json.Unmarshal(raw, &cfg); e != nil {
			t.Fatal(e)
		}
		if (len(cfg["dns"]) > 0) != enabled {
			t.Fatal("DNS section mismatch")
		}
		delete(cfg, "dns")
		got, _ := json.Marshal(cfg)
		if !bytes.Equal(got, baseline) {
			t.Fatal("non-DNS generation changed")
		}
		records, e := s.activeHandoffs()
		if e != nil || len(records) != 1 || records[0].RetainedTag != h.RetainedTag {
			t.Fatal("reserve lost", e)
		}
		if s.dns.Config().Enabled != enabled || s.dns.Status()["running"].(bool) != enabled {
			t.Fatal("DNS status mismatch")
		}
	}
	if rr := call("start"); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	assertState(true)
	c = s.dns.Config()
	c.StatisticsEnabled = true
	body, _ := json.Marshal(c)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, localPut("/v1/dns", string(body)))
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	assertState(true)
	if rr := call("stop"); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	assertState(false)
	if err = os.WriteFile(filepath.Join(s.stateDir, subscriptionTxnName), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if rr := call("start"); rr.Code != 409 {
		t.Fatal("incomplete transaction accepted", rr.Code)
	}
	if err = os.Remove(filepath.Join(s.stateDir, subscriptionTxnName)); err != nil {
		t.Fatal(err)
	}
	if err = saveHandoffRecords(s.stateDir, nil); err != nil {
		t.Fatal(err)
	}
	if rr := call("start"); rr.Code != 409 {
		t.Fatal("orphaned reserve accepted", rr.Code)
	}
	if s.dns.Config().Enabled || s.dns.Status()["running"].(bool) {
		t.Fatal("rejected action changed listener")
	}
}

func TestIndependentOperationsDuringPendingHandoff(t *testing.T) {
	s, p, h := generationFixture(t)
	defer s.closeWatchlist()
	if err := s.supervisor.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.supervisor.Stop(context.Background())
	before, _ := s.supervisor.SnapshotConfig()
	retained := func(data []byte) []byte {
		c, e := decodeHandoffConfig(data)
		if e != nil {
			t.Fatal(e)
		}
		for _, o := range c.outbounds {
			if handoffString(o["tag"]) == h.RetainedTag {
				return handoffJSON(o)
			}
		}
		return nil
	}
	reserve := retained(before)
	call := func(req *http.Request, code int) {
		t.Helper()
		rr := httptest.NewRecorder()
		s.mux.ServeHTTP(rr, req)
		if rr.Code != code {
			t.Fatalf("%s %s: %d %s", req.Method, req.URL.Path, rr.Code, rr.Body.String())
		}
	}
	verify := func() {
		t.Helper()
		data, _ := s.supervisor.SnapshotConfig()
		if !bytes.Equal(reserve, retained(data)) {
			t.Fatal("reserve changed")
		}
		records, e := s.activeHandoffs()
		if e != nil || len(records) != 1 || records[0].RetainedTag != h.RetainedTag {
			t.Fatal("handoff lost", e)
		}
	}
	newProfile := `{"id":"second","source_id":"second-source","enabled":true,"port":16239,"strategy":"leastPing","subscription_url":"https://example.org/second"}`
	call(localPost("/v1/profiles", newProfile), 200)
	verify()
	call(localPost("/v1/profiles", newProfile), 409)
	verify()
	s.subscriptionFetcher = func(_ context.Context, url string) (string, error) {
		if url != "https://example.org/second" {
			return "", fmt.Errorf("unexpected existing source fetch")
		}
		return "vless://00000000-0000-4000-8000-000000000001@new.example:443#second", nil
	}
	call(localPost("/v1/profiles/refresh", `{"profile_id":"second"}`), 200)
	verify()
	data, _ := s.supervisor.SnapshotConfig()
	if len(appliedMonitorPools(data)["second"]) != 1 || !sameSubscriptionPool(before, data, p.ID) {
		t.Fatal("new pool not applied or old pool changed")
	}
	call(localPut("/v1/selections", `{"id":"second","source_id":"second-source","pick_mode":"auto"}`), 200)
	verify()
	call(localPut("/v1/l7/settings", `{"enabled":true,"http":true,"tls":true,"quic":true}`), 200)
	verify()
	call(localPut("/v1/observatory/settings", `{"probe_interval_seconds":60}`), 200)
	verify()
	if !s.supervisor.Status().Running {
		t.Fatal("runtime stopped unexpectedly")
	}
	if err := s.supervisor.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Delete a profile unrelated to the reserve while runtime is stopped.
	req := localPost("/v1/profiles", `{"id":"second"}`)
	req.Method = http.MethodDelete
	call(req, 200)
	verify()
	// Explicitly disable owner; only its own reserve should be retired.
	call(localPut("/v1/profiles", `{"id":"pool","enabled":false}`), 200)
	records, e := s.activeHandoffs()
	if e != nil || len(records) != 0 {
		t.Fatal(records, e)
	}
	data, _ = s.supervisor.SnapshotConfig()
	if retained(data) != nil {
		t.Fatal("disabled profile retained active reserve")
	}
	stored, e := s.profileStore.Get(p.ID)
	if e != nil || stored.Enabled {
		t.Fatal("disable not saved", e)
	}
}
