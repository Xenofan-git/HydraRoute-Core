package compiler

import (
	"reflect"
	"testing"
)

func TestMixedRuleUnionKeepsOrderAndScope(t *testing.T) {
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{
		{ID: "first", Name: "First", Enabled: true, MatchType: "domain", Values: []string{"full:first.example"}, Action: "block"},
		{ID: "union", Name: "Mixed", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.com", "geoip:private", "geosite:example", "192.0.2.0/24", "2001:db8::/32"}, Action: "direct"},
		{ID: "last", Name: "Last", Enabled: true, MatchType: "ip", Values: []string{"192.0.2.1"}, Action: "block"},
		{ID: "off", Name: "Disabled", Enabled: false, MatchType: "mixed", Values: []string{"domain:disabled.example", "192.0.2.2"}, Action: "direct"},
	}}}
	b, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	cfg := decode(t, b)
	route := cfg["routing"].(map[string]any)
	rules := route["rules"].([]any)
	if len(rules) != 7 {
		t.Fatalf("unexpected rule count %d", len(rules))
	}
	tags := []string{"First", "union:domain", "union:ip", "Last", "shared-default"}
	for i, want := range tags {
		r := rules[i+2].(map[string]any)
		if r["ruleTag"] != want || !reflect.DeepEqual(r["inboundTag"], []any{"hr_shared_in"}) {
			t.Fatalf("rule %d: %#v", i, r)
		}
	}
	d := rules[3].(map[string]any)
	ip := rules[4].(map[string]any)
	if d["ip"] != nil || ip["domain"] != nil || d["outboundTag"] != "direct" || ip["outboundTag"] != "direct" {
		t.Fatal("union not separated")
	}
	if !reflect.DeepEqual(d["domain"], []any{"domain:example.com", "geosite:example"}) || !reflect.DeepEqual(ip["ip"], []any{"geoip:private", "192.0.2.0/24", "2001:db8::/32"}) {
		t.Fatal("values lost")
	}
	for _, v := range []string{"192.0.2.999", "ext:../bad.dat:tag", "domain:", "bogus:value", "domain:example.com"} {
		bad := req.Routing.Rules[1]
		bad.Values = append(append([]string(nil), bad.Values...), v)
		if _, _, err := RuleMatchValues(bad); err == nil {
			t.Fatalf("accepted invalid %q", v)
		}
	}
}

func TestRoutingDomainStrategyModes(t *testing.T) {
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{{ID: "ip", Name: "IP", Enabled: true, MatchType: "ip", Values: []string{"192.0.2.0/24"}, Action: "direct"}}}}
	for _, tc := range []struct{ mode, want string }{{"", "IPOnDemand"}, {"AsIs", "AsIs"}, {"IPOnDemand", "IPOnDemand"}, {"IPIfNonMatch", "IPIfNonMatch"}} {
		req.Routing.DomainStrategy = tc.mode
		data, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		if got := decode(t, data)["routing"].(map[string]any)["domainStrategy"]; got != tc.want {
			t.Fatalf("%s: %v", tc.mode, got)
		}
	}
	req.Routing.DomainStrategy = "invalid"
	if _, err := Compile(req); err == nil {
		t.Fatal("invalid mode accepted")
	}
	req.Routing.Enabled = false
	if _, err := Compile(req); err == nil {
		t.Fatal("invalid dormant mode accepted")
	}
}

func TestAutomaticRoutingStrategy(t *testing.T) {
	domain := RoutingRule{ID: "domain", Name: "Domain", Enabled: true, MatchType: "domain", Values: []string{"geosite:example"}, Action: "direct"}
	ip := RoutingRule{ID: "ip", Name: "IP", Enabled: true, MatchType: "ip", Values: []string{"geoip:private"}, Action: "direct"}
	mixedDomain := RoutingRule{ID: "mixed", Name: "Mixed", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.com", "geosite:example"}, Action: "direct"}
	mixedIP := mixedDomain
	mixedIP.Values = append(append([]string{}, mixedDomain.Values...), "2001:db8::/32")
	disabled := ip
	disabled.Enabled = false
	for _, tc := range []struct {
		name    string
		rules   []RoutingRule
		enabled bool
		want    string
	}{
		{"empty", nil, true, "AsIs"},
		{"domain", []RoutingRule{domain}, true, "AsIs"},
		{"disabled-ip", []RoutingRule{domain, disabled}, true, "AsIs"},
		{"geoip", []RoutingRule{domain, ip}, true, "IPOnDemand"},
		{"mixed-domain", []RoutingRule{mixedDomain}, true, "AsIs"},
		{"mixed-ip", []RoutingRule{mixedIP}, true, "IPOnDemand"},
		{"disabled-routing", []RoutingRule{ip}, false, "AsIs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: tc.enabled, Port: 23100, DefaultAction: "block", Rules: tc.rules}}
			data, err := Compile(req)
			if err != nil {
				t.Fatal(err)
			}
			if got := decode(t, data)["routing"].(map[string]any)["domainStrategy"]; got != tc.want {
				t.Fatalf("got %v want %s", got, tc.want)
			}
		})
	}
}

func TestNativeRoutingConjunction(t *testing.T) {
	rule := RoutingRule{ID: "combined", Name: "Combined", Enabled: true, MatchType: "mixed", MatchOperator: "and", Values: []string{"domain:example.test", "geoip:private", "192.0.2.0/24"}, Action: "direct"}
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{rule, {ID: "later", Name: "Later", Enabled: true, MatchType: "domain", Values: []string{"full:other.test"}, Action: "block"}}}}
	raw, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	routing := decode(t, raw)["routing"].(map[string]any)
	if routing["domainStrategy"] != "IPOnDemand" {
		t.Fatal(routing)
	}
	rules := routing["rules"].([]any)
	if len(rules) != 5 {
		t.Fatalf("wrong count %d", len(rules))
	}
	e := rules[2].(map[string]any)
	if e["ruleTag"] != "combined:and" || e["outboundTag"] != "direct" || !reflect.DeepEqual(e["domain"], []any{"domain:example.test"}) || !reflect.DeepEqual(e["ip"], []any{"geoip:private", "192.0.2.0/24"}) || rules[3].(map[string]any)["ruleTag"] != "Later" {
		t.Fatalf("%#v", rules)
	}
	for _, mode := range []string{"", "or"} {
		req.Routing.Rules[0].MatchOperator = mode
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		if len(decode(t, raw)["routing"].(map[string]any)["rules"].([]any)) != 6 {
			t.Fatal("legacy union changed")
		}
	}
	for _, bad := range []RoutingRule{{MatchType: "mixed", MatchOperator: "and", Values: []string{"domain:example.test"}}, {MatchType: "ip", MatchOperator: "and", Values: []string{"192.0.2.1"}}, {MatchType: "mixed", MatchOperator: "xor", Values: rule.Values}} {
		if _, _, err := RuleMatchValues(bad); err == nil {
			t.Fatal("invalid operator accepted", bad)
		}
	}
}

func TestSharedSOCKSParticipation(t *testing.T) {
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{
		{ID: "ip", Name: "IP", Enabled: true, MatchType: "ip", Values: []string{"192.0.2.0/24"}, Action: "profile", ProfileID: "test"},
		{ID: "domain", Name: "Domain", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test"}, Action: "direct"},
	}}}
	before, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	old := decode(t, before)
	req.Routing.Rules[0].SharedDisabled = true
	after, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	next := decode(t, after)
	for _, key := range []string{"inbounds", "outbounds", "observatory"} {
		if !reflect.DeepEqual(old[key], next[key]) {
			t.Fatalf("changed %s", key)
		}
	}
	a, b := old["routing"].(map[string]any), next["routing"].(map[string]any)
	if a["domainStrategy"] != "IPOnDemand" || b["domainStrategy"] != "AsIs" {
		t.Fatal(a, b)
	}
	if !reflect.DeepEqual(a["balancers"], b["balancers"]) {
		t.Fatal("balancers changed")
	}
	oldRules, newRules := a["rules"].([]any), b["rules"].([]any)
	if len(oldRules) != 5 || len(newRules) != 4 || !reflect.DeepEqual(append(append([]any{}, oldRules[:2]...), oldRules[3:]...), newRules) {
		t.Fatal(oldRules, newRules)
	}
	req.Routing.Rules[0].SharedDisabled = false
	restored, err := Compile(req)
	if err != nil || !reflect.DeepEqual(before, restored) {
		t.Fatal("re-enable changed config", err)
	}
}

func TestTransportRuleCompilation(t *testing.T) {
	rule := RoutingRule{ID: "both", Name: "Both", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.test", "192.0.2.0/24"}, DestinationPorts: "80, 443, 8000 - 8100", Network: "tcp", Action: "direct"}
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{rule}}}
	for _, op := range []string{"", "and"} {
		req.Routing.Rules[0].MatchOperator = op
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		r := decode(t, raw)["routing"].(map[string]any)
		entries := r["rules"].([]any)
		count := 2
		if op == "and" {
			count = 1
		}
		if len(entries) != count+3 || r["domainStrategy"] != "IPOnDemand" {
			t.Fatal(entries, r)
		}
		for _, item := range entries[2 : 2+count] {
			e := item.(map[string]any)
			if e["port"] != "80,443,8000-8100" || e["network"] != "tcp" || e["outboundTag"] != "direct" {
				t.Fatal(e)
			}
			if op == "and" && (e["domain"] == nil || e["ip"] == nil) {
				t.Fatal(e)
			}
		}
		for _, item := range append(append([]any{}, entries[:2]...), entries[2+count:]...) {
			e := item.(map[string]any)
			if e["port"] != nil || e["network"] != nil {
				t.Fatal("leaked transport constraints", e)
			}
		}
	}
	for _, tr := range []RoutingRule{
		{ID: "ports", Name: "Ports", Enabled: true, MatchType: "transport", DestinationPorts: "53", Action: "block"},
		{ID: "udp", Name: "UDP", Enabled: true, MatchType: "transport", Network: "udp", Action: "direct"},
	} {
		req.Routing.Rules = []RoutingRule{tr}
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		r := decode(t, raw)["routing"].(map[string]any)
		e := r["rules"].([]any)[2].(map[string]any)
		if r["domainStrategy"] != "AsIs" || e["domain"] != nil || e["ip"] != nil || e["outboundTag"] != tr.Action {
			t.Fatal(r)
		}
		if tr.Network != "" && e["network"] != tr.Network {
			t.Fatal(e)
		}
		if tr.DestinationPorts != "" && e["port"] != tr.DestinationPorts {
			t.Fatal(e)
		}
	}
}
func TestDestinationPortValidation(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{{"", ""}, {"  ", ""}, {"001, 65535, 80 - 90", "1,65535,80-90"}, {"53", "53"}} {
		got, err := NormalizeDestinationPorts(tc.raw)
		if err != nil || got != tc.want {
			t.Fatal(tc, got, err)
		}
	}
	for _, raw := range []string{"0", "65536", "90-80", "80,,443", "80,", "-1", "1-2-3", "+80", "0x50", "80.5", "8 0", "*"} {
		if _, err := NormalizeDestinationPorts(raw); err == nil {
			t.Fatal("invalid port accepted", raw)
		}
	}
	for _, r := range []RoutingRule{
		{MatchType: "transport"},
		{MatchType: "transport", DestinationPorts: " "},
		{MatchType: "transport", Network: "http"},
		{MatchType: "transport", Network: "udp", MatchOperator: "and"},
		{MatchType: "transport", Network: "udp", Values: []string{"domain:example.test"}},
		{MatchType: "domain", Network: "udp"},
	} {
		if _, _, err := RuleMatchValues(r); err == nil {
			t.Fatal("invalid rule accepted", r)
		}
	}
}

func TestSourceConditionsCompilation(t *testing.T) {
	rule := RoutingRule{ID: "source", Name: "Source", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.test", "192.0.2.0/24"}, SourceIPs: []string{"127.0.0.1", "198.51.100.24/24", "2001:db8::1/32"}, SourcePorts: "1024, 3000 - 4000", Network: "tcp", DestinationPorts: "443", Action: "direct"}
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{rule}}}
	for _, op := range []string{"", "and"} {
		req.Routing.Rules[0].MatchOperator = op
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		r := decode(t, raw)["routing"].(map[string]any)
		entries := r["rules"].([]any)
		n := 2
		if op == "and" {
			n = 1
		}
		if len(entries) != n+3 {
			t.Fatal(entries)
		}
		for _, item := range entries[2 : 2+n] {
			e := item.(map[string]any)
			if !reflect.DeepEqual(e["source"], []any{"127.0.0.1", "198.51.100.0/24", "2001:db8::/32"}) || e["sourcePort"] != "1024,3000-4000" || e["network"] != "tcp" || e["port"] != "443" {
				t.Fatal(e)
			}
		}
		for _, item := range append(append([]any{}, entries[:2]...), entries[2+n:]...) {
			e := item.(map[string]any)
			if e["source"] != nil || e["sourcePort"] != nil {
				t.Fatal("source conditions leaked", e)
			}
		}
	}
	for _, source := range []RoutingRule{{ID: "ip", Name: "IP", Enabled: true, MatchType: "transport", SourceIPs: []string{"127.0.0.1"}, Action: "direct"}, {ID: "port", Name: "Port", Enabled: true, MatchType: "transport", SourcePorts: "1024-65535", Action: "block"}} {
		req.Routing.Rules = []RoutingRule{source}
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		r := decode(t, raw)["routing"].(map[string]any)
		e := r["rules"].([]any)[2].(map[string]any)
		if r["domainStrategy"] != "AsIs" || e["domain"] != nil || e["ip"] != nil {
			t.Fatal(r)
		}
		if len(source.SourceIPs) > 0 && !reflect.DeepEqual(e["source"], []any{"127.0.0.1"}) {
			t.Fatal(e)
		}
		if source.SourcePorts != "" && e["sourcePort"] != source.SourcePorts {
			t.Fatal(e)
		}
	}
}
func TestSourceConditionsValidation(t *testing.T) {
	got, err := NormalizeSourceIPs([]string{" 127.0.0.1 ", "198.51.100.2/24", "198.51.100.0/24", "2001:0db8:0:0::1", "::/0"})
	if err != nil || !reflect.DeepEqual(got, []string{"127.0.0.1", "198.51.100.0/24", "2001:db8::1", "::/0"}) {
		t.Fatal(got, err)
	}
	for _, v := range []string{"", "example.test", "geoip:private", "127.0.0.256", "127.1", "127.0.0.1/33", "2001:db8::/129", "fe80::1%eth0", "[::1]", "192.0.2.1/", "192.0.2.1:80"} {
		if _, err := NormalizeSourceIPs([]string{v}); err == nil {
			t.Fatal("invalid source accepted", v)
		}
	}
	for _, r := range []RoutingRule{{MatchType: "transport", SourceIPs: []string{""}}, {MatchType: "transport", SourcePorts: "65536"}, {MatchType: "transport", SourcePorts: " "}, {MatchType: "transport", SourceIPs: []string{"127.0.0.1"}, MatchOperator: "and"}} {
		if _, _, err := RuleMatchValues(r); err == nil {
			t.Fatal("invalid rule accepted", r)
		}
	}
}

func TestL7RoutingConditions(t *testing.T) {
	rule := RoutingRule{ID: "l7", Name: "L7", Enabled: true, MatchType: "mixed", Values: []string{"domain:example.test", "192.0.2.0/24"}, Protocols: []string{"http", "tls"}, Network: "tcp", DestinationPorts: "443", Action: "direct"}
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{rule}}, L7Sniffing: L7SniffingConfig{Enabled: true, HTTP: true, TLS: true, QUIC: true}}
	for _, op := range []string{"", "and"} {
		req.Routing.Rules[0].MatchOperator = op
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		r := decode(t, raw)["routing"].(map[string]any)
		entries := r["rules"].([]any)
		n := 2
		if op == "and" {
			n = 1
		}
		if len(entries) != n+3 {
			t.Fatal(entries)
		}
		for _, item := range entries[2 : 2+n] {
			e := item.(map[string]any)
			if !reflect.DeepEqual(e["protocol"], []any{"http", "tls"}) || e["network"] != "tcp" || e["port"] != "443" {
				t.Fatal(e)
			}
		}
		for _, item := range append(append([]any{}, entries[:2]...), entries[2+n:]...) {
			if item.(map[string]any)["protocol"] != nil {
				t.Fatal("protocol leaked", item)
			}
		}
	}
	req.Routing.Rules = []RoutingRule{{ID: "quic", Name: "QUIC", Enabled: true, MatchType: "transport", Protocols: []string{"quic"}, Network: "udp", Action: "block"}}
	raw, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	r := decode(t, raw)["routing"].(map[string]any)
	e := r["rules"].([]any)[2].(map[string]any)
	if r["domainStrategy"] != "AsIs" || !reflect.DeepEqual(e["protocol"], []any{"quic"}) || e["network"] != "udp" || e["domain"] != nil {
		t.Fatal(r)
	}
	req.L7Sniffing.QUIC = false
	if _, err := Compile(req); err == nil {
		t.Fatal("missing QUIC sniffing accepted")
	}
	req.Routing.Rules[0].SharedDisabled = true
	if _, err := Compile(req); err != nil {
		t.Fatal("dormant rule rejected", err)
	}
	req.Routing.Rules[0].SharedDisabled = false
	req.Routing.Rules[0].Enabled = false
	if _, err := Compile(req); err != nil {
		t.Fatal("disabled rule rejected", err)
	}
}
func TestL7RuleValidation(t *testing.T) {
	for _, r := range []RoutingRule{
		{MatchType: "transport", Protocols: []string{"unknown"}},
		{MatchType: "transport", Protocols: []string{"http", "http"}},
		{MatchType: "transport", Protocols: []string{"quic"}, Network: "tcp"},
		{MatchType: "transport", Protocols: []string{"tls"}, Network: "udp"},
	} {
		if _, _, err := RuleMatchValues(r); err == nil {
			t.Fatal("invalid protocol accepted", r)
		}
	}
	for _, r := range []RoutingRule{
		{MatchType: "transport", Protocols: []string{"http", "tls", "quic"}},
		{MatchType: "transport", Protocols: []string{"http", "tls"}, Network: "tcp"},
	} {
		if _, _, err := RuleMatchValues(r); err != nil {
			t.Fatal(r, err)
		}
	}
}

func TestSharedDefaultTargetOnlyChangesFinalRule(t *testing.T) {
	req := CompileRequest{Profiles: []Profile{{ID: "test", Enabled: true, Port: 23101, Nodes: []Node{node("test", "vless")}}}, Routing: &RoutingConfig{Enabled: true, Port: 23100, DefaultAction: "block", Rules: []RoutingRule{{ID: "first", Name: "First", Enabled: true, MatchType: "domain", Values: []string{"domain:example.test"}, Action: "direct"}}}}
	raw, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	base := decode(t, raw)
	baseRules := base["routing"].(map[string]any)["rules"].([]any)
	for _, tc := range []struct{ action, profile, field, target string }{{"direct", "", "outboundTag", "direct"}, {"block", "", "outboundTag", "block"}, {"profile", "test", "balancerTag", "hr_bal_test"}} {
		req.Routing.DefaultAction, req.Routing.DefaultProfileID = tc.action, tc.profile
		raw, err := Compile(req)
		if err != nil {
			t.Fatal(err)
		}
		got := decode(t, raw)
		rules := got["routing"].(map[string]any)["rules"].([]any)
		if !reflect.DeepEqual(baseRules[:len(baseRules)-1], rules[:len(rules)-1]) || !reflect.DeepEqual(base["inbounds"], got["inbounds"]) || !reflect.DeepEqual(base["outbounds"], got["outbounds"]) {
			t.Fatal("non-default configuration changed")
		}
		want := map[string]any{"type": "field", "inboundTag": []any{"hr_shared_in"}, "ruleTag": "shared-default", tc.field: tc.target}
		if !reflect.DeepEqual(rules[len(rules)-1], want) {
			t.Fatal(rules)
		}
	}
	req.Routing.Rules = nil
	raw, err = Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	rules := decode(t, raw)["routing"].(map[string]any)["rules"].([]any)
	if len(rules) != 3 || rules[len(rules)-1].(map[string]any)["ruleTag"] != "shared-default" {
		t.Fatal(rules)
	}
	req.Routing.Enabled = false
	raw, err = Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	rules = decode(t, raw)["routing"].(map[string]any)["rules"].([]any)
	if len(rules) != 2 {
		t.Fatal(rules)
	}
}
