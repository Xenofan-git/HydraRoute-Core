package dnsservice

import (
	mdns "github.com/miekg/dns"
	"hydraroute.local/core/internal/compiler"
	"testing"
)

func TestRuleDNSRespectsRoutingPriorityAndFallback(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}, {Name: "two", Protocol: "Do53", Address: "127.0.0.1:54", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"first": {"two"}, "second": {"one"}}
	if err := m.Save(cfg); err != nil {
		t.Fatal(err)
	}
	m.SetRoutingRules([]compiler.RoutingRule{{ID: "first", Enabled: true, MatchType: "domain", Values: []string{"domain:example.com"}}, {ID: "second", Enabled: true, MatchType: "domain", Values: []string{"full:a.example.com"}}})
	req := new(mdns.Msg)
	req.SetQuestion("a.example.com.", mdns.TypeA)
	candidates, matched := m.ruleUpstreams(req, m.Config())
	if !matched || len(candidates) != 1 || candidates[0].Name != "two" {
		t.Fatalf("first matching rule must win: %v %v", matched, candidates)
	}
	req.SetQuestion("unrelated.test.", mdns.TypeA)
	_, matched = m.ruleUpstreams(req, m.Config())
	if matched {
		t.Fatal("unrelated domain must use general DNS")
	}
}
func TestRuleDNSRejectsUnknownServer(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.RuleDNS = map[string][]string{"r": {"missing"}}
	if err := m.Save(cfg); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestMixedRuleDNSDomainProjection(t *testing.T) {
	rule := compiler.RoutingRule{Enabled: true, MatchType: "mixed", Values: []string{"192.0.2.1", "domain:example.com", "full:exact.example", "geoip:private"}}
	if !dnsRuleMatches("a.example.com", rule) || !dnsRuleMatches("exact.example", rule) {
		t.Fatal("domain part missing")
	}
	for _, host := range []string{"192.0.2.1", "a.exact.example", "other.example"} {
		if dnsRuleMatches(host, rule) {
			t.Fatalf("unexpected DNS match %q", host)
		}
	}
	rule.Enabled = false
	if dnsRuleMatches("example.com", rule) {
		t.Fatal("disabled rule matched")
	}
}

func TestRoutingConfigDisablesDormantAssignmentsAndCopiesValues(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"first": {"one"}}
	rules := []compiler.RoutingRule{{ID: "first", Enabled: true, MatchType: "mixed", Values: []string{"full:Exact.Example.", "192.0.2.1"}}}
	req := new(mdns.Msg)
	req.SetQuestion("EXACT.EXAMPLE.", mdns.TypeA)
	m.SetRoutingConfig(compiler.RoutingConfig{Enabled: true, Rules: rules})
	rules[0].Values[0] = "full:other.example"
	if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 {
		t.Fatal("snapshot alias or normalized match failed")
	}
	req.SetQuestion("sub.exact.example.", mdns.TypeA)
	if _, ok := m.ruleUpstreams(req, cfg); ok {
		t.Fatal("full matched subdomain")
	}
	req.SetQuestion("exact.example.", mdns.TypeA)
	m.SetRoutingConfig(compiler.RoutingConfig{Enabled: false, Rules: rules})
	if _, ok := m.ruleUpstreams(req, cfg); ok {
		t.Fatal("disabled routing matched")
	}
}

func TestConjunctionDNSUsesGeneralFallback(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"and": {"one"}, "later": {"one"}}
	rules := []compiler.RoutingRule{{ID: "and", Enabled: true, MatchType: "mixed", MatchOperator: "and", Values: []string{"domain:example.test", "192.0.2.1"}}, {ID: "later", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test", "domain:unrelated.test"}}}
	m.SetRoutingRules(rules)
	req := new(mdns.Msg)
	req.SetQuestion("a.example.test.", mdns.TypeA)
	if _, ok := m.ruleUpstreams(req, cfg); ok {
		t.Fatal("unresolved AND must not select its own or a later rule DNS")
	}
	req.SetQuestion("unrelated.test.", mdns.TypeA)
	if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 {
		t.Fatal("unrelated domain lost")
	}
	rules[0].MatchOperator = ""
	m.SetRoutingRules(rules)
	req.SetQuestion("a.example.test.", mdns.TypeA)
	if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 {
		t.Fatal("legacy OR changed")
	}
}

func TestSharedDisabledRuleDoesNotSelectDNS(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}, {Name: "two", Protocol: "Do53", Address: "127.0.0.1:54", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"first": {"one"}, "second": {"two"}}
	rules := []compiler.RoutingRule{{ID: "first", Enabled: true, SharedDisabled: true, MatchType: "domain", Values: []string{"domain:example.test"}}, {ID: "second", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test"}}}
	m.SetRoutingRules(rules)
	req := new(mdns.Msg)
	req.SetQuestion("a.example.test.", mdns.TypeA)
	if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 || got[0].Name != "two" {
		t.Fatal(got, ok)
	}
	rules[0].SharedDisabled = false
	m.SetRoutingRules(rules)
	if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 || got[0].Name != "one" {
		t.Fatal(got, ok)
	}
}

func TestTransportRuleDNSRemainsConservative(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"first": {"one"}, "later": {"one"}}
	later := compiler.RoutingRule{ID: "later", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test", "domain:other.test"}}
	for _, first := range []compiler.RoutingRule{
		{ID: "first", Enabled: true, MatchType: "transport", Network: "udp"},
		{ID: "first", Enabled: true, MatchType: "ip", DestinationPorts: "443", Values: []string{"192.0.2.1"}},
		{ID: "first", Enabled: true, MatchType: "mixed", Network: "tcp", Values: []string{"domain:unrelated.test", "192.0.2.1"}},
		{ID: "first", Enabled: true, MatchType: "domain", DestinationPorts: "443", Values: []string{"domain:example.test"}},
	} {
		m.SetRoutingRules([]compiler.RoutingRule{first, later})
		req := new(mdns.Msg)
		req.SetQuestion("example.test.", mdns.TypeA)
		if _, ok := m.ruleUpstreams(req, cfg); ok {
			t.Fatal("transport rule misclassified", first)
		}
		if first.MatchType == "domain" {
			req.SetQuestion("other.test.", mdns.TypeA)
			if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 {
				t.Fatal("nonmatching domain blocked", got, ok)
			}
		}
	}
}

func TestSourceRuleDNSRemainsConservative(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"first": {"one"}, "later": {"one"}}
	later := compiler.RoutingRule{ID: "later", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test", "domain:other.test"}}
	for _, first := range []compiler.RoutingRule{
		{ID: "first", Enabled: true, MatchType: "transport", SourceIPs: []string{"127.0.0.1"}},
		{ID: "first", Enabled: true, MatchType: "transport", SourcePorts: "1024-65535"},
		{ID: "first", Enabled: true, MatchType: "domain", SourceIPs: []string{"127.0.0.1"}, Values: []string{"domain:example.test"}},
	} {
		m.SetRoutingRules([]compiler.RoutingRule{first, later})
		req := new(mdns.Msg)
		req.SetQuestion("example.test.", mdns.TypeA)
		if _, ok := m.ruleUpstreams(req, cfg); ok {
			t.Fatal("source rule misclassified", first)
		}
		if first.MatchType == "domain" {
			req.SetQuestion("other.test.", mdns.TypeA)
			if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 {
				t.Fatal(got, ok)
			}
		}
	}
}

func TestL7RuleDNSRemainsConservative(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	cfg := m.Config()
	cfg.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}}
	cfg.RuleDNS = map[string][]string{"first": {"one"}, "later": {"one"}}
	later := compiler.RoutingRule{ID: "later", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test", "domain:other.test"}}
	for _, first := range []compiler.RoutingRule{
		{ID: "first", Enabled: true, MatchType: "transport", Protocols: []string{"tls"}},
		{ID: "first", Enabled: true, MatchType: "domain", Protocols: []string{"http"}, Values: []string{"domain:example.test"}},
	} {
		m.SetRoutingRules([]compiler.RoutingRule{first, later})
		req := new(mdns.Msg)
		req.SetQuestion("example.test.", mdns.TypeA)
		if _, ok := m.ruleUpstreams(req, cfg); ok {
			t.Fatal("protocol not known at DNS time", first)
		}
		if first.MatchType == "domain" {
			req.SetQuestion("other.test.", mdns.TypeA)
			if got, ok := m.ruleUpstreams(req, cfg); !ok || len(got) != 1 {
				t.Fatal(got, ok)
			}
		}
	}
}
