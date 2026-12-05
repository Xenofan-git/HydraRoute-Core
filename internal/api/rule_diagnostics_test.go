package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"hydraroute.local/core/internal/compiler"
)

func TestRoutingDiagnosticsDraftDoesNotPersist(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	saved := compiler.RoutingConfig{Enabled: false, Port: 16080, DefaultAction: "block"}
	if err := h.routingStore.Save(saved); err != nil {
		t.Fatal(err)
	}
	body := `{"enabled":true,"rules":[{"id":"a","name":"Broad","enabled":true,"match_type":"domain","values":["domain:example.test"],"action":"direct"},{"id":"b","name":"Narrow","enabled":true,"match_type":"domain","values":["full:a.example.test"],"action":"block"}]}`
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPost("/v1/routing/diagnostics", body))
	if rr.Code != http.StatusOK {
		t.Fatal(rr.Code, rr.Body.String())
	}
	var result compiler.RuleDiagnostics
	if err := json.Unmarshal(rr.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.State != "checked" || len(result.Findings) != 1 || !result.Findings[0].DifferentTarget {
		t.Fatalf("%+v", result)
	}
	after, found, err := h.routingStore.Load()
	if err != nil || !found || after.Enabled || after.Port != 16080 || after.DefaultAction != "block" || len(after.Rules) != 0 || h.supervisor.Status().Configured {
		t.Fatal(after, found, err)
	}
	req := localPost("/v1/routing/diagnostics", body)
	req.RemoteAddr = "192.0.2.10:10000"
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatal(rr.Code)
	}
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPost("/v1/routing/diagnostics", `{"unknown":true}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatal(rr.Code)
	}
}
