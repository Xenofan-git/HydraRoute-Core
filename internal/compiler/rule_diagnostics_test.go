package compiler

import "testing"

func diagnosticConfig(rules ...RoutingRule) RoutingConfig {
	return RoutingConfig{Enabled: true, Rules: rules}
}
func diagnosticDomain(id, value, action string) RoutingRule {
	return RoutingRule{ID: id, Name: id, Enabled: true, MatchType: "domain", Values: []string{value}, Action: action}
}
func TestRuleDiagnosticsDomainPriority(t *testing.T) {
	cfg := diagnosticConfig(diagnosticDomain("broad", "domain:example.test", "direct"), diagnosticDomain("narrow", "full:a.example.test", "block"), diagnosticDomain("unrelated", "full:notexample.test", "block"))
	got := AnalyzeRoutingRules(cfg)
	if got.State != "checked" || got.CheckedRules != 3 || len(got.Findings) != 1 {
		t.Fatalf("%+v", got)
	}
	f := got.Findings[0]
	if f.EarlierID != "broad" || f.LaterID != "narrow" || f.Kind != "shadowed" || !f.DifferentTarget || f.EarlierPosition != 1 || f.LaterPosition != 2 {
		t.Fatal(f)
	}
	cfg.Rules[0], cfg.Rules[1] = cfg.Rules[1], cfg.Rules[0]
	if got := AnalyzeRoutingRules(cfg); len(got.Findings) != 0 {
		t.Fatal(got)
	}
}
func TestRuleDiagnosticsMixedBranches(t *testing.T) {
	early := diagnosticDomain("early", "domain:example.test", "direct")
	late := RoutingRule{ID: "late", Name: "late", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.test", "192.0.2.0/24"}, Action: "block"}
	cfg := diagnosticConfig(early, late)
	got := AnalyzeRoutingRules(cfg)
	if len(got.Findings) != 1 || got.Findings[0].Kind != "partial_branch" || got.Findings[0].CoveredBranches != 1 || got.Findings[0].TotalBranches != 2 {
		t.Fatal(got)
	}
	cfg.Rules[1].MatchOperator = "and"
	got = AnalyzeRoutingRules(cfg)
	if len(got.Findings) != 1 || got.Findings[0].Kind != "shadowed" {
		t.Fatal(got)
	}
	cfg.Rules[0], cfg.Rules[1] = cfg.Rules[1], cfg.Rules[0]
	if got := AnalyzeRoutingRules(cfg); len(got.Findings) != 0 {
		t.Fatal(got)
	}
}
func TestRuleDiagnosticsConnectionConditions(t *testing.T) {
	early := RoutingRule{ID: "early", Name: "early", Enabled: true, MatchType: "ip", Values: []string{"192.0.2.0/24"}, DestinationPorts: "80-90,91-100", Network: "tcp", SourceIPs: []string{"198.51.100.0/24"}, SourcePorts: "1000-2000", Protocols: []string{"http", "tls"}, Action: "block"}
	late := RoutingRule{ID: "late", Name: "late", Enabled: true, MatchType: "ip", Values: []string{"192.0.2.42"}, DestinationPorts: "85-95", Network: "tcp", SourceIPs: []string{"198.51.100.9"}, SourcePorts: "1500", Protocols: []string{"tls"}, Action: "block"}
	cfg := diagnosticConfig(early, late)
	got := AnalyzeRoutingRules(cfg)
	if len(got.Findings) != 1 || got.Findings[0].Kind != "shadowed" || got.Findings[0].DifferentTarget {
		t.Fatal(got)
	}
	for _, change := range []func(*RoutingRule){
		func(r *RoutingRule) { r.DestinationPorts = "85-101" },
		func(r *RoutingRule) { r.Network = "" },
		func(r *RoutingRule) { r.SourceIPs = nil },
		func(r *RoutingRule) { r.SourcePorts = "1500,3000" },
		func(r *RoutingRule) { r.Protocols = nil },
		func(r *RoutingRule) { r.Values = []string{"192.0.2.42", "203.0.113.1"} },
	} {
		candidate := late
		change(&candidate)
		cfg.Rules[1] = candidate
		if got := AnalyzeRoutingRules(cfg); len(got.Findings) != 0 {
			t.Fatal(got)
		}
	}
}
func TestRuleDiagnosticsOpaqueConditionsAndDisabled(t *testing.T) {
	a := diagnosticDomain("a", "geosite:example", "direct")
	b := diagnosticDomain("b", "geosite:other", "block")
	c := diagnosticDomain("c", "geosite:example", "block")
	cfg := diagnosticConfig(a, b, c)
	if got := AnalyzeRoutingRules(cfg); len(got.Findings) != 1 || got.Findings[0].LaterID != "c" {
		t.Fatal(got)
	}
	cfg.Rules[0].SharedDisabled = true
	if got := AnalyzeRoutingRules(cfg); got.CheckedRules != 2 || len(got.Findings) != 0 {
		t.Fatal(got)
	}
	cfg.Rules[0].SharedDisabled = false
	cfg.Rules[0].Enabled = false
	if got := AnalyzeRoutingRules(cfg); got.CheckedRules != 2 || len(got.Findings) != 0 {
		t.Fatal(got)
	}
	cfg.Enabled = false
	if got := AnalyzeRoutingRules(cfg); got.State != "disabled" || got.CheckedRules != 0 {
		t.Fatal(got)
	}
}
func TestRuleDiagnosticsInvalidAndBounded(t *testing.T) {
	cfg := diagnosticConfig(diagnosticDomain("bad", "broken", "direct"))
	if got := AnalyzeRoutingRules(cfg); got.State != "invalid" || len(got.InvalidRules) != 1 || got.CheckedRules != 0 {
		t.Fatal(got)
	}
	cfg.Rules = nil
	for i := 0; i < 30; i++ {
		cfg.Rules = append(cfg.Rules, diagnosticDomain("duplicate", "domain:example.test", "direct"))
	}
	if got := AnalyzeRoutingRules(cfg); len(got.Findings) != 256 || !got.Truncated {
		t.Fatal(len(got.Findings), got.Truncated)
	}
}

func TestRuleDiagnosticsGeoExpansion(t *testing.T) {
	cfg := diagnosticConfig(diagnosticDomain("a", "geosite:broad", "direct"), diagnosticDomain("b", "geosite:narrow", "block"), diagnosticDomain("c", "full:video.example.test", "block"))
	expansions := map[string][]string{"geosite:broad": {"domain:example.test", "regexp:^sample"}, "geosite:narrow": {"full:a.example.test"}}
	got := AnalyzeRoutingRulesWithGeo(cfg, expansions)
	if got.GeoExpanded != 2 || len(got.GeoUnresolved) != 0 || len(got.Findings) != 2 {
		t.Fatal(got)
	}
	for _, f := range got.Findings {
		if f.EarlierID != "a" || !f.DifferentTarget || f.Kind != "shadowed" {
			t.Fatal(f)
		}
	}
	got = AnalyzeRoutingRulesWithGeo(cfg, map[string][]string{"geosite:broad": {"domain:example.test"}})
	if got.GeoExpanded != 1 || len(got.GeoUnresolved) != 1 || got.GeoUnresolved[0] != "geosite:narrow" || len(got.Findings) != 1 || got.Findings[0].LaterID != "c" {
		t.Fatal(got)
	}
	got = AnalyzeRoutingRulesWithGeo(cfg, map[string][]string{"geosite:broad": {"geoip:invalid"}})
	if got.GeoExpanded != 0 || len(got.GeoUnresolved) != 2 || len(got.Findings) != 0 {
		t.Fatal(got)
	}
}
func TestRuleDiagnosticsGeoIPAndMixed(t *testing.T) {
	cfg := diagnosticConfig(
		RoutingRule{ID: "a", Name: "a", Enabled: true, MatchType: "ip", Values: []string{"geoip:broad"}, Action: "direct"},
		RoutingRule{ID: "b", Name: "b", Enabled: true, MatchType: "mixed", Values: []string{"geoip:narrow", "domain:example.test"}, Action: "block"},
	)
	expansions := map[string][]string{"geoip:broad": {"192.0.2.0/24", "2001:db8::/32"}, "geoip:narrow": {"192.0.2.1", "2001:db8:1::/48"}}
	got := AnalyzeRoutingRulesWithGeo(cfg, expansions)
	if len(got.Findings) != 1 || got.Findings[0].Kind != "partial_branch" || got.GeoExpanded != 2 {
		t.Fatal(got)
	}
	cfg.Rules[1].MatchOperator = "and"
	got = AnalyzeRoutingRulesWithGeo(cfg, expansions)
	if len(got.Findings) != 1 || got.Findings[0].Kind != "shadowed" {
		t.Fatal(got)
	}
	cfg.Rules[0].Network = "udp"
	cfg.Rules[1].Network = "tcp"
	if got := AnalyzeRoutingRulesWithGeo(cfg, expansions); len(got.Findings) != 0 {
		t.Fatal(got)
	}
}

func TestRuleDiagnosticsPartialDomainCoverage(t *testing.T) {
	a := diagnosticDomain("a", "domain:example.test", "direct")
	b := diagnosticDomain("b", "geosite:list", "block")
	cfg := diagnosticConfig(a, b)
	exp := map[string][]string{"geosite:list": {"full:a.example.test", "domain:b.example.test", "domain:other.test"}}
	r := AnalyzeRoutingRulesWithGeo(cfg, exp)
	if len(r.Findings) != 1 || r.Findings[0].Kind != "partial_domains" || r.Findings[0].CoveredDomains != 2 || r.Findings[0].TotalDomains != 3 || len(r.Findings[0].Examples) != 2 {
		t.Fatal(r)
	}
	cfg.Rules[0].Network = "tcp"
	cfg.Rules[1].Network = "udp"
	if r := AnalyzeRoutingRulesWithGeo(cfg, exp); len(r.Findings) != 0 {
		t.Fatal(r)
	}
}
