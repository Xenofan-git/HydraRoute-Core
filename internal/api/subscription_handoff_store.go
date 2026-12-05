package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"hydraroute.local/core/internal/state"
)

// Handoff records contain only exact local pool tags and the original
// balancing policy, never subscription links or outbound credentials.
// The prepared private Xray config is the source of truth for whether a
// recorded transition actually took effect.
type handoffRecords struct {
	Version int                   `json:"version"`
	Pending []subscriptionHandoff `json:"pending"`
}

func saveHandoffRecords(dir string, pending []subscriptionHandoff) error {
	if dir == "" {
		return fmt.Errorf("handoff state directory unavailable")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("handoff state directory must be private")
	}
	if len(pending) > 256 {
		return fmt.Errorf("too many subscription handoffs")
	}
	if len(pending) == 0 {
		return removeTxnFile(filepath.Join(dir, "subscription-handoff.json"))
	}
	data, err := json.Marshal(handoffRecords{Version: 1, Pending: pending})
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return fmt.Errorf("handoff metadata too large")
	}
	f, err := os.CreateTemp(dir, ".handoff-*")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(path, filepath.Join(dir, "subscription-handoff.json")); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func loadHandoffRecords(dir string) ([]subscriptionHandoff, error) {
	if dir == "" {
		return nil, nil
	}
	path := filepath.Join(dir, "subscription-handoff.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 2<<20 {
		return nil, fmt.Errorf("invalid private handoff metadata")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file handoffRecords
	if json.Unmarshal(data, &file) != nil || file.Version != 1 || len(file.Pending) > 256 {
		return nil, fmt.Errorf("invalid handoff metadata")
	}
	return file.Pending, nil
}

// Exact membership and ownership checks, not prefix-only matching.
func validateHandoffRecord(h subscriptionHandoff, c handoffConfig, pools map[string][]string) bool {
	if state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{{ID: h.ProfileID, SourceID: "handoff", PickMode: "auto"}}}) != nil {
		return false
	}
	if !strings.HasPrefix(h.RetainedTag, "hr_handoff_"+h.ProfileID+"_") || len(h.NewTags) == 0 {
		return false
	}
	actual := pools[h.ProfileID]
	if len(actual) != len(h.NewTags) {
		return false
	}
	selected := map[string]bool{}
	for _, t := range actual {
		selected[t] = true
	}
	seen := map[string]bool{}
	for _, t := range h.NewTags {
		if !selected[t] || seen[t] {
			return false
		}
		seen[t] = true
	}
	if !selected[h.OriginalFallback] || selected[h.RetainedTag] {
		return false
	}
	var strategy struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(h.OriginalStrategy, &strategy) != nil {
		return false
	}
	switch strategy.Type {
	case "leastPing", "random", "roundRobin":
	default:
		return false
	}
	count := 0
	for _, o := range c.outbounds {
		if handoffString(o["tag"]) == h.RetainedTag {
			count++
		}
	}
	if count != 1 {
		return false
	}
	for _, b := range c.balancers {
		if handoffString(b["tag"]) == "hr_bal_"+h.ProfileID {
			return handoffString(b["fallbackTag"]) == h.RetainedTag
		}
	}
	return false
}

// Discard metadata from transactions that never reached the prepared config
// or whose cleanup already completed. An orphaned fallback fails closed.
func reconcileHandoffRecords(data []byte, records []subscriptionHandoff) ([]subscriptionHandoff, error) {
	if len(data) == 0 {
		return nil, nil
	}
	c, err := decodeHandoffConfig(data)
	if err != nil {
		if len(records) == 0 {
			return nil, nil
		}
		return nil, err
	}
	pools := appliedMonitorPools(data)
	pending := make([]subscriptionHandoff, 0, len(records))
	active := map[string]bool{}
	for _, b := range c.balancers {
		tag := handoffString(b["fallbackTag"])
		if strings.HasPrefix(tag, "hr_handoff_") {
			active[tag] = true
		}
	}
	used := map[string]bool{}
	for _, h := range records {
		if !active[h.RetainedTag] {
			continue
		}
		if used[h.RetainedTag] || !validateHandoffRecord(h, c, pools) {
			return nil, fmt.Errorf("handoff metadata does not match prepared pool")
		}
		used[h.RetainedTag] = true
		pending = append(pending, h)
	}
	if len(used) != len(active) {
		return nil, fmt.Errorf("prepared fallback has no matching handoff record")
	}
	return pending, nil
}

// Restore original strategy and pick a known healthy replacement fallback.
// Never remove the retained outbound of another pending profile.
func finishPreparedHandoff(data []byte, h subscriptionHandoff, alive []string) ([]byte, error) {
	c, err := decodeHandoffConfig(data)
	if err != nil {
		return nil, err
	}
	if !validateHandoffRecord(h, c, appliedMonitorPools(data)) {
		return nil, fmt.Errorf("prepared handoff changed")
	}
	aliveSet := map[string]bool{}
	for _, tag := range alive {
		aliveSet[tag] = true
	}
	replacement := ""
	for _, tag := range h.NewTags {
		if aliveSet[tag] {
			replacement = tag
			if tag == h.OriginalFallback {
				break
			}
		}
	}
	if replacement == "" {
		return nil, fmt.Errorf("no confirmed new fallback")
	}
	for _, b := range c.balancers {
		if handoffString(b["tag"]) == "hr_bal_"+h.ProfileID {
			b["fallbackTag"] = handoffJSON(replacement)
			b["strategy"] = h.OriginalStrategy
		}
	}
	filtered := c.outbounds[:0]
	for _, o := range c.outbounds {
		if handoffString(o["tag"]) != h.RetainedTag {
			filtered = append(filtered, o)
		}
	}
	c.outbounds = filtered
	var selectors []string
	if json.Unmarshal(c.observatory["subjectSelector"], &selectors) != nil {
		return nil, fmt.Errorf("invalid Observatory selectors")
	}
	keep := selectors[:0]
	for _, tag := range selectors {
		if tag != h.RetainedTag {
			keep = append(keep, tag)
		}
	}
	c.observatory["subjectSelector"] = handoffJSON(keep)
	return c.encode()
}
