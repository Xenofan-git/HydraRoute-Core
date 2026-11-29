package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"encoding/json"
	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/xrayapi"
)

// All transition writers and readers run under the existing opMu. No separate
// recovery worker, outbound probes, or changes to host network configuration.
func (s *Server) activeHandoffs() ([]subscriptionHandoff, error) {
	if s.stateDir == "" || s.supervisor == nil {
		return nil, nil
	}
	records, err := loadHandoffRecords(s.stateDir)
	if err != nil {
		return nil, err
	}
	data, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return nil, err
	}
	return reconcileHandoffRecords(data, records)
}

func (s *Server) stageSubscriptionHandoffs(ctx context.Context, previous, next []byte, staged []profiles.Profile) ([]byte, []subscriptionHandoff, error) {
	if len(previous) == 0 {
		return next, nil, nil
	}
	pending, err := s.activeHandoffs()
	if err != nil {
		return nil, nil, err
	}
	carried := map[string]bool{}
	disabled := map[string]bool{}
	for _, p := range staged {
		if !p.Enabled {
			disabled[p.ID] = true
		}
	}
	kept := make([]subscriptionHandoff, 0, len(pending))
	for _, h := range pending {
		if disabled[h.ProfileID] && len(appliedMonitorPools(next)[h.ProfileID]) == 0 {
			continue
		}
		var updated subscriptionHandoff
		next, updated, err = carrySubscriptionHandoff(previous, next, h)
		if err != nil {
			return nil, nil, err
		}
		kept = append(kept, updated)
		carried[h.ProfileID] = true
	}
	pending = kept
	if !s.supervisor.Status().Running || len(staged) == 0 {
		return next, pending, nil
	}
	oldPools, newPools := appliedMonitorPools(previous), appliedMonitorPools(next)
	changed := make([]string, 0, len(staged))
	for _, p := range staged {
		if p.Enabled && len(oldPools[p.ID]) > 0 && !carried[p.ID] && !sameSubscriptionPool(previous, next, p.ID) {
			if len(newPools[p.ID]) == 0 {
				return nil, nil, fmt.Errorf("profile %s: replacement pool is empty; previous pool retained", p.ID)
			}
			changed = append(changed, p.ID)
		}
	}
	if len(changed) == 0 {
		return next, pending, nil
	}
	observations, err := xrayapi.GetOutboundStatus(ctx, s.observatoryAPIAddress())
	if err != nil {
		return nil, nil, fmt.Errorf("cannot confirm previous pool health; retry subscription update later")
	}
	now := time.Now()
	maxAge := max(390*time.Second, 2*time.Duration(s.observatoryInterval)*time.Second+observatoryRoundDeadline(len(observations)))
	// pending already contains the reserves carried from previous generations.
	for _, id := range changed {
		candidateCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		candidate, _ := xrayapi.GetBalancerPrincipleTargetTag(candidateCtx, s.observatoryAPIAddress(), "hr_bal_"+id)
		cancel()
		// If all old members have been freshly measured and none are alive,
		// there is no known-good member to retain. Accept a new usable pool.
		expected := map[string]bool{}
		for _, tag := range oldPools[id] {
			expected[tag] = true
		}
		alive, known := adaptiveCounts(expected, observations, now, maxAge)
		if alive == 0 && known == len(expected) {
			round, e := xrayapi.GetRoundStatus(ctx, s.observatoryAPIAddress())
			allExpected, configErr := expectedObservatoryTags(previous)
			if e != nil || configErr != nil || !validFullRound(round, allExpected, now) || round.CompletedAt.IsZero() || now.Sub(round.CompletedAt) > maxAge {
				return nil, nil, fmt.Errorf("profile %s: previous pool failure is not confirmed", id)
			}
			oldAlive := false
			for _, tag := range round.Alive {
				if expected[tag] {
					oldAlive = true
				}
			}
			if !oldAlive {
				continue
			}
		}
		replacement, h, err := prepareSubscriptionHandoff(previous, next, id, candidate, observations, now, maxAge)
		if err != nil {
			return nil, nil, fmt.Errorf("profile %s: no confirmed working reserve; update deferred", id)
		}
		next = replacement
		h.RetainedName = s.resolveRetainedName(ctx, id, h.OriginalTag)
		pending = append(pending, *h)
	}
	return next, pending, nil
}

func (s *Server) resolveRetainedName(ctx context.Context, id, tag string) string {
	match := func(key parser.ServerKey) bool {
		raw, _ := json.Marshal(key)
		return compiler.OutboundTag(id, string(raw)) == tag
	}
	if s.profileStore != nil {
		if p, err := s.profileStore.Get(id); err == nil {
			if preview, err := service.PreviewProfileCached(ctx, p, s.stateDir); err == nil {
				for _, n := range preview.Nodes {
					if match(n.Key) {
						return n.Name
					}
				}
			}
			if sel, err := service.LoadSelection(s.stateDir, id); err == nil && sel.SourceID == p.SourceID {
				for _, key := range sel.Picked {
					if match(key) {
						return key.Name
					}
				}
			}
		}
	}
	return ""
}

func (s *Server) pollSubscriptionHandoffs(ctx context.Context) {
	if s.stateDir == "" || s.supervisor == nil || ctx.Err() != nil {
		return
	}
	// No work or extra Xray RPC on the normal non-transition path.
	if _, err := os.Lstat(filepath.Join(s.stateDir, "subscription-handoff.json")); os.IsNotExist(err) {
		return
	}
	if !s.opMu.TryLock() {
		return
	}
	defer s.opMu.Unlock()
	ctx, cancelPoll := context.WithTimeout(ctx, 40*time.Second)
	defer cancelPoll()
	if _, err := os.Lstat(filepath.Join(s.stateDir, subscriptionTxnName)); !os.IsNotExist(err) {
		return
	}
	if time.Now().Before(s.handoffRetryAt) {
		return
	}
	pending, err := s.activeHandoffs()
	if err != nil {
		// Retain the running configuration on inconsistent metadata. Avoid
		// repeated restarts or attempts to guess which reserve to remove.
		return
	}
	if len(pending) == 0 {
		s.handoffProgress = nil
		return
	}
	runtime := s.supervisor.Status()
	if !runtime.Running || !runtime.Desired {
		return
	}
	previous, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return
	}
	expected, err := expectedObservatoryTags(previous)
	if err != nil {
		return
	}
	round, err := xrayapi.GetRoundStatus(ctx, s.observatoryAPIAddress())
	if err != nil || !validFullRound(round, expected, time.Now()) || round.CompletedAt.IsZero() || time.Since(round.CompletedAt) > max(390*time.Second, 2*time.Duration(s.observatoryInterval)*time.Second+observatoryRoundDeadline(len(expected))) {
		return
	}
	now := time.Now()
	if s.handoffProgress == nil {
		s.handoffProgress = map[string]*subscriptionHandoff{}
	}
	ready := make([]subscriptionHandoff, 0, len(pending))
	remaining := make([]subscriptionHandoff, 0, len(pending))
	for _, record := range pending {
		if now.Before(record.RetryAfter) {
			remaining = append(remaining, record)
			continue
		}
		progress := s.handoffProgress[record.RetainedTag]
		if progress == nil || progress.PID != runtime.PID || !progress.GenerationAt.Equal(record.GenerationAt) {
			copy := record
			copy.PID = runtime.PID
			// Wait for new rounds after this runtime was observed; do not rely
			// on timestamps or observations persisted by an older process.
			copy.Started = now
			progress = &copy
			s.handoffProgress[record.RetainedTag] = progress
		}
		if progress.confirm(runtime.PID, progress.Started, now, round) {
			ready = append(ready, record)
		} else {
			remaining = append(remaining, record)
		}
	}
	if len(ready) == 0 {
		return
	}
	next := previous
	for _, record := range ready {
		next, err = finishPreparedHandoff(next, record, round.Alive)
		if err != nil {
			return
		}
	}
	// A controlled restart is necessary with the existing supervisor.
	// Validate first; retain the current config if validation fails.
	applyCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	fail := func(message string) {
		s.handoffRetryAt = time.Now().Add(time.Minute)
		s.handoffProgress = nil
		for i := range pending {
			pending[i].RetryAfter = s.handoffRetryAt
		}
		if err := saveHandoffRecords(s.stateDir, pending); err != nil {
			s.recordEvent("error", "subscriptions", "handoff_retry_persist_failed", "Cannot persist cleanup retry deadline")
		}
		s.recordEvent("error", "subscriptions", "handoff_cleanup_failed", message)
	}
	if err = s.supervisor.ValidateCandidate(applyCtx, next); err != nil {
		fail("Reserve cleanup candidate rejected; reserve retained")
		return
	}
	_, configPath := s.supervisor.Paths()
	undo, err := prepareSubscriptionUndo(s.stateDir, configPath, nil, nil)
	if err != nil {
		fail("Cannot journal reserve cleanup; reserve retained")
		return
	}
	applied := false
	defer func() {
		if !applied {
			if err := s.rollbackSubscriptionUndo(undo, true); err != nil {
				s.recordEvent("error", "subscriptions", "transaction_recovery_failed", "Reserve cleanup recovery incomplete; restart required")
			} else {
				for i := range pending {
					pending[i].RetryAfter = s.handoffRetryAt
				}
				if err := saveHandoffRecords(s.stateDir, pending); err != nil {
					s.recordEvent("error", "subscriptions", "handoff_retry_persist_failed", "Cannot persist reserve cleanup retry deadline")
				}
			}
		}
	}()
	if err = s.supervisor.Stop(applyCtx); err != nil {
		fail("Cannot stop runtime for reserve cleanup")
		return
	}
	err = s.supervisor.Prepare(applyCtx, next)
	if err == nil {
		err = s.supervisor.Start(applyCtx)
	}
	if err == nil {
		timer := time.NewTimer(350 * time.Millisecond)
		select {
		case <-applyCtx.Done():
			timer.Stop()
			err = applyCtx.Err()
		case <-timer.C:
			if !s.supervisor.Status().Running {
				err = fmt.Errorf("replacement runtime exited")
			}
		}
	}
	if err != nil {
		fail("Reserve cleanup failed; restoring previous generation")
		return
	}
	if err = saveHandoffRecords(s.stateDir, remaining); err != nil {
		fail("Cannot persist completed reserve transition")
		return
	}
	if err = undo.commit(s.stateDir, configPath); err != nil {
		fail("Cannot commit reserve cleanup")
		return
	}
	applied = true
	s.handoffRetryAt = time.Time{}
	for _, record := range ready {
		delete(s.handoffProgress, record.RetainedTag)
		s.recordEvent("info", "subscriptions", "handoff_completed", "Profile "+record.ProfileID+": confirmed new pool; temporary reserve removed")
	}
}
