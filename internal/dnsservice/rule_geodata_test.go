package dnsservice

import (
	mdns "github.com/miekg/dns"
	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/compiler"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func testGeoSite(host string, partial bool) []byte {
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	item := func(kind uint64, value string) []byte {
		return field(2, append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), kind), field(2, []byte(value))...))
	}
	entry := append(field(1, []byte("TEST")), item(3, host)...)
	if partial {
		entry = append(entry, item(1, "^foo")...)
	}
	return field(1, entry)
}
func TestRuleGeoDataLifecycle(t *testing.T) {
	m := New(t.TempDir() + "/dns.json")
	c := m.Config()
	c.Servers = []Server{{Name: "one", Enabled: true}, {Name: "two", Enabled: true}}
	c.RuleDNS = map[string][]string{"geo": {"one"}, "later": {"two"}}
	cfg := compiler.RoutingConfig{Enabled: true, Rules: []compiler.RoutingRule{
		{ID: "geo", Enabled: true, MatchType: "mixed", Values: []string{"geosite:test", "192.0.2.0/24"}},
		{ID: "later", Enabled: true, MatchType: "domain", Values: []string{"domain:example.org"}},
	}}
	check := func(host, want string) {
		t.Helper()
		q := new(mdns.Msg)
		q.SetQuestion(host+".", mdns.TypeA)
		got, ok := m.ruleUpstreams(q, c)
		if want == "" {
			if ok {
				t.Fatalf("%s: unexpected match %v", host, got)
			}
			return
		}
		if !ok || len(got) != 1 || got[0].Name != want {
			t.Fatalf("%s: %v %v want %s", host, got, ok, want)
		}
	}
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("exact.example.org", false))
	check("exact.example.org", "one")
	check("sub.exact.example.org", "two")
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("new.example.org", false))
	check("exact.example.org", "two")
	check("new.example.org", "one")
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("new.example.org", true))
	check("new.example.org", "one")
	check("exact.example.org", "")
	if m.Status()["routing_geo_excluded"] != 1 {
		t.Fatal("partial category not reported")
	}
	m.SetRoutingConfigWithGeoData(cfg, nil)
	check("new.example.org", "")
	if m.Status()["routing_geo_missing"] != 1 {
		t.Fatal("missing category not reported")
	}
	cfg.Enabled = false
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("new.example.org", false))
	check("new.example.org", "")
	if m.Status()["routing_geo_categories"] != 0 {
		t.Fatal("disabled category retained")
	}
}

func TestRuleGeoDataLoopbackAcceptance(t *testing.T) {
	var first, general, smart atomic.Int32
	a := startFakeDNSUpstream(t, "192.0.2.10", &first)
	b := startFakeDNSUpstream(t, "192.0.2.20", &general)
	d := startFakeDNSUpstream(t, "192.0.2.30", &smart)
	m := New(t.TempDir() + "/dns.json")
	c := m.Config()
	c.Enabled = true
	c.Port = freeDNSPort(t)
	c.AutoProvider = false
	c.Servers = []Server{{Name: "first", Protocol: "Do53", Address: a, Enabled: true}, {Name: "general", Protocol: "Do53", Address: b, Enabled: true}}
	c.DefaultProvider = "general"
	c.RuleDNS = map[string][]string{"geo": {"first"}}
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	cfg := compiler.RoutingConfig{Enabled: true, Rules: []compiler.RoutingRule{{ID: "geo", Enabled: true, MatchType: "mixed", Values: []string{"geosite:test", "192.0.2.0/24"}}}}
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("exact.example.org", false))
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port))
	ask := func(network, host, want string) {
		t.Helper()
		q := new(mdns.Msg)
		q.SetQuestion(mdns.Fqdn(host), mdns.TypeA)
		resp, _, err := (&mdns.Client{Net: network, Timeout: 2 * time.Second}).Exchange(q, addr)
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Answer) != 1 {
			t.Fatalf("%s: %v", host, resp)
		}
		rr, ok := resp.Answer[0].(*mdns.A)
		if !ok || rr.A.String() != want {
			t.Fatalf("%s: got %v want %s", host, resp.Answer, want)
		}
	}
	ask("udp", "exact.example.org", "192.0.2.10")
	ask("tcp", "sub.exact.example.org", "192.0.2.20")
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("new.example.org", false))
	ask("udp", "new.example.org", "192.0.2.10")
	ask("tcp", "exact.example.org", "192.0.2.20")
	m.SetRoutingConfigWithGeoData(cfg, nil)
	ask("udp", "new.example.org", "192.0.2.20")
	m.SetRoutingConfigWithGeoData(cfg, testGeoSite("new.example.org", false))
	if err := m.SetSmartDNSForwarder(d); err != nil {
		t.Fatal(err)
	}
	ask("tcp", "new.example.org", "192.0.2.30")
	if first.Load() != 2 || general.Load() != 3 || smart.Load() != 1 {
		t.Fatalf("hits first=%d general=%d smart=%d", first.Load(), general.Load(), smart.Load())
	}
}
