package api

import (
	"encoding/json"
	"hydraroute.local/core/internal/compiler"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestRoutingAuditMixed(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{
		{ID: "mixed", Name: "Mixed", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.org", "192.0.2.0/24"}, Action: "direct"},
		{ID: "off", Name: "Off", Enabled: false, MatchType: "domain", Values: []string{"domain:off.example"}, Action: "direct"},
	}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	a := auditSharedRules(cfg, data)
	if a.State != "consistent" || a.ExpectedEntries != 3 || a.PreparedEntries != 3 || a.LogicalRules != 1 || a.MixedRules != 1 {
		t.Fatalf("%+v", a)
	}
	cfg.DomainStrategy = "AsIs"
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("strategy mismatch: %+v", a)
	}
	cfg.DomainStrategy = ""
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	rules := doc["routing"].(map[string]any)["rules"].([]any)
	// Swap the two components of the mixed rule.
	rules[len(rules)-3], rules[len(rules)-2] = rules[len(rules)-2], rules[len(rules)-3]
	altered, _ := json.Marshal(doc)
	if a := auditSharedRules(cfg, altered); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
	if a := auditSharedRules(cfg, nil); a.State != "not_prepared" {
		t.Fatalf("%+v", a)
	}
	cfg.Enabled = false
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
	if a := auditSharedRules(cfg, nil); a.State != "disabled" {
		t.Fatalf("%+v", a)
	}
}
func TestDomainDiagnosticsRoutingAuditReadOnly(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, localPost("/v1/diagnostics/domain", `{"target":"127.0.0.1"}`))
	var result struct {
		Audit routingAudit `json:"routing_audit"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Audit.State != "disabled" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	h.opMu.Lock()
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, localPost("/v1/diagnostics/domain", `{"target":"127.0.0.1"}`))
	h.opMu.Unlock()
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Audit.State != "busy" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRoutingDomainStrategyPersistence(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	body := `{"enabled":false,"port":16321,"default_action":"block","domain_strategy":"IPOnDemand","rules":[]}`
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, localPut("/v1/routing", body))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cfg, found, err := h.routingStore.Load()
	if err != nil || !found || cfg.DomainStrategy != "IPOnDemand" {
		t.Fatal(cfg, found, err)
	}
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, localPut("/v1/routing", `{"enabled":false,"domain_strategy":"invalid"}`))
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	cfg, _, err = h.routingStore.Load()
	if err != nil || cfg.DomainStrategy != "IPOnDemand" {
		t.Fatal("invalid strategy replaced saved state")
	}
}

func TestRoutingAuditConjunction(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "and", Name: "AND", Enabled: true, MatchType: "mixed", MatchOperator: "and", Values: []string{"domain:example.test", "192.0.2.0/24"}, Action: "direct"}}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if a := auditSharedRules(cfg, data); a.State != "consistent" || a.ExpectedEntries != 2 || a.PreparedEntries != 2 {
		t.Fatalf("%+v", a)
	}
	cfg.Rules[0].MatchOperator = ""
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
}

func TestRoutingAuditSharedParticipation(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "off", Name: "Off", Enabled: true, SharedDisabled: true, MatchType: "ip", Values: []string{"192.0.2.0/24"}, Action: "direct"}}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if a := auditSharedRules(cfg, data); a.State != "consistent" || a.LogicalRules != 0 || a.ExpectedEntries != 1 || a.PreparedEntries != 1 {
		t.Fatalf("%+v", a)
	}
	cfg.Rules[0].SharedDisabled = false
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
}

func TestRoutingAuditTransport(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "transport", Name: "Transport", Enabled: true, MatchType: "transport", DestinationPorts: "53, 5353", Network: "udp", Action: "direct"}}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if a := auditSharedRules(cfg, data); a.State != "consistent" || a.ExpectedEntries != 2 {
		t.Fatalf("%+v", a)
	}
	cfg.Rules[0].Network = "tcp"
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
}

func TestRoutingAuditSourceConditions(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "source", Name: "Source", Enabled: true, MatchType: "transport", SourceIPs: []string{"127.0.0.1"}, SourcePorts: "1024-65535", Action: "direct"}}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if a := auditSharedRules(cfg, data); a.State != "consistent" || a.ExpectedEntries != 2 {
		t.Fatalf("%+v", a)
	}
	cfg.Rules[0].SourcePorts = "1234"
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
}

func TestRoutingAuditL7Conditions(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "l7", Name: "L7", Enabled: true, MatchType: "transport", Protocols: []string{"http", "tls"}, Action: "direct"}}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, L7Sniffing: compiler.L7SniffingConfig{Enabled: true, HTTP: true, TLS: true}, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if a := auditSharedRules(cfg, data); a.State != "consistent" || a.ExpectedEntries != 2 {
		t.Fatalf("%+v", a)
	}
	cfg.Rules[0].Protocols = []string{"http"}
	if a := auditSharedRules(cfg, data); a.State != "mismatch" {
		t.Fatalf("%+v", a)
	}
}

func TestRoutingAuditIncludesStaticRuleDiagnostics(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{
		{ID: "broad", Name: "Broad", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test"}, Action: "direct"},
		{ID: "narrow", Name: "Narrow", Enabled: true, MatchType: "domain", Values: []string{"full:a.example.test"}, Action: "block"},
	}}
	got := auditSharedRules(cfg, nil)
	if got.State != "not_prepared" || got.RuleDiagnostics.State != "checked" || len(got.RuleDiagnostics.Findings) != 1 || !got.RuleDiagnostics.Findings[0].DifferentTarget {
		t.Fatalf("%+v", got)
	}
	cfg.Enabled = false
	got = auditSharedRules(cfg, nil)
	if got.RuleDiagnostics.State != "disabled" || len(got.RuleDiagnostics.Findings) != 0 {
		t.Fatalf("%+v", got)
	}
}
