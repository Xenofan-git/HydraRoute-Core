package api

import (
	"context"
	"encoding/json"
	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/xrayapi"
	"path/filepath"
	"testing"
	"time"
)

func TestPrepareSubscriptionHandoffRetainsOnlyConfirmedLocalMember(t *testing.T) {
	makeConfig := func(key string) []byte {
		b, e := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "pool", Enabled: true, Port: 16231, Strategy: "roundRobin", Nodes: []compiler.Node{{Key: key, Outbound: json.RawMessage(`{"protocol":"freedom"}`)}}}}})
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	old, newConfig := makeConfig("old"), makeConfig("new")
	oldTag := compiler.OutboundTag("pool", "old")
	newTag := compiler.OutboundTag("pool", "new")
	now := time.Now()
	oldAlive := xrayapi.OutboundStatus{Tag: oldTag, Alive: true, DelayMS: 5, LastTryTime: now.Unix()}
	data, state, err := prepareSubscriptionHandoff(old, newConfig, "pool", oldTag, []xrayapi.OutboundStatus{oldAlive}, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.NewTags) != 1 || state.NewTags[0] != newTag || state.OriginalFallback != newTag || state.RetainedTag == oldTag || state.RetainedTag == newTag {
		t.Fatal(state)
	}
	c, err := decodeHandoffConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if handoffString(c.balancers[0]["fallbackTag"]) != state.RetainedTag {
		t.Fatal("fallback not retained")
	}
	var strategy struct{ Type string }
	_ = json.Unmarshal(c.balancers[0]["strategy"], &strategy)
	if strategy.Type != "leastPing" {
		t.Fatal("unmeasured new pool not gated")
	}
	if got := appliedMonitorPools(data)["pool"]; len(got) != 1 || got[0] != newTag {
		t.Fatal(got)
	}
	oldAlive.Stale = true
	if _, _, e := prepareSubscriptionHandoff(old, newConfig, "pool", oldTag, []xrayapi.OutboundStatus{oldAlive}, now, time.Minute); e == nil {
		t.Fatal("stale measurement accepted")
	}
	oldAlive.Stale = false
	oldAlive.Tag = compiler.OutboundTag("other", "old")
	if _, _, e := prepareSubscriptionHandoff(old, newConfig, "pool", oldAlive.Tag, []xrayapi.OutboundStatus{oldAlive}, now, time.Minute); e == nil {
		t.Fatal("cross-profile member accepted")
	}
}
func TestSubscriptionHandoffRequiresTwoFreshDistinctRounds(t *testing.T) {
	h := subscriptionHandoff{NewTags: []string{"new-a", "new-b"}, RetainedTag: "old"}
	start := time.Now().Add(-time.Minute)
	now := time.Now()
	r := xrayapi.RoundStatus{Sequence: 1, CompletedAt: start.Add(time.Second), Measured: []string{"new-a", "new-b", "old"}, Alive: []string{"new-a", "old"}}
	if h.confirm(10, start, now, r) || h.confirm(10, start, now, r) {
		t.Fatal("repeated sample released fallback")
	}
	r.Sequence = 2
	r.Alive = []string{"old"}
	if h.confirm(10, start, now, r) {
		t.Fatal("old-only health released fallback")
	}
	r.Sequence = 3
	r.Alive = []string{"new-b"}
	if h.confirm(10, start, now, r) {
		t.Fatal("one success released fallback")
	}
	r.Sequence = 4
	if !h.confirm(10, start, now, r) {
		t.Fatal("two successes did not release fallback")
	}
	r.Sequence = 1
	if h.confirm(11, start.Add(10*time.Second), now, r) {
		t.Fatal("old generation accepted")
	}
	r.CompletedAt = start.Add(11 * time.Second)
	if h.confirm(11, start.Add(10*time.Second), now, r) {
		t.Fatal("new generation released too soon")
	}
	r.Sequence = 2
	r.Measured = []string{"new-a"}
	if h.confirm(11, start.Add(10*time.Second), now, r) {
		t.Fatal("partial round accepted")
	}
}

func TestHandoffMetadataRecoveryAndCleanup(t *testing.T) {
	makeConfig := func(key string) []byte {
		data, err := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "pool", Enabled: true, Port: 16231, Strategy: "random", Nodes: []compiler.Node{{Key: key, Outbound: json.RawMessage(`{"protocol":"freedom"}`)}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	previous, next := makeConfig("old"), makeConfig("new")
	now := time.Now()
	tag := compiler.OutboundTag("pool", "old")
	prepared, h, err := prepareSubscriptionHandoff(previous, next, "pool", tag, []xrayapi.OutboundStatus{{Tag: tag, Alive: true, DelayMS: 1, LastTryTime: now.Unix()}}, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "state")
	h.Confirmations = 1
	h.PID = 123
	if err := saveHandoffRecords(dir, []subscriptionHandoff{*h}); err != nil {
		t.Fatal(err)
	}
	records, err := loadHandoffRecords(dir)
	if err != nil || len(records) != 1 || records[0].Confirmations != 0 || records[0].PID != 0 {
		t.Fatal(records, err)
	}
	pending, err := reconcileHandoffRecords(prepared, records)
	if err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	if _, err := reconcileHandoffRecords(prepared, nil); err == nil {
		t.Fatal("orphaned fallback accepted")
	}
	if _, err := finishPreparedHandoff(prepared, *h, []string{h.RetainedTag}); err == nil {
		t.Fatal("old-only round allowed cleanup")
	}
	final, err := finishPreparedHandoff(prepared, *h, h.NewTags)
	if err != nil {
		t.Fatal(err)
	}
	c, err := decodeHandoffConfig(final)
	if err != nil {
		t.Fatal(err)
	}
	var restored struct{ Type string }
	_ = json.Unmarshal(c.balancers[0]["strategy"], &restored)
	if handoffString(c.balancers[0]["fallbackTag"]) != h.NewTags[0] || restored.Type != "random" {
		t.Fatal("original strategy not restored")
	}
	for _, o := range c.outbounds {
		if handoffString(o["tag"]) == h.RetainedTag {
			t.Fatal("temporary member survived cleanup")
		}
	}
	if pending, err := reconcileHandoffRecords(final, records); err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
	if pending, err := reconcileHandoffRecords(previous, records); err != nil || len(pending) != 0 {
		t.Fatal("unapplied transition accepted", pending, err)
	}
}

func TestHandoffViewReportsReserveWithoutExposingConfiguration(t *testing.T) {
	makeConfig := func(key string) []byte {
		data, err := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "pool", Enabled: true, Port: 16231, Strategy: "leastPing", Nodes: []compiler.Node{{Key: key, Outbound: json.RawMessage(`{"protocol":"freedom"}`)}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	now := time.Now()
	oldTag := compiler.OutboundTag("pool", "old")
	newTag := compiler.OutboundTag("pool", "new")
	data, h, err := prepareSubscriptionHandoff(makeConfig("old"), makeConfig("new"), "pool", oldTag, []xrayapi.OutboundStatus{{Tag: oldTag, Alive: true, DelayMS: 5, LastTryTime: now.Unix()}}, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h.RetainedName = "Old fixture"
	if err = saveHandoffRecords(s.stateDir, []subscriptionHandoff{*h}); err != nil {
		t.Fatal(err)
	}
	if err = s.supervisor.Prepare(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	rows := map[string]xrayapi.OutboundStatus{h.RetainedTag: {Tag: h.RetainedTag, Alive: true, LastTryTime: now.Unix()}}
	v := s.handoffViews(true, rows)["pool"]
	if v == nil || !v.UsingFallback || v.Name != "Old fixture" || v.State != "alive" {
		t.Fatal(v)
	}
	rows[newTag] = xrayapi.OutboundStatus{Tag: newTag, Alive: true, LastTryTime: now.Unix()}
	if v = s.handoffViews(true, rows)["pool"]; v == nil || v.UsingFallback {
		t.Fatal(v)
	}
	if v = s.handoffViews(false, rows)["pool"]; v == nil || v.UsingFallback || v.State != "unknown" {
		t.Fatal(v)
	}
}
