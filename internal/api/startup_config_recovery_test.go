package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hydraroute.local/core/internal/profiles"
)

func startupRecoveryFixture(t *testing.T, auto bool) *Server {
	t.Helper()
	h := NewWithOptions(apiSupervisor(t), filepath.Join(t.TempDir(), "state"), Options{AutoStart: auto})
	return h
}
func startupRecoverySaveProfile(t *testing.T, h *Server, enabled bool) {
	t.Helper()
	if err := h.profileStore.Save(profiles.Profile{ID: "first", SourceID: "providerA", Enabled: enabled, Port: 16176, Links: []string{"vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge"}}); err != nil {
		t.Fatal(err)
	}
}
func TestStartupConfigRecoveryMissing(t *testing.T) {
	h := startupRecoveryFixture(t, true)
	startupRecoverySaveProfile(t, h, true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	h.runStartupConfigRecovery(ctx)
	st := h.supervisor.Status()
	if !st.Configured || !st.Running || !st.Desired {
		t.Fatal(st)
	}
	_, path := h.supervisor.Paths()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if h.refreshState.LastSuccess == nil || h.refreshState.ConsecutiveFailures != 0 {
		t.Fatal(h.refreshState)
	}
	first := st.PID
	h.runStartupConfigRecovery(ctx)
	if st := h.supervisor.Status(); st.PID != first {
		t.Fatal("unexpected restart", st)
	}
}
func TestStartupConfigRecoverySkipsIneligible(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		auto, profile, enabled, stopped bool
	}{
		{"empty", true, false, false, false},
		{"disabled", true, true, false, false},
		{"autostart_off", false, true, true, false},
		{"operator_stop", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startupRecoveryFixture(t, tc.auto)
			if tc.profile {
				startupRecoverySaveProfile(t, h, tc.enabled)
			}
			if tc.stopped {
				rr := httptest.NewRecorder()
				h.mux.ServeHTTP(rr, localPost("/v1/runtime", `{"action":"stop"}`))
				if rr.Code != http.StatusOK {
					t.Fatal(rr.Code)
				}
			}
			done, err := h.startupConfigAttempt(context.Background())
			if !done || err != nil || h.supervisor.Status().Configured {
				t.Fatal(done, err, h.supervisor.Status())
			}
			if h.refreshState.LastAttempt != nil {
				t.Fatal("ineligible startup attempted refresh")
			}
		})
	}
}
func TestStartupConfigRecoveryExistingAndPending(t *testing.T) {
	for _, kind := range []string{"existing", "pending"} {
		t.Run(kind, func(t *testing.T) {
			h := startupRecoveryFixture(t, true)
			startupRecoverySaveProfile(t, h, true)
			_, path := h.supervisor.Paths()
			if kind == "existing" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("preserve me"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(filepath.Join(h.stateDir, subscriptionTxnName), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			done, err := h.startupConfigAttempt(context.Background())
			if kind == "existing" {
				data, readErr := os.ReadFile(path)
				if !done || err != nil || readErr != nil || string(data) != "preserve me" {
					t.Fatal(done, err, readErr)
				}
			} else if done || err == nil {
				t.Fatal(done, err)
			}
			if h.supervisor.Status().Configured || h.refreshState.LastAttempt != nil {
				t.Fatal("unexpected preparation")
			}
		})
	}
}
func TestStartupConfigRecoveryManualStopSurvivesRefresh(t *testing.T) {
	h := startupRecoveryFixture(t, true)
	startupRecoverySaveProfile(t, h, true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	h.runStartupConfigRecovery(ctx)
	if !h.supervisor.Status().Running {
		t.Fatal("not running")
	}
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPost("/v1/runtime", `{"action":"stop"}`))
	if rr.Code != http.StatusOK {
		t.Fatal(rr.Code)
	}
	stored, err := h.profileStore.ListProfiles()
	if err != nil || len(stored) != 1 {
		t.Fatal(err)
	}
	p := stored[0]
	p.Port = 16177
	if err := h.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := h.refreshProfilesCachedLocked(ctx); err != nil {
		t.Fatal(err)
	}
	st := h.supervisor.Status()
	if !st.Configured || st.Running || st.Desired {
		t.Fatal(st)
	}
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPost("/v1/runtime", `{"action":"start"}`))
	if rr.Code != http.StatusOK || !h.supervisor.Status().Running || h.operatorStopped {
		t.Fatal(rr.Code, h.supervisor.Status())
	}
}

func TestStartupConfigRecoveryPrefersCache(t *testing.T) {
	h := startupRecoveryFixture(t, true)
	p := profiles.Profile{ID: "first", SourceID: "providerA", Enabled: true, Port: 16176, SubscriptionURL: "https://example.org/sub", CachedSubscription: "vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge", LastSubscriptionUpdate: 100, AutoUpdateEnabled: true, AutoUpdateInterval: 1440}
	if err := h.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	calls := 0
	h.subscriptionFetcher = func(context.Context, string) (string, error) {
		calls++
		return "", fmt.Errorf("test provider unavailable")
	}
	done, err := h.startupConfigAttempt(context.Background())
	if !done || err != nil || calls != 0 || !h.supervisor.Status().Running {
		t.Fatal(done, err, calls, h.supervisor.Status())
	}
	got, err := h.profileStore.Get(p.ID)
	if err != nil || got.LastSubscriptionUpdate != 100 || got.CachedSubscription != p.CachedSubscription {
		t.Fatal("cache changed", err)
	}
}
func TestStartupConfigRecoveryRetry(t *testing.T) {
	h := startupRecoveryFixture(t, true)
	p := profiles.Profile{ID: "first", SourceID: "providerA", Enabled: true, Port: 16176, SubscriptionURL: "https://example.org/sub"}
	if err := h.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	h.subscriptionFetcher = func(context.Context, string) (string, error) { return "", fmt.Errorf("test provider unavailable") }
	done, err := h.startupConfigAttempt(context.Background())
	if done || err == nil || h.supervisor.Status().Configured || h.refreshState.ConsecutiveFailures != 1 {
		t.Fatal(done, err, h.supervisor.Status(), h.refreshState)
	}
	h.subscriptionFetcher = func(context.Context, string) (string, error) {
		return "vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge", nil
	}
	done, err = h.startupConfigAttempt(context.Background())
	if !done || err != nil || !h.supervisor.Status().Running || h.refreshState.ConsecutiveFailures != 0 {
		t.Fatal(done, err, h.supervisor.Status(), h.refreshState)
	}
}
