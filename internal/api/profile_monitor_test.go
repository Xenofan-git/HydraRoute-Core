package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/xrayapi"
)

func TestProfileMonitorAggregatesOnlyEligibleMeasuredNodes(t *testing.T) {
	p := profiles.Profile{ID: "pool", Enabled: true, SubscriptionURL: "https://example.org/secret"}
	preview := service.ProfilePreview{}
	for _, name := range []string{"a", "b", "c", "d", "e", "filtered", "excluded", "unpicked"} {
		preview.Nodes = append(preview.Nodes, service.PreviewNode{Key: parser.ServerKey{Source: "source", Name: name}, Name: name, Picked: name != "unpicked", Filtered: name == "filtered", Excluded: name == "excluded"})
	}
	key := func(i int) string { raw, _ := json.Marshal(preview.Nodes[i].Key); return string(raw) }
	tag := func(i int) string { return compiler.OutboundTag(p.ID, key(i)) }
	live := map[string]xrayapi.OutboundStatus{tag(0): {Tag: tag(0), Alive: true, DelayMS: 100, LastTryTime: 1000}, tag(1): {Tag: tag(1), Alive: true, DelayMS: 200, LastTryTime: 1001}, tag(2): {Tag: tag(2), Alive: false, LastTryTime: 1002}, tag(3): {Tag: tag(3), Alive: true, LastTryTime: 0}, tag(5): {Tag: tag(5), Alive: true, DelayMS: 900, LastTryTime: 1003}}
	cache := map[string]xrayapi.OutboundStatus{key(3): {Tag: tag(3), Alive: true, LastTryTime: 900}}
	got := summarizeProfileMonitor(p, preview, true, live, cache, []string{tag(1)})
	if got.Total != 8 || got.Eligible != 5 || got.Alive != 2 || got.Offline != 1 || got.Stale != 1 || got.Unknown != 1 || got.AverageDelayMS == nil || *got.AverageDelayMS != 150 || got.LastMeasurement.Unix() != 1002 || got.CurrentName != "b" || got.CurrentKind != "candidate" || got.State != "measured" {
		t.Fatalf("%+v", got)
	}
	got = summarizeProfileMonitor(p, preview, false, live, cache, []string{tag(1)})
	if got.State != "unavailable" || got.Alive != 0 || got.Offline != 0 || got.Unknown != 4 || got.Stale != 1 || got.AverageDelayMS != nil || got.CurrentName != "" {
		t.Fatalf("%+v", got)
	}
	p.Enabled = false
	got = summarizeProfileMonitor(p, preview, true, live, cache, []string{tag(1)})
	if got.State != "disabled" || got.Alive != 0 || got.CurrentName != "" {
		t.Fatalf("%+v", got)
	}
	p.Enabled = true
	got = summarizeProfileMonitor(p, service.ProfilePreview{Nodes: preview.Nodes[:1]}, true, live, nil, nil)
	if got.CurrentName != "a" || got.CurrentKind != "configured" || got.Alive != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestProfileMonitorListsAllSourceTypesWithoutFetching(t *testing.T) {
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	link := "vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge"
	for _, p := range []profiles.Profile{
		{ID: "foreign", SourceID: "source", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/secret-subscription", CachedSubscription: link},
		{ID: "manual", SourceID: "source", Enabled: true, Port: 16232, Links: []string{link}},
		{ID: "inline", SourceID: "source", Enabled: false, Port: 16233, Subscription: link},
		{ID: "uncached", SourceID: "source", Enabled: true, Port: 16234, SubscriptionURL: "https://example.org/no-download"},
	} {
		if err := s.profileStore.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRecorder()
	s.mux.ServeHTTP(r, localGet("/v1/monitor/profiles"))
	if r.Code != 200 || strings.Contains(r.Body.String(), "secret-subscription") || strings.Contains(r.Body.String(), "edge.example") {
		t.Fatal(r.Code, r.Body.String())
	}
	var got struct {
		Profiles []profileMonitorRow `json:"profiles"`
	}
	if json.Unmarshal(r.Body.Bytes(), &got) != nil || len(got.Profiles) != 4 {
		t.Fatal(r.Body.String())
	}
	rows := map[string]profileMonitorRow{}
	for _, row := range got.Profiles {
		rows[row.ID] = row
	}
	if rows["foreign"].Input != "url" || rows["foreign"].Eligible != 1 || rows["foreign"].State != "unavailable" || rows["manual"].Input != "links" || rows["manual"].Unknown != 1 || rows["inline"].Input != "inline" || rows["inline"].State != "disabled" || rows["uncached"].State != "source_unavailable" {
		t.Fatal(rows)
	}
}

func TestProfileMonitorFallsBackToAppliedPool(t *testing.T) {
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	p := profiles.Profile{ID: "foreign", SourceID: "source", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/sub", CachedSubscription: "not a subscription"}
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	tag := "hr_foreign_abcdef123456"
	data := []byte(`{"outbounds":[{"tag":"hr_foreign_abcdef123456"},{"tag":"hr_other_abcdef123456"}],"routing":{"balancers":[{"tag":"hr_bal_foreign","selector":["hr_foreign_abcdef123456","hr_foreign_abcdef123456","hr_other_abcdef123456","hr_foreign_123456abcdef"]}]}}`)
	pools := appliedMonitorPools(data)
	if len(pools["foreign"]) != 1 || pools["foreign"][0] != tag {
		t.Fatal(pools)
	}
	if err := s.supervisor.Prepare(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, localGet("/v1/monitor/profiles"))
	var got struct {
		Profiles []profileMonitorRow `json:"profiles"`
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &got) != nil || len(got.Profiles) != 1 || !got.Profiles[0].AppliedPool || got.Profiles[0].Eligible != 1 || got.Profiles[0].Unknown != 1 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	row := s.summarizeAppliedMonitor(p, pools["foreign"], true, map[string]xrayapi.OutboundStatus{tag: {Tag: tag, Alive: true, DelayMS: 123, LastTryTime: 1000}}, nil)
	if !row.AppliedPool || row.State != "measured" || row.Alive != 1 || row.AverageDelayMS == nil || *row.AverageDelayMS != 123 || row.CurrentName != "" {
		t.Fatal(row)
	}
}
