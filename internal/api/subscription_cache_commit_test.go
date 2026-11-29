package api

import (
	"bytes"
	"context"
	"hydraroute.local/core/internal/profiles"
	hrruntime "hydraroute.local/core/internal/runtime"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderRefreshPreservesCacheOnUnusableResponse(t *testing.T) {
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	old := "vless://00000000-0000-4000-8000-000000000001@edge.example:443#old"
	p := profiles.Profile{ID: "source", SourceID: "provider", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/sub", CachedSubscription: old, LastSubscriptionUpdate: 100}
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.refreshProfilesCachedLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := s.supervisor.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	s.subscriptionFetcher = func(context.Context, string) (string, error) {
		return "hysteria2://test@edge.example:443?unknown_option=1#bad", nil
	}
	if _, err := s.refreshProfilesLocked(context.Background()); err == nil {
		t.Fatal("accepted unusable source")
	}
	got, err := s.profileStore.Get(p.ID)
	if err != nil || got.CachedSubscription != old || got.LastSubscriptionUpdate != 100 {
		t.Fatal("cache changed", err)
	}
	after, err := s.supervisor.SnapshotConfig()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("config changed", err)
	}
	s.subscriptionFetcher = func(context.Context, string) (string, error) {
		return strings.ReplaceAll(old, "#old", "#new") + "\nhysteria2://test@edge.example:443?unknown_option=1#bad", nil
	}
	if _, err := s.refreshProfilesLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err = s.profileStore.Get(p.ID)
	if err != nil || !strings.Contains(got.CachedSubscription, "#new") || got.LastSubscriptionUpdate <= 100 {
		t.Fatal("cache not committed", err)
	}
}

func TestProviderBatchFailureDoesNotCommitEarlierDownload(t *testing.T) {
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	old := "vless://00000000-0000-4000-8000-000000000001@edge.example:443#old"
	for i, id := range []string{"alpha", "beta"} {
		p := profiles.Profile{ID: id, SourceID: "provider", Enabled: true, Port: uint16(16231 + i), SubscriptionURL: "https://example.org/" + id, CachedSubscription: old, LastSubscriptionUpdate: 100}
		if err := s.profileStore.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.refreshProfilesCachedLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := s.supervisor.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	s.subscriptionFetcher = func(_ context.Context, url string) (string, error) {
		if strings.HasSuffix(url, "alpha") {
			return strings.ReplaceAll(old, "#old", "#new"), nil
		}
		return "broken response", nil
	}
	if _, err := s.refreshProfilesLocked(context.Background()); err == nil {
		t.Fatal("invalid batch succeeded")
	}
	for _, id := range []string{"alpha", "beta"} {
		p, err := s.profileStore.Get(id)
		if err != nil || p.CachedSubscription != old || p.LastSubscriptionUpdate != 100 {
			t.Fatal("cache changed for", id, err)
		}
	}
	after, err := s.supervisor.SnapshotConfig()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("config changed", err)
	}
}

func TestProviderRefreshValidationFailureRetainsOldCache(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "xray")
	script := "#!/bin/sh\nif [ \"$2\" = -test ]; then\n if grep -q new.example \"$4\"; then exit 1; fi\n exit 0\nfi\ntrap 'exit 0' TERM\nwhile :; do sleep 0.1; done\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	sup, err := hrruntime.NewSupervisor(bin, filepath.Join(dir, "private", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewWithStateDir(sup, filepath.Join(dir, "state"))
	old := "vless://00000000-0000-4000-8000-000000000001@old.example:443#old"
	p := profiles.Profile{ID: "source", SourceID: "provider", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/sub", CachedSubscription: old, LastSubscriptionUpdate: 100}
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.refreshProfilesCachedLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sup.Stop(context.Background())
	pid := sup.Status().PID
	before, err := sup.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	s.subscriptionFetcher = func(context.Context, string) (string, error) {
		return strings.ReplaceAll(old, "old.example", "new.example"), nil
	}
	if _, err := s.refreshProfilesLocked(context.Background()); err == nil {
		t.Fatal("invalid runtime configuration succeeded")
	}
	if st := sup.Status(); !st.Running || st.PID != pid {
		t.Fatal("invalid candidate interrupted runtime", st)
	}
	p, err = s.profileStore.Get(p.ID)
	if err != nil || p.CachedSubscription != old || p.LastSubscriptionUpdate != 100 {
		t.Fatal("cache changed", err)
	}
	after, err := sup.SnapshotConfig()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("prepared config changed", err)
	}
}
