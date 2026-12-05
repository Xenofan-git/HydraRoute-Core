package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hydraroute.local/core/internal/profiles"
)

func TestSubscriptionMonitorStoredTimesAndRefreshHistory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s := NewWithStateDir(apiSupervisor(t), dir)
	stamp := time.Now().Add(-time.Hour).Unix()
	p := profiles.Profile{ID: "foreign", SourceID: "source", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/secret-subscription", CachedSubscription: "vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge", AutoUpdateEnabled: true, AutoUpdateInterval: 1440, LastSubscriptionUpdate: stamp}
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	status, err := s.subscriptionMonitorStatus()
	if err != nil {
		t.Fatal(err)
	}
	rows := status["subscriptions"].([]subscriptionMonitorRow)
	if len(rows) != 1 || rows[0].LastDownloadedAt.Unix() != stamp || rows[0].NextDueAt.Unix() != stamp+86400 || status["enabled"] != true {
		t.Fatal(status)
	}
	s.beginRefreshAttempt()
	s.finishRefreshAttempt(errors.New("profile foreign subscription refresh failed: https://example.org/secret-subscription"))
	r := httptest.NewRecorder()
	s.mux.ServeHTTP(r, localGet("/v1/refresh/status"))
	if r.Code != 200 || strings.Contains(r.Body.String(), "secret-subscription") || !strings.Contains(r.Body.String(), "subscription_download_failed") {
		t.Fatal(r.Code, r.Body.String())
	}
	restored := NewWithStateDir(apiSupervisor(t), dir)
	if restored.refreshState.ConsecutiveFailures != 1 || restored.refreshState.LastAttempt == nil || restored.refreshState.LastError != "subscription_download_failed" || restored.refreshState.Running {
		t.Fatal(restored.refreshState)
	}
	restored.beginRefreshAttempt()
	restored.finishRefreshAttempt(nil)
	again := NewWithStateDir(apiSupervisor(t), dir)
	if again.refreshState.LastSuccess == nil || again.refreshState.ConsecutiveFailures != 0 || again.refreshState.LastError != "" {
		t.Fatal(again.refreshState)
	}
	data, err := os.ReadFile(filepath.Join(dir, "refresh-history.json"))
	if err != nil || strings.Contains(string(data), "secret-subscription") {
		t.Fatal(err)
	}
	var history refreshHistory
	if json.Unmarshal(data, &history) != nil || history.Interrupted {
		t.Fatal(string(data))
	}
	again.beginRefreshAttempt()
	interrupted := NewWithStateDir(apiSupervisor(t), dir)
	if interrupted.refreshState.Running || interrupted.refreshState.LastError != "refresh_interrupted" {
		t.Fatal(interrupted.refreshState)
	}
}

func TestManualRefreshEndpointRecordsSuccessAndFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s := NewWithStateDir(apiSupervisor(t), dir)
	p := profiles.Profile{ID: "foreign", SourceID: "source", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/secret-subscription", AutoUpdateEnabled: true, AutoUpdateInterval: 1440}
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	s.subscriptionFetcher = func(_ context.Context, _ string) (string, error) {
		return "vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge", nil
	}
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, localPost("/v1/profiles/refresh", `{}`))
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if s.refreshState.LastSuccess == nil || s.refreshState.LastAttempt == nil || s.refreshState.Running {
		t.Fatal(s.refreshState)
	}
	status, err := s.subscriptionMonitorStatus()
	if err != nil {
		t.Fatal(err)
	}
	row := status["subscriptions"].([]subscriptionMonitorRow)[0]
	if row.LastDownloadedAt == nil || row.NextDueAt == nil || row.NextDueAt.Sub(*row.LastDownloadedAt) != 24*time.Hour {
		t.Fatal(row)
	}
	lastSuccess := *s.refreshState.LastSuccess
	s.subscriptionFetcher = func(_ context.Context, _ string) (string, error) { return "", errors.New("temporary source failure") }
	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, localPost("/v1/profiles/refresh", `{}`))
	if rr.Code == 200 || s.refreshState.Running || s.refreshState.ConsecutiveFailures != 1 || !s.refreshState.LastSuccess.Equal(lastSuccess) {
		t.Fatal(rr.Code, s.refreshState)
	}
	restored := NewWithStateDir(apiSupervisor(t), dir)
	if restored.refreshState.LastError != "subscription_download_failed" || !restored.refreshState.LastSuccess.Equal(lastSuccess) {
		t.Fatal(restored.refreshState)
	}
}
