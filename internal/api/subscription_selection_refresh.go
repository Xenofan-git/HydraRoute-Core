package api

import (
	"fmt"
	"os"
	"reflect"

	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/state"
)

type refreshedSelection struct {
	previous state.Profile
	next     state.Profile
}

// New source identities become eligible on a provider refresh. Preserve
// explicit exclusions and manual deselections of previously known members;
// normal filter evaluation remains in the compiler, not in the identity set.
func refreshedProviderSelection(dir string, old, next profiles.Profile) (*refreshedSelection, error) {
	selection, err := service.LoadSelection(dir, old.ID)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read previous selection")
	}
	if selection.SourceID != old.SourceID {
		return nil, fmt.Errorf("saved selection does not match source")
	}
	if selection.PickMode != "manual" {
		return nil, nil
	}
	prior, _, err := parser.ParseProviderSubscription(old.SourceID, old.CachedSubscription)
	if err != nil {
		return nil, fmt.Errorf("cannot distinguish previously deselected members; previous selection retained")
	}
	current, _, err := parser.ParseProviderSubscription(next.SourceID, next.CachedSubscription)
	if err != nil {
		return nil, fmt.Errorf("cannot parse replacement selection")
	}
	known := map[parser.ServerKey]bool{}
	for _, n := range prior {
		known[n.Key] = true
	}
	blocked := map[parser.ServerKey]bool{}
	for _, key := range selection.Excluded {
		blocked[key] = true
	}
	picked := map[parser.ServerKey]bool{}
	for _, key := range selection.Picked {
		picked[key] = true
	}
	updated := selection
	updated.Picked = nil
	for _, n := range current {
		if !blocked[n.Key] && (picked[n.Key] || !known[n.Key]) {
			updated.Picked = append(updated.Picked, n.Key)
			picked[n.Key] = true
		}
	}
	if reflect.DeepEqual(updated.Picked, selection.Picked) {
		return nil, nil
	}
	if err := state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{updated}}); err != nil {
		return nil, fmt.Errorf("replacement selection is invalid")
	}
	return &refreshedSelection{previous: selection, next: updated}, nil
}
