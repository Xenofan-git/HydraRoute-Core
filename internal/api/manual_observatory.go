package api

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"hydraroute.local/core/internal/xrayapi"
)

type manualRound struct {
	mu                         sync.Mutex
	ticket                     uint64
	pid                        int
	expected                   map[string]bool
	status                     string
	queued, finished, deadline time.Time
}

func (s *Server) requestManualRound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, http.StatusForbidden, "local same-origin JSON request required")
		return
	}
	var body struct{}
	if decodeStrictJSON(w, r, &body, 1024) != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	_, code, err := s.queueManualObservatoryRound(r.Context(), false)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued"})
}

type manualRoundRequest struct {
	ticket   uint64
	pid      int
	expected map[string]bool
	deadline time.Time
}

// Both user interfaces share a single tracked manual operation. A second
// server-list viewer can join it instead of starting a competing cycle.
func (s *Server) queueManualObservatoryRound(ctx context.Context, join bool) (manualRoundRequest, int, error) {
	var empty manualRoundRequest
	if !s.opMu.TryLock() {
		return empty, http.StatusConflict, fmt.Errorf("Другая операция уже выполняется")
	}
	defer s.opMu.Unlock()
	if s.supervisor == nil {
		return empty, http.StatusServiceUnavailable, fmt.Errorf("Xray unavailable")
	}
	rt := s.supervisor.Status()
	if !rt.Running || !rt.Desired {
		return empty, http.StatusConflict, fmt.Errorf("Xray not running")
	}
	m := &s.manualProbe
	m.mu.Lock()
	defer m.mu.Unlock()
	snapshot := func() manualRoundRequest {
		return manualRoundRequest{ticket: m.ticket, pid: m.pid, expected: m.expected, deadline: m.deadline}
	}
	if m.status == "queued" && m.pid == rt.PID && time.Now().Before(m.deadline) {
		completed, measured, err := xrayapi.GetProbeProgress(ctx, s.observatoryAPIAddress())
		if err != nil || completed < m.ticket {
			if join {
				return snapshot(), http.StatusAccepted, nil
			}
			return empty, http.StatusConflict, fmt.Errorf("full probe already pending")
		}
		// A previous round can finish between Health Monitor ticks. Do not
		// mistake its completed ticket for a still-running manual request.
		m.status = "incomplete"
		level := "warning"
		if completedExpectedTags(m.expected, measured) {
			m.status = "completed"
			level = "info"
		}
		m.finished = time.Now()
		s.recordEvent(level, "health", "manual_probe_"+m.status, "Manual Observatory round: "+m.status)
	}
	data, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return empty, http.StatusServiceUnavailable, fmt.Errorf("active configuration unavailable")
	}
	expected, err := expectedObservatoryTags(data)
	if err != nil || len(expected) == 0 {
		return empty, http.StatusConflict, fmt.Errorf("no selected Observatory subjects")
	}
	ticket, err := xrayapi.TriggerProbeTracked(ctx, s.observatoryAPIAddress())
	if err != nil {
		return empty, http.StatusServiceUnavailable, fmt.Errorf("tracked probe unavailable")
	}
	m.ticket, m.pid, m.expected, m.status = ticket, rt.PID, expected, "queued"
	m.queued = time.Now()
	m.finished = time.Time{}
	m.deadline = m.queued.Add(observatoryRoundDeadline(len(expected)))
	select {
	case s.healthWake <- struct{}{}:
	default:
	}
	s.recordEvent("info", "health", "manual_probe_queued", "Manual full Observatory round queued")
	return snapshot(), http.StatusAccepted, nil
}

func (s *Server) pollManualRound(ctx context.Context) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	m := &s.manualProbe
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status != "queued" {
		return
	}
	finish := func(state string) {
		m.status = state
		m.finished = time.Now()
		level := "warning"
		if state == "completed" {
			level = "info"
		}
		s.recordEvent(level, "health", "manual_probe_"+state, "Manual Observatory round: "+state)
	}
	if s.supervisor == nil {
		finish("obsolete")
		return
	}
	rt := s.supervisor.Status()
	if !rt.Running || !rt.Desired || rt.PID != m.pid {
		finish("obsolete")
		return
	}
	if !time.Now().Before(m.deadline) {
		finish("timeout")
		return
	}
	data, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return
	}
	tags, err := expectedObservatoryTags(data)
	if err != nil || len(tags) != len(m.expected) {
		finish("obsolete")
		return
	}
	for tag := range m.expected {
		if !tags[tag] {
			finish("obsolete")
			return
		}
	}
	done, measured, err := xrayapi.GetProbeProgress(ctx, s.observatoryAPIAddress())
	if err != nil || done < m.ticket {
		return
	}
	if completedExpectedTags(m.expected, measured) {
		finish("completed")
	} else {
		finish("incomplete")
	}
}
