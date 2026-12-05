package api

import (
	"encoding/json"
	"hydraroute.local/core/internal/compiler"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestNewRoutingDefaultsToDirectPreservesSavedChoice(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	check := func(want string, configured bool) {
		t.Helper()
		rr := httptest.NewRecorder()
		h.mux.ServeHTTP(rr, localGet("/v1/routing"))
		var got struct {
			Routing    compiler.RoutingConfig
			Configured bool
		}
		if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &got) != nil || got.Routing.DefaultAction != want || got.Configured != configured {
			t.Fatalf("unexpected routing response: %d %s", rr.Code, rr.Body.String())
		}
	}
	check("direct", false)
	if _, found, err := h.routingStore.Load(); err != nil || found {
		t.Fatal("GET persisted configuration", found, err)
	}
	for _, action := range []string{"block", "profile", "direct"} {
		if err := h.routingStore.Save(compiler.RoutingConfig{DefaultAction: action, DefaultProfileID: map[string]string{"profile": "foreign"}[action]}); err != nil {
			t.Fatal(err)
		}
		check(action, true)
	}
}
