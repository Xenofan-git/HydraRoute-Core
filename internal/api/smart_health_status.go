package api

import (
	"net/http"
	"time"
)

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Snapshot only: no network calls or extra Observatory probes on UI polling.
func (s *Server) smartHealthEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if !validLocalReadRequest(r) {
		writeError(w, http.StatusForbidden, "local request required")
		return
	}
	cfg := s.healthMonitor.Settings()
	now := time.Now()
	runtimePID := 0
	if s.supervisor != nil {
		rt := s.supervisor.Status()
		if rt.Running && rt.Desired {
			runtimePID = rt.PID
		}
	}
	a := &s.adaptive
	a.mu.Lock()
	mode := a.mode
	valid := runtimePID != 0 && runtimePID == a.pid
	managed := adaptiveEnabled(cfg) && valid && a.owned && now.Before(a.leaseUntil)
	if !adaptiveEnabled(cfg) {
		mode = "disabled"
	} else if !valid {
		mode = "core_unavailable"
	} else if mode == "" {
		mode = "starting"
	} else if a.owned && !managed {
		mode = "unknown"
	}
	countsValid := valid && !a.observedAt.IsZero() && managed
	healthy, known, total := 0, 0, 0
	if countsValid {
		healthy, known, total = a.healthy, a.known, a.total
	}
	interval := int64(0)
	if managed {
		interval = int64(a.interval.Seconds())
	}
	var next *time.Time
	if managed && mode == "offline" && a.sentinelTicket == 0 {
		next = optionalTime(a.next)
	}
	data := map[string]any{
		"enabled": adaptiveEnabled(cfg), "mode": mode, "managed": managed, "paused": managed && a.paused,
		"counts_valid": countsValid, "healthy": healthy, "known": known, "total": total,
		"interval_seconds": interval, "observed_at": optionalTime(a.observedAt), "mode_since": optionalTime(a.modeSince),
		"lease_until": optionalTime(a.leaseUntil), "last_observation": optionalTime(a.lastObservation),
		"next_sentinel": next, "sentinel_pending": managed && a.sentinelTicket != 0,
		"last_sentinel": optionalTime(a.lastSentinel), "sentinel_measured": a.sentinelMeasured, "sentinel_alive": a.sentinelAlive,
	}
	if managed && a.roundValid && now.Sub(a.roundObservedAt) < time.Duration(2*cfg.WithAdaptiveDefaults().OfflineSeconds+15)*time.Second {
		r := a.round
		data["round"] = map[string]any{
			"sequence": r.Sequence, "running": r.Running, "queued": r.Queued, "paused": r.Paused,
			"running_since": optionalTime(r.RunningSince), "completed_at": optionalTime(r.CompletedAt),
			"duration_ms": r.Duration.Milliseconds(), "measured": len(r.Measured), "alive": len(r.Alive),
			"next_at": optionalTime(r.NextAt), "observed_at": optionalTime(a.roundObservedAt),
		}
	}
	sentinelFull := a.sentinelFull
	data["sentinel_refresh_pending"] = managed && a.sentinelRefresh != 0
	if managed {
		data["classification_source"] = a.classificationSource
	}
	a.mu.Unlock()
	if !countsValid {
		data["observed_at"] = nil
		data["last_observation"] = nil
		data["next_sentinel"] = nil
	}
	if !managed {
		data["lease_until"] = nil
	}
	if !valid {
		data["mode_since"] = nil
		data["last_sentinel"] = nil
	}
	wan := s.wanHealth.snapshot(cfg)
	s.wanHealth.mu.Lock()
	data["wan_state"] = wan.State
	data["wan_checked_at"] = optionalTime(s.wanHealth.lastChecked)
	data["wan_selected"] = s.wanHealth.selected
	data["wan_positive"] = s.wanHealth.positive
	data["wan_lost_at"] = optionalTime(s.wanHealth.lastLost)
	data["wan_recovered_at"] = optionalTime(s.wanHealth.lastRecovered)
	data["recovery_progress"] = s.wanHealth.progress
	lastFull := s.wanHealth.lastFull
	if sentinelFull.After(lastFull) {
		lastFull = sentinelFull
	}
	data["last_tracked_full"] = optionalTime(lastFull)
	if s.wanHealth.progressPID != runtimePID && s.wanHealth.progress == "queued" {
		data["recovery_progress"] = "obsolete"
	}
	s.wanHealth.mu.Unlock()
	data["runtime_available"] = runtimePID != 0
	s.manualProbe.mu.Lock()
	m := &s.manualProbe
	manualStatus := m.status
	if manualStatus == "queued" && m.pid != runtimePID {
		manualStatus = "obsolete"
	}
	data["manual_status"] = manualStatus
	data["manual_queued_at"] = optionalTime(m.queued)
	data["manual_finished_at"] = optionalTime(m.finished)
	if manualStatus == "completed" && m.finished.After(lastFull) {
		data["last_tracked_full"] = optionalTime(m.finished)
	}
	s.manualProbe.mu.Unlock()
	data["local"] = s.healthMonitor.Snapshot()
	writeJSON(w, http.StatusOK, data)
}
