package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hydraroute.local/core/internal/diagnostic"
)

func TestDiagnosticAPIAndRecovery(t *testing.T) {
	dir := t.TempDir()
	s := NewWithStateDir(apiSupervisor(t), dir)
	s.recordEvent("warning", "health", "diagnostic_test", "secret-example-must-not-be-copied")
	s.runHealthCheck(context.Background())
	call := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		return w
	}
	rr := call(localGet("/v1/health/diagnostics?limit=20"))
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "secret-example") || !strings.Contains(rr.Body.String(), "health_sample") || !strings.Contains(rr.Body.String(), "diagnostic_test") {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if rr = call(localPost("/v1/health/diagnostics", `{"extended":true}`)); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body.String())
	}
	s = NewWithStateDir(apiSupervisor(t), dir)
	rr = call(localGet("/v1/health/diagnostics"))
	var out struct {
		Status diagnostic.Status `json:"status"`
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &out) != nil || !out.Status.Extended {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if rr = call(localPost("/v1/health/diagnostics", `{}`)); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr = call(localGet("/v1/health/diagnostics?limit=201")); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr = call(localPost("/v1/health/diagnostics", `{"extended":false}`)); rr.Code != 200 {
		t.Fatal(rr.Code)
	}
	if err := os.Chmod(filepath.Join(dir, "diagnostics"), 0755); err != nil {
		t.Fatal(err)
	}
	s.recordEvent("warning", "health", "failure_test", "diagnostic failure should not affect event store")
	if s.diagnostics.Status().WriteErrors == 0 {
		t.Fatal("failure not recorded")
	}
	found := false
	for _, e := range s.events.List(100, 0) {
		if e.Type == "failure_test" {
			found = true
		}
	}
	if !found {
		t.Fatal("primary event missing")
	}
	s.runHealthCheck(context.Background())
}

func TestDiagnosticServingLifecycle(t *testing.T) {
	s := NewWithStateDir(apiSupervisor(t), t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, "127.0.0.1:0") }()
	until := time.Now().Add(3 * time.Second)
	for !s.diagnostics.Status().Async && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
	}
	if !s.diagnostics.Status().Async {
		t.Fatal("writer not active")
	}
	s.recordEvent("info", "health", "lifecycle_test", "serving writer")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not drain writer")
	}
	st := s.diagnostics.Status()
	if st.Async || st.Pending != 0 || st.Dropped != 0 || st.WriteErrors != 0 {
		t.Fatal(st)
	}
	rows, err := s.diagnostics.Recent(50)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Kind == "event" && strings.Contains(string(r.Data), "lifecycle_test") {
			return
		}
	}
	t.Fatal("shutdown lost event")
}

func TestDiagnosticStartupCorruptionStatus(t *testing.T) {
	dir := t.TempDir()
	logdir := filepath.Join(dir, "diagnostics")
	if err := os.Mkdir(logdir, 0700); err != nil {
		t.Fatal(err)
	}
	bad := append(make([]byte, 838), '\n')
	if err := os.WriteFile(filepath.Join(logdir, "health.jsonl.2"), bad, 0600); err != nil {
		t.Fatal(err)
	}
	s := NewWithStateDir(apiSupervisor(t), dir)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, localGet("/v1/health/diagnostics?limit=20"))
	var out struct {
		Status diagnostic.Status `json:"status"`
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &out) != nil || out.Status.CorruptAtStartup != 1 || !out.Status.StartupScanComplete {
		t.Fatal(rr.Code, rr.Body.String())
	}
}
