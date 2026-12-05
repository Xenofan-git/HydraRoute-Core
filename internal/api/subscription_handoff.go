package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"hydraroute.local/core/internal/xrayapi"
)

// Prepared handoff metadata is credential-free. The retained outbound is
// copied from the locally validated previous config, never from a failed
// subscription download or a measurement cache.
type subscriptionHandoff struct {
	CreatedAt        time.Time       `json:"created_at,omitempty"`
	GenerationAt     time.Time       `json:"generation_at,omitempty"`
	RetryAfter       time.Time       `json:"retry_after,omitempty"`
	ProfileID        string          `json:"profile_id"`
	RetainedTag      string          `json:"retained_tag"`
	OriginalTag      string          `json:"original_tag,omitempty"`
	RetainedName     string          `json:"retained_name,omitempty"`
	NewTags          []string        `json:"new_tags"`
	OriginalFallback string          `json:"original_fallback"`
	OriginalStrategy json.RawMessage `json:"original_strategy"`
	PID              int             `json:"-"`
	LastSequence     uint64          `json:"-"`
	Confirmations    int             `json:"-"`
	Started          time.Time       `json:"-"`
}

type handoffConfig struct {
	root        map[string]json.RawMessage
	routing     map[string]json.RawMessage
	outbounds   []map[string]json.RawMessage
	balancers   []map[string]json.RawMessage
	observatory map[string]json.RawMessage
}

func decodeHandoffConfig(data []byte) (handoffConfig, error) {
	var c handoffConfig
	if json.Unmarshal(data, &c.root) != nil || c.root == nil {
		return c, fmt.Errorf("invalid prepared config")
	}
	if json.Unmarshal(c.root["outbounds"], &c.outbounds) != nil || json.Unmarshal(c.root["routing"], &c.routing) != nil || c.routing == nil || json.Unmarshal(c.routing["balancers"], &c.balancers) != nil {
		return c, fmt.Errorf("invalid prepared pool")
	}
	if raw := c.root["observatory"]; len(raw) > 0 {
		if json.Unmarshal(raw, &c.observatory) != nil {
			return c, fmt.Errorf("invalid Observatory config")
		}
	}
	return c, nil
}
func handoffString(raw json.RawMessage) string { var s string; _ = json.Unmarshal(raw, &s); return s }
func handoffJSON(v any) json.RawMessage        { b, _ := json.Marshal(v); return b }
func (c handoffConfig) encode() ([]byte, error) {
	c.root["outbounds"] = handoffJSON(c.outbounds)
	c.routing["balancers"] = handoffJSON(c.balancers)
	c.root["routing"] = handoffJSON(c.routing)
	if c.observatory != nil {
		c.root["observatory"] = handoffJSON(c.observatory)
	}
	return json.Marshal(c.root)
}

// prepareSubscriptionHandoff builds a candidate configuration for isolated
// validation. It does NOT apply it. Hold the exact previously measured working
// member as fallback outside the new selector set. Temporarily use leastPing
// so random/roundRobin cannot pick unmeasured members. No cross-profile
// selection is permitted.
func prepareSubscriptionHandoff(previous, next []byte, profileID, candidate string, observations []xrayapi.OutboundStatus, now time.Time, maxAge time.Duration) ([]byte, *subscriptionHandoff, error) {
	oldPool := appliedMonitorPools(previous)[profileID]
	newPool := appliedMonitorPools(next)[profileID]
	if len(oldPool) == 0 || len(newPool) == 0 {
		return nil, nil, fmt.Errorf("handoff requires both prepared pools")
	}
	eligible := map[string]bool{}
	for _, tag := range oldPool {
		eligible[tag] = true
	}
	var selected *xrayapi.OutboundStatus
	for _, st := range observations {
		age := now.Sub(time.Unix(st.LastTryTime, 0))
		if !eligible[st.Tag] || !st.Alive || st.Stale || st.LastTryTime <= 0 || st.DelayMS < 0 || age < 0 || age > maxAge {
			continue
		}
		if selected == nil || st.Tag == candidate || (selected.Tag != candidate && st.DelayMS < selected.DelayMS) {
			v := st
			selected = &v
		}
	}
	if selected == nil {
		return nil, nil, fmt.Errorf("no confirmed previous working member")
	}
	old, err := decodeHandoffConfig(previous)
	if err != nil {
		return nil, nil, err
	}
	dest, err := decodeHandoffConfig(next)
	if err != nil {
		return nil, nil, err
	}
	if dest.observatory == nil {
		return nil, nil, fmt.Errorf("handoff requires Observatory")
	}
	var retained map[string]json.RawMessage
	for _, out := range old.outbounds {
		if handoffString(out["tag"]) == selected.Tag {
			retained = out
			break
		}
	}
	if retained == nil {
		return nil, nil, fmt.Errorf("previous working outbound missing")
	}
	raw, err := json.Marshal(retained)
	if err != nil {
		return nil, nil, err
	}
	digest := sha256.Sum256(raw)
	holdTag := "hr_handoff_" + profileID + "_" + hex.EncodeToString(digest[:6])
	for _, out := range dest.outbounds {
		if handoffString(out["tag"]) == holdTag {
			return nil, nil, fmt.Errorf("duplicate handoff tag")
		}
	}
	var bal map[string]json.RawMessage
	for _, b := range dest.balancers {
		if handoffString(b["tag"]) == "hr_bal_"+profileID {
			bal = b
			break
		}
	}
	if bal == nil {
		return nil, nil, fmt.Errorf("new balancer missing")
	}
	state := &subscriptionHandoff{CreatedAt: now.UTC(), GenerationAt: now.UTC(), ProfileID: profileID, RetainedTag: holdTag, OriginalTag: selected.Tag, NewTags: append([]string(nil), newPool...), OriginalFallback: handoffString(bal["fallbackTag"]), OriginalStrategy: append(json.RawMessage(nil), bal["strategy"]...)}
	retained["tag"] = handoffJSON(holdTag)
	dest.outbounds = append(dest.outbounds, retained)
	bal["fallbackTag"] = handoffJSON(holdTag)
	bal["strategy"] = handoffJSON(map[string]string{"type": "leastPing"})
	// Keep the old member measurable, without making it a new pool member.
	var subjects []string
	if json.Unmarshal(dest.observatory["subjectSelector"], &subjects) != nil {
		return nil, nil, fmt.Errorf("invalid Observatory selectors")
	}
	dest.observatory["subjectSelector"] = handoffJSON(append(subjects, holdTag))
	data, err := dest.encode()
	return data, state, err
}

// A new runtime generation needs two distinct, consecutive, complete
// successful rounds. Polling the same round, stale cached results, failures
// and old-generation timestamps cannot advance the confirmation count.
func (h *subscriptionHandoff) confirm(pid int, started, now time.Time, round xrayapi.RoundStatus) bool {
	if pid <= 0 || started.IsZero() {
		return false
	}
	if h.PID != pid || !h.Started.Equal(started) {
		h.PID = pid
		h.Started = started
		h.LastSequence = 0
		h.Confirmations = 0
	}
	if round.Sequence == 0 || round.Sequence <= h.LastSequence || round.CompletedAt.Before(started) || round.CompletedAt.After(now) {
		return false
	}
	if h.LastSequence != 0 && round.Sequence != h.LastSequence+1 {
		h.Confirmations = 0
	}
	h.LastSequence = round.Sequence
	measured := map[string]bool{}
	alive := map[string]bool{}
	for _, tag := range round.Measured {
		measured[tag] = true
	}
	for _, tag := range round.Alive {
		alive[tag] = true
	}
	success := false
	for _, tag := range h.NewTags {
		if !measured[tag] {
			h.Confirmations = 0
			return false
		}
		if alive[tag] {
			success = true
		}
	}
	if !success {
		h.Confirmations = 0
		return false
	}
	h.Confirmations++
	return h.Confirmations >= 2
}
