package api

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"hydraroute.local/core/internal/diagnostic"
	"hydraroute.local/core/internal/health"
)

type diagnosticCPU struct {
	mu          sync.Mutex
	total, idle uint64
}

func (c *diagnosticCPU) sample() *float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil
	}
	first, _, _ := strings.Cut(string(b), "\n")
	fields := strings.Fields(first)
	if len(fields) < 9 || fields[0] != "cpu" {
		return nil
	}
	var total, idle uint64
	for i := 1; i <= 8; i++ {
		n, e := strconv.ParseUint(fields[i], 10, 64)
		if e != nil {
			return nil
		}
		total += n
		if i == 4 || i == 5 {
			idle += n
		}
	}
	oldTotal, oldIdle := c.total, c.idle
	c.total, c.idle = total, idle
	if oldTotal == 0 || total <= oldTotal || idle < oldIdle || idle-oldIdle > total-oldTotal {
		return nil
	}
	value := 100 * float64((total-oldTotal)-(idle-oldIdle)) / float64(total-oldTotal)
	return &value
}

type diagnosticHealthSample struct {
	Status               string            `json:"status"`
	Checks               map[string]string `json:"checks"`
	Metrics              health.Metrics    `json:"metrics"`
	CPUPercent           *float64          `json:"cpu_percent,omitempty"`
	DurationMS           int64             `json:"duration_ms"`
	AdaptiveMode         string            `json:"adaptive_mode"`
	ScheduleManaged      bool              `json:"schedule_managed"`
	Healthy              int               `json:"healthy"`
	Total                int               `json:"total"`
	ClassificationSource string            `json:"classification_source,omitempty"`
	RoundSequence        uint64            `json:"round_sequence,omitempty"`
	RoundDurationMS      int64             `json:"round_duration_ms,omitempty"`
	RoundMeasured        int               `json:"round_measured,omitempty"`
	RoundAlive           int               `json:"round_alive,omitempty"`
	SentinelPending      bool              `json:"sentinel_pending"`
	WANProgress          string            `json:"wan_progress"`
	XrayPID              int               `json:"xray_pid,omitempty"`
	XrayRSSBytes         uint64            `json:"xray_rss_bytes,omitempty"`
}

func processRSS(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == "VmRSS:" && f[2] == "kB" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n * 1024
		}
	}
	return 0
}
func (s *Server) diagnosticSample(result health.Snapshot, started time.Time) {
	if s.diagnostics == nil || !s.diagnostics.SampleDue(time.Now()) {
		return
	}
	sample := diagnosticHealthSample{Status: result.Status, Checks: map[string]string{}, Metrics: result.Metrics, CPUPercent: s.diagnosticCPU.sample(), DurationMS: time.Since(started).Milliseconds()}
	for _, c := range result.Checks {
		sample.Checks[c.Name] = c.State
	}
	s.adaptive.mu.Lock()
	sample.AdaptiveMode = s.adaptive.mode
	sample.ClassificationSource = s.adaptive.classificationSource
	sample.ScheduleManaged = s.adaptive.owned && time.Now().Before(s.adaptive.leaseUntil)
	if sample.ScheduleManaged && s.adaptive.roundValid {
		r := s.adaptive.round
		sample.RoundSequence = r.Sequence
		sample.RoundDurationMS = r.Duration.Milliseconds()
		sample.RoundMeasured = len(r.Measured)
		sample.RoundAlive = len(r.Alive)
	}
	sample.Healthy = s.adaptive.healthy
	sample.Total = s.adaptive.total
	sample.SentinelPending = s.adaptive.sentinelTicket != 0
	s.adaptive.mu.Unlock()
	s.wanHealth.mu.Lock()
	sample.WANProgress = s.wanHealth.progress
	s.wanHealth.mu.Unlock()
	if s.supervisor != nil {
		status := s.supervisor.Status()
		if status.Running {
			sample.XrayPID = status.PID
			sample.XrayRSSBytes = processRSS(status.PID)
		}
	}
	s.diagnostics.Append("health_sample", sample)
}
func (s *Server) diagnosticEndpoint(w http.ResponseWriter, r *http.Request) {
	if s.diagnostics == nil || !s.diagnostics.Status().Available {
		writeError(w, http.StatusServiceUnavailable, "diagnostics unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !validLocalReadRequest(r) {
			writeError(w, http.StatusForbidden, "local request required")
			return
		}
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v < 1 || v > 200 {
				writeError(w, http.StatusBadRequest, "limit must be 1–200")
				return
			}
			limit = v
		}
		records, err := s.diagnostics.Recent(limit)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "diagnostic records unavailable")
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Status  diagnostic.Status   `json:"status"`
			Records []diagnostic.Record `json:"records"`
		}{s.diagnostics.Status(), records})
	case http.MethodPost:
		if !validLocalJSONRequest(r) {
			writeError(w, http.StatusForbidden, "local same-origin JSON request required")
			return
		}
		var req struct {
			Extended *bool `json:"extended"`
		}
		if err := decodeStrictJSON(w, r, &req, 1024); err != nil || req.Extended == nil {
			writeError(w, http.StatusBadRequest, "extended boolean required")
			return
		}
		if err := s.diagnostics.SetExtended(*req.Extended); err != nil {
			writeError(w, http.StatusServiceUnavailable, "cannot save diagnostic mode")
			return
		}
		s.diagnostics.Append("diagnostic_mode", map[string]bool{"extended": *req.Extended})
		writeJSON(w, http.StatusOK, s.diagnostics.Status())
	default:
		methodNotAllowed(w)
	}
}
