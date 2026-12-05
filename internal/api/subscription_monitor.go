package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type subscriptionMonitorRow struct {
	ID                string     `json:"id"`
	ProfileEnabled    bool       `json:"profile_enabled"`
	AutoUpdateEnabled bool       `json:"auto_update_enabled"`
	IntervalSeconds   int64      `json:"interval_seconds"`
	LastDownloadedAt  *time.Time `json:"last_downloaded_at,omitempty"`
	NextDueAt         *time.Time `json:"next_due_at,omitempty"`
}

type refreshHistory struct {
	LastAttempt         *time.Time `json:"last_attempt,omitempty"`
	LastSuccess         *time.Time `json:"last_success,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	Interrupted         bool       `json:"interrupted,omitempty"`
}

// Do not expose source URLs, response bodies or arbitrary nested error strings.
func safeRefreshError(raw string) string {
	if raw == "" {
		return ""
	}
	switch {
	case strings.Contains(raw, "subscription refresh failed"), raw == "subscription_download_failed":
		return "subscription_download_failed"
	case strings.Contains(raw, "parsing failed"), raw == "subscription_parse_failed":
		return "subscription_parse_failed"
	case strings.Contains(raw, "config validation"), raw == "configuration_validation_failed":
		return "configuration_validation_failed"
	case strings.Contains(raw, "startup failed"), raw == "runtime_start_failed":
		return "runtime_start_failed"
	case strings.Contains(raw, "cache could not be saved"), raw == "subscription_cache_failed":
		return "subscription_cache_failed"
	case raw == "refresh_interrupted":
		return raw
	default:
		return "refresh_failed"
	}
}

func (s *Server) loadRefreshHistory() {
	if s.stateDir == "" {
		return
	}
	path := filepath.Join(s.stateDir, "refresh-history.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var h refreshHistory
	if json.Unmarshal(data, &h) != nil || h.ConsecutiveFailures < 0 {
		return
	}
	s.refreshState.LastAttempt = h.LastAttempt
	s.refreshState.LastSuccess = h.LastSuccess
	s.refreshState.LastError = safeRefreshError(h.LastError)
	s.refreshState.ConsecutiveFailures = h.ConsecutiveFailures
	if h.Interrupted {
		s.refreshState.LastError = "refresh_interrupted"
	}
}

func (s *Server) persistRefreshHistoryLocked() error {
	if s.stateDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.stateDir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(s.stateDir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("refresh history directory must be private")
	}
	h := refreshHistory{s.refreshState.LastAttempt, s.refreshState.LastSuccess, safeRefreshError(s.refreshState.LastError), s.refreshState.ConsecutiveFailures, s.refreshState.Running}
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.stateDir, ".refresh-history-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(s.stateDir, "refresh-history.json"))
}

// Caller holds opMu; manual and scheduled operations share the same history.
func (s *Server) beginRefreshAttempt() {
	s.refreshMu.Lock()
	now := time.Now().UTC()
	s.refreshState.Running = true
	s.refreshState.LastAttempt = &now
	err := s.persistRefreshHistoryLocked()
	s.refreshMu.Unlock()
	if err != nil {
		s.recordEvent("warning", "subscriptions", "refresh_history_write_failed", "Subscription refresh history could not be saved")
	}
}
func (s *Server) finishRefreshAttempt(refreshErr error) {
	s.refreshMu.Lock()
	s.refreshState.Running = false
	if refreshErr == nil {
		now := time.Now().UTC()
		s.refreshState.LastSuccess = &now
		s.refreshState.LastError = ""
		s.refreshState.ConsecutiveFailures = 0
	} else {
		s.refreshState.LastError = refreshErr.Error()
		s.refreshState.ConsecutiveFailures++
	}
	err := s.persistRefreshHistoryLocked()
	s.refreshMu.Unlock()
	if err != nil {
		s.recordEvent("warning", "subscriptions", "refresh_history_write_failed", "Subscription refresh history could not be saved")
	}
}

func (s *Server) subscriptionMonitorStatus() (map[string]any, error) {
	s.refreshMu.Lock()
	status := s.refreshState
	legacyInterval := s.refreshOpts.RefreshInterval
	s.refreshMu.Unlock()
	status.LastError = safeRefreshError(status.LastError)
	rows := make([]subscriptionMonitorRow, 0)
	profileCount, enabledCount := 0, 0
	if s.profileStore != nil {
		items, err := s.profileStore.List()
		if err != nil {
			return nil, fmt.Errorf("cannot load subscription metadata")
		}
		profileCount = len(items)
		for _, p := range items {
			if p.Enabled {
				enabledCount++
			}
			if p.Input != "url" {
				continue
			}
			interval := int64(p.AutoUpdateInterval) * 60
			if interval < 300 {
				interval = 86400
			}
			row := subscriptionMonitorRow{ID: p.ID, ProfileEnabled: p.Enabled, AutoUpdateEnabled: p.AutoUpdateEnabled, IntervalSeconds: interval}
			if p.LastSubscriptionUpdate > 0 {
				at := time.Unix(p.LastSubscriptionUpdate, 0).UTC()
				row.LastDownloadedAt = &at
			}
			if p.AutoUpdateEnabled {
				due := time.Now().UTC()
				if row.LastDownloadedAt != nil {
					due = row.LastDownloadedAt.Add(time.Duration(interval) * time.Second)
				}
				row.NextDueAt = &due
				status.Enabled = true
				if status.IntervalSeconds == 0 || interval < status.IntervalSeconds {
					status.IntervalSeconds = interval
				}
			}
			rows = append(rows, row)
		}
	}
	result := map[string]any{
		"enabled": status.Enabled, "interval_seconds": status.IntervalSeconds, "running": status.Running,
		"last_attempt": status.LastAttempt, "last_success": status.LastSuccess, "next_attempt": status.NextAttempt,
		"last_error": status.LastError, "consecutive_failures": status.ConsecutiveFailures,
		"legacy_interval_seconds": int64(legacyInterval.Seconds()), "subscriptions": rows,
		"profile_count": profileCount, "enabled_profile_count": enabledCount,
	}
	return result, nil
}
