package api

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
)

// Compare validated runtime meaning, ignoring only a compiler-selected fallback
// within the same exact pool. Health-driven fallback preference alone must not
// restart Xray or discard its Observatory results.
func equivalentSubscriptionConfig(a, b []byte) bool {
	normalize := func(data []byte) (any, bool) {
		var root map[string]any
		if json.Unmarshal(data, &root) != nil || root == nil {
			return nil, false
		}
		routing, _ := root["routing"].(map[string]any)
		bals, _ := routing["balancers"].([]any)
		for _, value := range bals {
			bal, _ := value.(map[string]any)
			fallback, _ := bal["fallbackTag"].(string)
			selectors, _ := bal["selector"].([]any)
			for _, tag := range selectors {
				if tag == fallback {
					delete(bal, "fallbackTag")
					break
				}
			}
		}
		return root, true
	}
	left, lok := normalize(a)
	right, rok := normalize(b)
	return lok && rok && reflect.DeepEqual(left, right)
}

func subscriptionBaseConfig(data []byte, pending []subscriptionHandoff) ([]byte, error) {
	var err error
	for _, h := range pending {
		// Comparison only: never apply this unconfirmed configuration.
		data, err = finishPreparedHandoff(data, h, []string{h.OriginalFallback})
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

func sameSubscriptionPool(a, b []byte, id string) bool {
	pool := func(data []byte) any {
		c, err := decodeHandoffConfig(data)
		if err != nil {
			return nil
		}
		tags := appliedMonitorPools(data)[id]
		out := map[string]any{}
		for _, tag := range tags {
			for _, node := range c.outbounds {
				if handoffString(node["tag"]) == tag {
					var value any
					if json.Unmarshal(handoffJSON(node), &value) != nil {
						return nil
					}
					out[tag] = value
				}
			}
		}
		return out
	}
	return reflect.DeepEqual(pool(a), pool(b))
}

// Reuse the exact reserve, even when it is temporarily offline. It was
// validated on entry to the transition; a later download must not wait for it
// or append another reserve. All other profiles' reserves survive compilation.
func carrySubscriptionHandoff(previous, next []byte, h subscriptionHandoff) ([]byte, subscriptionHandoff, error) {
	old, err := decodeHandoffConfig(previous)
	if err != nil {
		return nil, h, err
	}
	if !validateHandoffRecord(h, old, appliedMonitorPools(previous)) {
		return nil, h, fmt.Errorf("invalid previous handoff")
	}
	dest, err := decodeHandoffConfig(next)
	if err != nil {
		return nil, h, err
	}
	tags := appliedMonitorPools(next)[h.ProfileID]
	if len(tags) == 0 || dest.observatory == nil {
		return nil, h, fmt.Errorf("profile %s: keep at least one new server while the reserve is pending; edit filters/selection or refresh the source", h.ProfileID)
	}
	for _, o := range dest.outbounds {
		if handoffString(o["tag"]) == h.RetainedTag {
			return nil, h, fmt.Errorf("duplicate retained outbound")
		}
	}
	for _, o := range old.outbounds {
		if handoffString(o["tag"]) == h.RetainedTag {
			dest.outbounds = append(dest.outbounds, o)
			break
		}
	}
	for _, b := range dest.balancers {
		if handoffString(b["tag"]) == "hr_bal_"+h.ProfileID {
			h.OriginalFallback = handoffString(b["fallbackTag"])
			h.OriginalStrategy = append(json.RawMessage(nil), b["strategy"]...)
			b["fallbackTag"] = handoffJSON(h.RetainedTag)
			b["strategy"] = handoffJSON(map[string]string{"type": "leastPing"})
		}
	}
	var subjects []string
	if json.Unmarshal(dest.observatory["subjectSelector"], &subjects) != nil {
		return nil, h, fmt.Errorf("invalid Observatory selectors")
	}
	dest.observatory["subjectSelector"] = handoffJSON(append(subjects, h.RetainedTag))
	if !sameSubscriptionPool(previous, next, h.ProfileID) {
		h.GenerationAt = time.Now().UTC()
	}
	h.NewTags = tags
	data, err := dest.encode()
	return data, h, err
}

func (s *Server) applySubscriptionGeneration(ctx context.Context, result service.CompileResult, staged []profiles.Profile, changes map[string]*refreshedSelection, pending []subscriptionHandoff) (response map[string]any, applyErr error) {
	previous, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return nil, fmt.Errorf("cannot snapshot last-good config: %w", err)
	}
	base, err := subscriptionBaseConfig(previous, pending)
	if err != nil {
		return nil, err
	}
	unchanged := equivalentSubscriptionConfig(base, result.Config)
	transitions := pending
	if !unchanged {
		result.Config, transitions, err = s.stageSubscriptionHandoffs(ctx, previous, result.Config, staged)
		if err != nil {
			return nil, err
		}
		if err = s.supervisor.ValidateCandidate(ctx, result.Config); err != nil {
			return nil, fmt.Errorf("refresh validation failed; previous generation retained: %w", err)
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	wasRunning := s.supervisor.Status().Running
	_, configPath := s.supervisor.Paths()
	undo, err := prepareSubscriptionUndo(s.stateDir, configPath, staged, changes)
	if err != nil {
		return nil, fmt.Errorf("cannot journal subscription update: %w", err)
	}
	defer func() {
		if applyErr != nil {
			if err := s.rollbackSubscriptionUndo(undo, wasRunning); err != nil {
				s.recordEvent("error", "subscriptions", "transaction_recovery_failed", "Subscription recovery incomplete; restart required")
				applyErr = fmt.Errorf("subscription update failed; recovery journal retained: %w", err)
			}
		}
	}()
	if !unchanged {
		if err = saveHandoffRecords(s.stateDir, transitions); err != nil {
			return nil, err
		}
		if wasRunning {
			stopCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
			err = s.supervisor.Stop(stopCtx)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("cannot stop Xray for refresh: %w", err)
			}
		}
		if err = s.supervisor.Prepare(ctx, result.Config); err != nil {
			return nil, err
		}
		s.refreshMu.Lock()
		autoStart := s.refreshOpts.AutoStart
		s.refreshMu.Unlock()
		if wasRunning || (autoStart && !s.operatorStopped) {
			if err = s.supervisor.Start(ctx); err != nil {
				return nil, err
			}
			timer := time.NewTimer(350 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
				if !s.supervisor.Status().Running {
					return nil, fmt.Errorf("replacement Xray exited")
				}
			}
		}
	}
	for _, p := range staged {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if err = s.profileStore.Save(p); err != nil {
			return nil, fmt.Errorf("cannot commit profile %s", p.ID)
		}
		if change := changes[p.ID]; change != nil {
			if err = service.SaveSelection(s.stateDir, change.next); err != nil {
				return nil, fmt.Errorf("cannot commit selection %s", p.ID)
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = undo.commit(s.stateDir, configPath); err != nil {
		return nil, err
	}
	status := "unchanged"
	if !unchanged {
		status = "prepared"
		s.handoffProgress = nil
		s.handoffRetryAt = time.Time{}
		s.syncWatchlist()
	}
	s.recordEvent("info", "subscriptions", "configuration_refreshed", "Subscription update committed: "+status)
	return map[string]any{"status": status, "profiles": result.ProfileCount, "nodes": result.NodeCount, "bytes": len(result.Config), "runtime": s.supervisor.Status()}, nil
}
