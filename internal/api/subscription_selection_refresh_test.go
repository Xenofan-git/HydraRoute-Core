package api

import (
	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/state"
	"path/filepath"
	"testing"
)

func TestProviderRefreshAddsNewIdentitiesWithoutUndoingExclusions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	link := "vless://00000000-0000-4000-8000-000000000001@edge.example:443#"
	old := profiles.Profile{ID: "pool", SourceID: "source", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/sub", CachedSubscription: link + "picked\n" + link + "unpicked\n" + link + "excluded"}
	key := func(name string) parser.ServerKey { return parser.ServerKey{Source: old.SourceID, Name: name} }
	selection := state.Profile{ID: old.ID, SourceID: old.SourceID, PickMode: "manual", Picked: []parser.ServerKey{key("picked")}, Excluded: []parser.ServerKey{key("excluded")}}
	if err := service.SaveSelection(dir, selection); err != nil {
		t.Fatal(err)
	}
	next := old
	next.CachedSubscription = old.CachedSubscription + "\n" + link + "new"
	change, err := refreshedProviderSelection(dir, old, next)
	if err != nil || change == nil || len(change.next.Picked) != 2 || change.next.Picked[1] != key("new") || len(change.next.Excluded) != 1 {
		t.Fatal(change, err)
	}
	got, err := service.LoadSelection(dir, old.ID)
	if err != nil || len(got.Picked) != 1 {
		t.Fatal("selection changed before commit", err)
	}
}
