package dnsservice

import (
	mdns "github.com/miekg/dns"
	"hydraroute.local/core/internal/compiler"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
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

func TestRuleDNSExclusionsPersistAndNeverFallBack(t *testing.T) {
	var oneHits, twoHits atomic.Int32
	one := startFakeDNSUpstream(t, "192.0.2.10", &oneHits)
	two := startFakeDNSUpstream(t, "192.0.2.20", &twoHits)
	path := t.TempDir() + "/dns.json"
	m := New(path)
	c := m.Config()
	c.Enabled = true
	c.AutoProvider = false
	c.Port = freeDNSPort(t)
	c.Servers = []Server{{Name: "one", Protocol: "Do53", Address: one, Enabled: true}, {Name: "two", Protocol: "Do53", Address: two, Enabled: true}}
	c.DefaultProvider = "one"
	c.RuleDNSExcluded = map[string][]string{"r": {"one"}}
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	m = New(path)
	m.SetRoutingRules([]compiler.RoutingRule{{ID: "r", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test"}}})
	if e := m.Start(); e != nil {
		t.Fatal(e)
	}
	defer m.Stop()
	ask := func(host string, rcode int, ip string) {
		t.Helper()
		q := new(mdns.Msg)
		q.SetQuestion(mdns.Fqdn(host), mdns.TypeA)
		resp, _, e := (&mdns.Client{Timeout: 3 * time.Second}).Exchange(q, net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)))
		if e != nil || resp.Rcode != rcode {
			t.Fatal(resp, e)
		}
		if ip != "" {
			if len(resp.Answer) != 1 || resp.Answer[0].(*mdns.A).A.String() != ip {
				t.Fatal(resp)
			}
		}
	}
	ask("example.test", mdns.RcodeSuccess, "192.0.2.20")
	ask("other.test", mdns.RcodeSuccess, "192.0.2.10")
	c = m.Config()
	c.Servers[1].Enabled = false
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	ask("example.test", mdns.RcodeServerFailure, "")
	c = m.Config()
	c.Servers[1].Enabled = true
	c.RuleDNSExcluded = map[string][]string{"r": {"one", "two"}}
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	ask("example.test", mdns.RcodeServerFailure, "")
	if oneHits.Load() != 1 || twoHits.Load() != 1 {
		t.Fatal(oneHits.Load(), twoHits.Load())
	}
	c = m.Config()
	c.Servers = append(c.Servers, Server{Name: "new", Protocol: "Do53", Address: two, Enabled: true})
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	ask("example.test", mdns.RcodeSuccess, "192.0.2.20")
	if oneHits.Load() != 1 || twoHits.Load() != 2 {
		t.Fatal("new upstream or exclusion failed")
	}
}
func TestRuleDNSLegacyMigration(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	c := m.Config()
	c.Servers = []Server{{Name: "one", Protocol: "Do53", Address: "127.0.0.1:53", Enabled: true}, {Name: "two", Protocol: "Do53", Address: "127.0.0.1:54", Enabled: false}}
	c.RuleDNS = map[string][]string{"r": {"one"}, "inherit": {}}
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	c = m.Config()
	if len(c.RuleDNS) != 0 || len(c.RuleDNSExcluded["r"]) != 1 || c.RuleDNSExcluded["r"][0] != "two" || len(c.RuleDNSExcluded["inherit"]) != 0 {
		t.Fatal(c.RuleDNS, c.RuleDNSExcluded)
	}
}

func TestDefaultRuleDNSExclusions(t *testing.T) {
	var oneHits, twoHits atomic.Int32
	one := startFakeDNSUpstream(t, "192.0.2.10", &oneHits)
	two := startFakeDNSUpstream(t, "192.0.2.20", &twoHits)
	path := t.TempDir() + "/dns.json"
	m := New(path)
	c := m.Config()
	c.Enabled = true
	c.AutoProvider = false
	c.Port = freeDNSPort(t)
	c.Servers = []Server{{Name: "one", Protocol: "Do53", Address: one, Enabled: true}, {Name: "two", Protocol: "Do53", Address: two, Enabled: true}}
	c.DefaultProvider = "one"
	c.DefaultRuleDNSExcluded = []string{"one"}
	c.DomainGroups = []DomainGroup{{Name: "special", Domains: []string{"group.test"}, Servers: []string{"one"}}}
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	m = New(path)
	routing := compiler.RoutingConfig{Enabled: true, DefaultAction: "profile", DefaultProfileID: "foreign", Rules: []compiler.RoutingRule{{ID: "direct", Enabled: true, MatchType: "domain", Values: []string{"domain:direct.test"}}}}
	m.SetRoutingConfig(routing)
	if e := m.Start(); e != nil {
		t.Fatal(e)
	}
	defer m.Stop()
	ask := func(host string, rcode int, ip string) {
		t.Helper()
		q := new(mdns.Msg)
		q.SetQuestion(mdns.Fqdn(host), mdns.TypeA)
		resp, _, e := (&mdns.Client{Timeout: 3 * time.Second}).Exchange(q, net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)))
		if e != nil || resp.Rcode != rcode {
			t.Fatal(resp, e)
		}
		if ip != "" && (len(resp.Answer) != 1 || resp.Answer[0].(*mdns.A).A.String() != ip) {
			t.Fatal(resp)
		}
	}
	ask("foreign.test", mdns.RcodeSuccess, "192.0.2.20")
	ask("direct.test", mdns.RcodeSuccess, "192.0.2.10")
	ask("group.test", mdns.RcodeSuccess, "192.0.2.10")
	routing.DefaultProfileID = "russia"
	m.SetRoutingConfig(routing)
	ask("foreign.test", mdns.RcodeSuccess, "192.0.2.20")
	c = m.Config()
	c.DefaultRuleDNSExcluded = []string{"one", "two"}
	if e := m.Save(c); e != nil {
		t.Fatal(e)
	}
	ask("foreign.test", mdns.RcodeServerFailure, "")
	if oneHits.Load() != 2 || twoHits.Load() != 2 {
		t.Fatal(oneHits.Load(), twoHits.Load())
	}
	routing.Enabled = false
	m.SetRoutingConfig(routing)
	ask("foreign.test", mdns.RcodeSuccess, "192.0.2.10")
	routing.Enabled = true
	routing.Rules[0].Values = []string{"geosite:missing"}
	m.SetRoutingConfig(routing)
	ask("foreign.test", mdns.RcodeSuccess, "192.0.2.10")
}
