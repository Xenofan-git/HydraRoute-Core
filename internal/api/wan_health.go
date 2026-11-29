package api

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"hydraroute.local/core/internal/health"
	"hydraroute.local/core/internal/xrayapi"
)

type wanRecovery struct {
	mu                 sync.Mutex
	monitor            *health.Monitor
	pending            bool
	attempts           int
	epoch              uint64
	rawOK              bool
	early              bool
	progress           string
	progressPID        int
	lastChecked        time.Time
	lastLost           time.Time
	lastRecovered      time.Time
	lastFull           time.Time
	fullQueuedAt       time.Time
	selected, positive int
}

func (w *wanRecovery) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.epoch++
	w.monitor = nil
	w.lastChecked = time.Time{}
	w.selected, w.positive = 0, 0
	w.rawOK = false
	w.early = false
	w.progress = ""
	w.pending = false
	w.attempts = 0
}

func (w *wanRecovery) snapshot(settings health.Settings) health.Check {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !settings.Enabled || !settings.WANEnabled {
		return health.Check{Name: "wan", State: "disabled", Message: "Direct WAN monitoring is disabled"}
	}
	if w.monitor != nil {
		s := w.monitor.Snapshot()
		if len(s.Checks) == 1 {
			check := s.Checks[0]
			check.ThresholdApplied = true
			return check
		}
	}
	return health.Check{Name: "wan", State: "checking", Message: "Waiting for the first direct WAN probe"}
}

// observe latches confirmed failures and queues one recovery notification only
// after the configured number of consecutive successes. A second outage
// invalidates a pending trigger from the first one.
func (w *wanRecovery) observe(settings health.Settings, successes, total int) (lost, recovered bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.monitor != nil && (w.monitor.Settings().ControlIDs != settings.ControlIDs || w.monitor.Settings().ControlCatalog != settings.ControlCatalog) {
		w.epoch++
		w.monitor = nil
		w.pending = false
		w.early = false
		w.progress = ""
		w.attempts = 0
	}
	if w.monitor == nil {
		w.monitor = health.New(settings)
	} else {
		_ = w.monitor.Configure(settings)
	}
	old := w.monitor.Snapshot()
	w.rawOK = successes > 0
	w.lastChecked = time.Now()
	w.selected, w.positive = total, successes
	state := "failed"
	if successes > 0 {
		state = "healthy"
	}
	if state == "failed" {
		w.epoch++
		w.early = false
		w.progress = ""
		w.pending = false
		w.attempts = 0
	}
	check := health.Check{Name: "wan", State: state, Message: fmt.Sprintf("Direct controls: %d positive of %d selected; remaining checks may be cancelled", successes, total)}
	now := w.monitor.Apply([]health.Check{check}, health.Metrics{}, time.Now())
	prior := ""
	if len(old.Checks) == 1 {
		prior = old.Checks[0].State
	}
	current := now.Checks[0].State
	lost = prior != "degraded" && current == "degraded"
	recovered = prior == "degraded" && current == "healthy"
	if lost {
		w.lastLost = time.Now()
	}
	if recovered {
		w.lastRecovered = time.Now()
	}
	if settings.AdaptiveEnabled && successes > 0 && prior == "degraded" && !w.early {
		w.early = true
		w.pending = true
		w.progress = "pending"
		w.attempts = 0
	}
	if recovered && !w.early {
		w.pending = true
		w.progress = "pending"
		w.attempts = 0
	}
	return
}

func (w *wanRecovery) wantsTrigger() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pending
}

func (w *wanRecovery) finishTrigger(err error) (exhausted bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil || status.Code(err) == codes.Unimplemented {
		w.pending = false
		if err != nil {
			w.progress = "unsupported"
		}
		return false
	}
	w.attempts++
	if w.attempts >= 3 {
		w.pending = false
		w.progress = "failed"
		return true
	}
	return false
}

func probeWAN(ctx context.Context, client *http.Client, targets []string) int {
	results := make(chan bool, len(targets))
	for _, target := range targets {
		go func(target string) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
			if err != nil {
				results <- false
				return
			}
			res, err := client.Do(req)
			if err != nil {
				results <- false
				return
			}
			res.Body.Close()
			results <- res.StatusCode >= 200 && res.StatusCode < 300
		}(target)
	}
	successes := 0
	for range targets {
		if <-results {
			successes++
		}
	}
	return successes
}

func (s *Server) runWANCheck(ctx context.Context, settings health.Settings) {
	if !settings.WANEnabled || !settings.Enabled {
		s.wanHealth.reset()
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, time.Duration(settings.TimeoutSeconds)*time.Second)
	controls, err := settings.SelectedControls()
	if err != nil {
		cancel()
		return
	}
	probe := health.ProbeControl
	if s.wanControlProbe != nil {
		probe = s.wanControlProbe
	}
	result := health.CheckControls(probeCtx, controls, probe)
	cancel()
	if ctx.Err() != nil || s.healthMonitor.Settings() != settings {
		return
	}
	s.applyWANResult(ctx, settings, result.Successful, result.Selected)
}

func (s *Server) applyWANResult(ctx context.Context, settings health.Settings, successes, total int) {
	lost, recovered := s.wanHealth.observe(settings, successes, total)
	if lost {
		s.recordEvent("warning", "health", "wan_unreachable", "No positive direct control response before timeout; physical LTE failure is not established")
	}
	if recovered {
		s.recordEvent("info", "health", "wan_recovered", "Direct control reachability restored; Observatory refresh queued")
	}
	if !s.wanHealth.wantsTrigger() || s.supervisor == nil {
		return
	}
	// Serialize with lifecycle operations. No restart or config changes.
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if ctx.Err() != nil || s.healthMonitor.Settings() != settings {
		return
	}
	runtime := s.supervisor.Status()
	if !runtime.Configured || !runtime.Desired {
		s.wanHealth.finishTrigger(nil)
		s.wanHealth.mu.Lock()
		s.wanHealth.progress = ""
		s.wanHealth.mu.Unlock()
		return
	}
	if !runtime.Running {
		return
	}
	address := s.observatoryAPIAddress()
	config, configErr := s.supervisor.SnapshotConfig()
	expected, expectedErr := expectedObservatoryTags(config)
	if configErr != nil || expectedErr != nil || len(expected) == 0 {
		s.wanHealth.finishTrigger(nil)
		s.wanHealth.mu.Lock()
		s.wanHealth.progress = "unsupported"
		s.wanHealth.mu.Unlock()
		s.recordEvent("warning", "health", "observatory_probe_unverifiable", "No verifiable Observatory subjects in active configuration")
		return
	}
	ticket, err := xrayapi.TriggerProbeTracked(ctx, address)
	// Old experimental Xray can still accept the legacy trigger, but cannot
	// certify a completed round. Stock Xray returns Unimplemented to both.
	if status.Code(err) == codes.Unimplemented {
		err = xrayapi.TriggerProbe(ctx, address)
	}

	exhausted := s.wanHealth.finishTrigger(err)
	switch {
	case err == nil:
		s.recordEvent("info", "health", "observatory_probe_queued", "Xray accepted the Observatory trigger; completion is not yet verified")
		if ticket != 0 {
			s.wanHealth.mu.Lock()
			epoch := s.wanHealth.epoch
			s.wanHealth.progress = "queued"
			s.wanHealth.fullQueuedAt = time.Now()
			s.wanHealth.progressPID = runtime.PID
			s.wanHealth.mu.Unlock()
			go s.verifyObservatoryRound(ctx, settings, runtime.PID, epoch, address, ticket, expected)
		} else {
			s.wanHealth.mu.Lock()
			s.wanHealth.progress = "unsupported"
			s.wanHealth.mu.Unlock()
			s.recordEvent("warning", "health", "observatory_probe_unverifiable", "Legacy trigger accepted; tracked completion is unsupported")
		}
	case status.Code(err) == codes.Unimplemented:
		s.recordEvent("warning", "health", "observatory_trigger_unsupported", "Xray does not support TriggerProbe; normal scheduled probing continues")
	case exhausted:
		s.recordEvent("warning", "health", "observatory_trigger_exhausted", "Observatory trigger failed three times; normal scheduled probing continues")
	default:
		s.recordEvent("warning", "health", "observatory_trigger_retry", "Observatory trigger failed; retry at next healthy WAN check")
	}
}
