package api

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"hydraroute.local/core/internal/health"
	"hydraroute.local/core/internal/xrayapi"
)

type adaptiveSchedule struct {
	mu                              sync.Mutex
	pid                             int
	started                         time.Time
	mode                            string
	owned                           bool
	paused                          bool
	round                           xrayapi.RoundStatus
	roundValid                      bool
	roundObservedAt                 time.Time
	roundUnsupported                bool
	classificationSource            string
	sentinelRefresh                 uint64
	sentinelRefreshDeadline         time.Time
	sentinelRefreshExpected         map[string]bool
	sentinelFull                    time.Time
	supported                       bool
	next                            time.Time
	healthy, total                  int
	known                           int
	observedAt                      time.Time
	modeSince                       time.Time
	leaseUntil                      time.Time
	interval                        time.Duration
	lastObservation                 time.Time
	lastSentinel                    time.Time
	sentinelMeasured, sentinelAlive int
	sentinelCursor                  int
	sentinelTicket                  uint64
	sentinelTags                    []string
	sentinelDeadline                time.Time
	sentinelUnsupported             bool
}

func adaptiveEnabled(cfg health.Settings) bool {
	return cfg.Enabled && cfg.WANEnabled && cfg.AdaptiveEnabled
}

// A stale or missing observation is not a dead node. Reject future timestamps.
func adaptiveCounts(expected map[string]bool, items []xrayapi.OutboundStatus, now time.Time, maxAge time.Duration) (alive, known int) {
	seen := map[string]xrayapi.OutboundStatus{}
	for _, v := range items {
		if !expected[v.Tag] || v.LastTryTime <= 0 {
			continue
		}
		age := now.Sub(time.Unix(v.LastTryTime, 0))
		if age < 0 || age > maxAge {
			continue
		}
		if old, ok := seen[v.Tag]; !ok || v.LastTryTime > old.LastTryTime {
			seen[v.Tag] = v
		}
	}
	for _, v := range seen {
		known++
		if v.Alive {
			alive++
		}
	}
	return
}

func adaptiveMode(previous, wan string, rawOK, initializing, recovering bool, alive, known, total int) string {
	if recovering && rawOK {
		return "recovering"
	}
	if total == 0 {
		return "unknown"
	}
	if previous == "offline" && !rawOK && wan == "degraded" && alive == 0 {
		return "offline"
	}
	if alive > 0 {
		if wan != "healthy" {
			return "direct_limited"
		}
		if known < total || alive*2 < total {
			return "degraded"
		}
		return "normal"
	}
	if known != total {
		if initializing {
			return "starting"
		}
		return "unknown"
	}
	if wan == "degraded" && !rawOK {
		return "offline"
	}
	if wan == "healthy" {
		return "proxies_unavailable"
	}
	if initializing {
		return "starting"
	}
	return "unknown"
}

func adaptiveInterval(cfg health.Settings, mode string) uint32 {
	cfg = cfg.WithAdaptiveDefaults()
	switch mode {
	case "normal":
		return uint32(cfg.NormalSeconds)
	case "degraded", "direct_limited":
		return uint32(cfg.DegradedSeconds)
	case "proxies_unavailable":
		return uint32(cfg.ProxiesSeconds)
	default:
		return uint32(cfg.OfflineSeconds)
	}
}

func (a *adaptiveSchedule) check(cfg health.Settings) health.Check {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := "warning"
	mode := a.mode
	if !adaptiveEnabled(cfg) {
		state = "disabled"
		mode = "disabled"
	} else if !a.owned {
		if mode == "" {
			mode = "starting"
		}
	} else if mode == "normal" {
		state = "healthy"
	} else if mode == "offline" {
		state = "degraded"
	} else if mode == "starting" || mode == "recovering" {
		state = "checking"
	}
	return health.Check{Name: "adaptive_observatory", State: state, Message: fmt.Sprintf("%s; %d/%d fresh alive; schedule managed=%t", mode, a.healthy, a.total, a.owned && adaptiveEnabled(cfg)), ThresholdApplied: true}
}

// Single caller: Health Monitor background loop. No watchdog/restart action.
// Do not renew a lease unless this tick has fresh control API data.
func (s *Server) updateAdaptiveSchedule(ctx context.Context, cfg health.Settings) {
	a := &s.adaptive
	if s.supervisor == nil {
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil || s.healthMonitor.Settings() != cfg {
		return
	}
	runtime := s.supervisor.Status()
	if !runtime.Running || !runtime.Desired {
		a.pid = 0
		a.owned = false
		a.mode = "core_unavailable"
		a.healthy = 0
		a.total = 0
		a.known = 0
		a.observedAt = time.Time{}
		a.leaseUntil = time.Time{}
		a.lastObservation = time.Time{}
		return
	}
	addr := s.observatoryAPIAddress()
	if a.pid != runtime.PID {
		a.pid = runtime.PID
		a.started = time.Now()
		a.mode = "starting"
		a.modeSince = time.Now()
		a.observedAt = time.Time{}
		a.lastObservation = time.Time{}
		a.lastSentinel = time.Time{}
		a.known = 0
		a.healthy = 0
		a.total = 0
		a.leaseUntil = time.Time{}
		a.owned = false
		a.supported = true
		a.next = time.Time{}
		a.sentinelCursor = 0
		a.sentinelTicket = 0
		a.sentinelUnsupported = false
		a.sentinelRefresh = 0
		a.sentinelFull = time.Time{}
		a.roundValid = false
		a.roundUnsupported = false
		a.classificationSource = ""
	}
	if !adaptiveEnabled(cfg) {
		if a.owned {
			_, err := xrayapi.SetProbeSchedule(ctx, addr, 0, false, 0)
			if err != nil {
				return
			}
		}
		a.owned = false
		a.mode = "disabled"
		a.roundValid = false
		a.classificationSource = ""
		a.sentinelRefresh = 0
		a.leaseUntil = time.Time{}
		a.sentinelTicket = 0
		a.next = time.Time{}
		a.supported = true
		return
	}
	if !a.supported {
		return
	}
	setMode := func(mode string) {
		if a.mode != mode {
			s.recordEvent("info", "health", "adaptive_mode", fmt.Sprintf("Observatory mode: %s -> %s", a.mode, mode))
			a.mode = mode
			a.modeSince = time.Now()
		}
	}
	config, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return
	}
	expected, err := expectedObservatoryTags(config)
	if err != nil || len(expected) == 0 {
		return
	}
	items, err := xrayapi.GetOutboundStatus(ctx, addr)
	if err != nil {
		setMode("core_unavailable")
		a.owned = false
		return
	}
	now := time.Now()
	// Longer than the normal interval to tolerate one delayed cycle; no
	// persistent cached status is used. All-dead evidence must be complete.
	maxAge := max(390*time.Second, 2*time.Duration(cfg.WithAdaptiveDefaults().NormalSeconds)*time.Second+observatoryRoundDeadline(len(expected)))
	alive, known := adaptiveCounts(expected, items, now, maxAge)
	readRound := func() {
		a.roundValid = false
		if a.roundUnsupported {
			return
		}
		r, e := xrayapi.GetRoundStatus(ctx, addr)
		if e == nil && validFullRound(r, expected, time.Now()) {
			a.round = r
			a.roundValid = true
			a.roundObservedAt = time.Now()
		} else if status.Code(e) == codes.Unimplemented {
			a.roundUnsupported = true
		}
	}
	readRound()
	classAlive, classKnown, source := classificationCounts(a.round, a.roundValid, a.roundUnsupported, alive, known, time.Now(), maxAge)
	a.classificationSource = source
	a.healthy, a.total = alive, len(expected)
	a.known = known
	a.observedAt = now
	a.lastObservation = time.Time{}
	for _, item := range items {
		ts := time.Unix(item.LastTryTime, 0)
		if expected[item.Tag] && item.LastTryTime > 0 && !ts.After(now) && ts.After(a.lastObservation) {
			a.lastObservation = ts
		}
	}
	s.wanHealth.mu.Lock()
	rawOK := s.wanHealth.rawOK
	progress := s.wanHealth.progress
	progressPID := s.wanHealth.progressPID
	queuedAt := s.wanHealth.fullQueuedAt
	if progress == "queued" && (progressPID != runtime.PID || now.Sub(queuedAt) > observatoryRoundDeadline(len(expected))+5*time.Second) {
		s.wanHealth.progress = "obsolete"
		s.wanHealth.epoch++
		progress = "obsolete"
	}
	s.wanHealth.mu.Unlock()
	wan := s.wanHealth.snapshot(cfg).State
	// Read the independent sentinel ticket before classifying new observations.
	sentinelAlive := false
	if a.sentinelTicket != 0 {
		done, measured, healthy, err := xrayapi.GetSentinelProgress(ctx, addr)
		if err == nil && done >= a.sentinelTicket {
			if done == a.sentinelTicket && validSentinelResult(a.sentinelTags, measured, healthy) {
				sentinelAlive = len(healthy) > 0
				a.lastSentinel = time.Now()
				a.sentinelMeasured, a.sentinelAlive = len(measured), len(healthy)
				s.recordEvent("info", "health", "adaptive_sentinel_completed", fmt.Sprintf("Offline sentinel check: %d/%d reachable", len(healthy), len(measured)))
			} else {
				s.recordEvent("warning", "health", "adaptive_sentinel_incomplete", "Offline sentinel result did not match requested subjects")
			}
			a.sentinelTicket = 0
		} else if !now.Before(a.sentinelDeadline) {
			a.sentinelTicket = 0
			s.recordEvent("warning", "health", "adaptive_sentinel_timeout", "Offline sentinel completion not confirmed")
		}
	}
	mode := adaptiveMode(a.mode, wan, rawOK, now.Sub(a.started) < 30*time.Second, (progress == "queued" && progressPID == runtime.PID) || progress == "pending", classAlive, classKnown, len(expected))
	// A positive proxy sentinel is evidence of a reachable proxy path even
	// if direct controls still fail. Unpause and immediately refresh the pool.
	if a.sentinelTicket != 0 && a.mode == "offline" && !rawOK && wan == "degraded" {
		// A partially measured sentinel batch cannot end the paused state.
		mode = "offline"
	}
	// A sentinel-triggered refresh uses its own ticket, independent of the
	// WAN failure epoch. Keep periodic rounds paused until it is verified.
	if a.sentinelRefresh != 0 {
		done, tags, e := xrayapi.GetProbeProgress(ctx, addr)
		if !now.Before(a.sentinelRefreshDeadline) {
			a.sentinelRefresh = 0
			s.recordEvent("warning", "health", "adaptive_sentinel_refresh_timeout", "Sentinel full refresh not confirmed")
		} else if e == nil && done >= a.sentinelRefresh {
			a.sentinelRefresh = 0
			if completedExpectedTags(a.sentinelRefreshExpected, tags) && completedExpectedTags(expected, tags) {
				a.sentinelFull = time.Now()
				s.recordEvent("info", "health", "adaptive_sentinel_refresh_completed", "Sentinel full refresh confirmed")
			} else {
				s.recordEvent("warning", "health", "adaptive_sentinel_refresh_incomplete", "Sentinel full refresh subject mismatch")
			}
		}
	}
	if sentinelAlive && !rawOK && a.sentinelRefresh == 0 {
		ticket, e := xrayapi.TriggerProbeTracked(ctx, addr)
		if e == nil {
			a.sentinelRefresh = ticket
			a.sentinelRefreshExpected = expected
			a.sentinelRefreshDeadline = now.Add(observatoryRoundDeadline(len(expected)))
			s.recordEvent("info", "health", "adaptive_sentinel_recovery", "Proxy sentinel reachable; full refresh queued")
		} else {
			mode = "direct_limited"
			s.recordEvent("warning", "health", "adaptive_sentinel_refresh_failed", "Sentinel reachable; full refresh request failed, periodic probing resumed")
		}
	}
	if a.sentinelRefresh != 0 {
		mode = "recovering"
	}
	// Explicit tracked requests run even under a paused lease. Do not open a
	// short periodic interval while waiting for completion or it can race the
	// next controller tick and generate an unnecessary second full round.
	paused := mode == "offline" || mode == "recovering"

	// Renew on every valid tick. Lease is bounded by expected tick duration; a stalled controller
	// cannot permanently pause the native Observatory.
	lease := uint32(max(45, 2*cfg.TimeoutSeconds+cfg.WithAdaptiveDefaults().OfflineSeconds+15))
	result, err := xrayapi.SetProbeSchedule(ctx, addr, adaptiveInterval(cfg, mode), paused, lease)
	if err != nil {
		a.owned = false
		if status.Code(err) == codes.Unimplemented || status.Code(err) == codes.FailedPrecondition {
			a.supported = false
			setMode("unsupported")
		} else {
			setMode("core_unavailable")
		}
		return
	}
	if result.Paused != paused || result.LeaseRemaining <= 0 || result.Interval != time.Duration(adaptiveInterval(cfg, mode))*time.Second {
		a.owned = false
		setMode("unknown")
		return
	}
	changed := !a.owned || a.paused != result.Paused || a.interval != result.Interval
	a.owned = true
	a.leaseUntil = time.Now().Add(result.LeaseRemaining)
	a.interval = result.Interval
	a.paused = result.Paused
	if changed {
		readRound()
	}
	if mode == "offline" {
		if a.mode != "offline" || a.next.IsZero() {
			a.next = now.Add(time.Minute)
		}
		if a.sentinelTicket == 0 && !now.Before(a.next) {
			if a.sentinelUnsupported {
				a.next = now.Add(5 * time.Minute)
				if _, err := xrayapi.TriggerProbeTracked(ctx, addr); err == nil {
					s.recordEvent("info", "health", "adaptive_offline_recheck", "Legacy Xray: rare full offline recheck")
				}
			} else {
				tags, next := selectSentinels(expected, a.sentinelCursor)
				a.next = now.Add(time.Minute)
				ticket, err := xrayapi.TriggerSentinels(ctx, addr, tags)
				if err == nil {
					a.sentinelCursor = next
					a.sentinelTicket = ticket
					a.sentinelTags = tags
					a.sentinelDeadline = now.Add(observatoryRoundDeadline(len(expected)))
					s.recordEvent("info", "health", "adaptive_sentinel_queued", fmt.Sprintf("Offline sentinel check queued for %d subjects", len(tags)))
				} else if status.Code(err) == codes.Unimplemented {
					a.sentinelUnsupported = true
					a.next = now.Add(5 * time.Minute)
					s.recordEvent("warning", "health", "adaptive_sentinel_unsupported", "Xray lacks selected probes; rare full checks retained")
				} else {
					s.recordEvent("warning", "health", "adaptive_sentinel_retry", "Offline sentinel request not accepted; retry at next interval")
				}
			}
		}
	} else {
		a.next = time.Time{}
		// An outstanding result from an old outage must not drive a future mode.
		a.sentinelTicket = 0
	}

	setMode(mode)
}

// Deterministic rotation through all selected outbounds, never outside the
// active prepared configuration. A stable order makes coverage auditable.
func selectSentinels(expected map[string]bool, cursor int) ([]string, int) {
	all := make([]string, 0, len(expected))
	for tag := range expected {
		all = append(all, tag)
	}
	sort.Strings(all)
	if len(all) == 0 {
		return nil, 0
	}
	cursor = cursor % len(all)
	tags := make([]string, 0, min(2, len(all)))
	for i := 0; i < min(2, len(all)); i++ {
		tags = append(tags, all[(cursor+i)%len(all)])
	}
	return tags, (cursor + len(tags)) % len(all)
}
func validSentinelResult(want, measured, alive []string) bool {
	if len(want) == 0 || len(want) != len(measured) || len(want) > 2 {
		return false
	}
	expected := map[string]bool{}
	for _, tag := range want {
		expected[tag] = true
	}
	if !completedExpectedTags(expected, measured) {
		return false
	}
	seen := map[string]bool{}
	for _, tag := range alive {
		if !expected[tag] || seen[tag] {
			return false
		}
		seen[tag] = true
	}
	return true
}

// Validate a complete atomic snapshot against the current prepared subjects.
// Running and queued states may be reported before the initial completion.
func validFullRound(r xrayapi.RoundStatus, expected map[string]bool, now time.Time) bool {
	if r.Running && (r.RunningSince.IsZero() || r.RunningSince.After(now)) {
		return false
	}
	if r.Sequence == 0 {
		return r.CompletedAt.IsZero() && len(r.Measured) == 0 && len(r.Alive) == 0
	}
	if r.CompletedAt.IsZero() || r.CompletedAt.After(now) || !completedExpectedTags(expected, r.Measured) {
		return false
	}
	seen := map[string]bool{}
	for _, tag := range r.Alive {
		if !expected[tag] || seen[tag] {
			return false
		}
		seen[tag] = true
	}
	return true
}

// New kernels use a complete round for mode decisions. Mixed partial
// observations remain useful for the live display, but cannot certify a
// pool-wide failure. Only explicit legacy incompatibility permits fallback.
func classificationCounts(r xrayapi.RoundStatus, valid, legacy bool, liveAlive, liveKnown int, now time.Time, maxAge time.Duration) (int, int, string) {
	if legacy {
		return liveAlive, liveKnown, "legacy"
	}
	if valid && r.Sequence > 0 && !r.CompletedAt.After(now) && now.Sub(r.CompletedAt) <= maxAge {
		return len(r.Alive), len(r.Measured), "full_round"
	}
	return 0, 0, "unavailable"
}
