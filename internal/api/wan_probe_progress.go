package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"hydraroute.local/core/internal/health"
	"hydraroute.local/core/internal/xrayapi"
)

// Derive expectations from the actual prepared runtime configuration, not
// cached observations or mutable UI profile lists. Xray selects by prefix.
func expectedObservatoryTags(data []byte) (map[string]bool, error) {
	var config struct {
		Observatory *struct {
			SubjectSelector []string `json:"subjectSelector"`
		} `json:"observatory"`
		Outbounds []struct {
			Tag string `json:"tag"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	tags := map[string]bool{}
	if config.Observatory == nil {
		return tags, nil
	}
	for _, o := range config.Outbounds {
		if o.Tag == "" {
			continue
		}
		for _, prefix := range config.Observatory.SubjectSelector {
			if strings.HasPrefix(o.Tag, prefix) {
				tags[o.Tag] = true
				break
			}
		}
	}
	return tags, nil
}

func completedExpectedTags(expected map[string]bool, tags []string) bool {
	if len(expected) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, tag := range tags {
		if !expected[tag] || seen[tag] {
			return false
		}
		seen[tag] = true
	}
	return len(seen) == len(expected)
}

// The patched Xray uses 16 workers, 5s HTTP timeout per probe. A
// request can arrive during an existing round; allow two full rounds and
// margin for scheduling and RPC overhead. This is an estimate, not an SLA.
func observatoryRoundDeadline(nodes int) time.Duration {
	batches := (max(1, nodes) + 15) / 16
	return max(25*time.Second, time.Duration(2*batches*5+15)*time.Second)
}

// Check the exact tracked round (or a newer coalesced round). Successful
// completion means all subjects were measured, not that all are alive.
// Do not hold the lifecycle lock during polling.
func (s *Server) verifyObservatoryRound(parent context.Context, settings health.Settings, pid int, epoch uint64, address string, ticket uint64, expected map[string]bool) {
	s.verifyObservatoryRoundWithin(parent, settings, pid, epoch, address, ticket, expected, observatoryRoundDeadline(len(expected)))
}
func (s *Server) verifyObservatoryRoundWithin(parent context.Context, settings health.Settings, pid int, epoch uint64, address string, ticket uint64, expected map[string]bool, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	finish := func(kind, message string) bool {
		s.opMu.Lock()
		defer s.opMu.Unlock()
		s.wanHealth.mu.Lock()
		defer s.wanHealth.mu.Unlock()
		runtime := s.supervisor.Status()
		if parent.Err() != nil || s.wanHealth.epoch != epoch || s.healthMonitor.Settings() != settings || !runtime.Running || !runtime.Desired || runtime.PID != pid {
			return false
		}
		level := "warning"
		if kind == "observatory_probe_completed" {
			level = "info"
		}
		s.wanHealth.progress = kind
		if kind == "observatory_probe_completed" {
			s.wanHealth.lastFull = time.Now()
		}
		s.recordEvent(level, "health", kind, message)
		return true
	}
	for {
		s.wanHealth.mu.Lock()
		valid := s.wanHealth.epoch == epoch
		s.wanHealth.mu.Unlock()
		runtime := s.supervisor.Status()
		if !valid || !runtime.Running || !runtime.Desired || runtime.PID != pid || s.healthMonitor.Settings() != settings {
			return
		}
		if ctx.Err() != nil {
			break
		}
		done, tags, err := xrayapi.GetProbeProgress(ctx, address)
		if err == nil && done >= ticket {
			if completedExpectedTags(expected, tags) {
				finish("observatory_probe_completed", fmt.Sprintf("Tracked Observatory round completed: %d of %d expected subjects measured", len(expected), len(expected)))
			} else {
				finish("observatory_probe_incomplete", "Tracked Observatory round completed with a different subject set than the active configuration")
			}
			return
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	finish("observatory_probe_timeout", fmt.Sprintf("Tracked Observatory round not confirmed within %s; normal scheduled probing continues", timeout))
}
