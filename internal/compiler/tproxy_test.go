package compiler

import (
	"encoding/json"
	"strings"
	"testing"

	"hydraroute.local/core/internal/tproxy"
)

func TestTransparentInboundIsOptInAndUsesCommonRules(t *testing.T) {
	r := RoutingConfig{Enabled: true, Port: 1088, DefaultAction: "profile", DefaultProfileID: "foreign", Rules: []RoutingRule{{ID: "ru", Name: "Russia", Enabled: true, MatchType: "domain", Values: []string{"geosite:vk"}, Action: "direct"}, {ID: "disabled", Name: "disabled", Enabled: false, MatchType: "domain", Values: []string{"domain:example.test"}, Action: "block"}}}
	req := CompileRequest{Profiles: []Profile{{ID: "foreign", Enabled: true, Port: 1086, Nodes: []Node{{Key: "fixture", Outbound: json.RawMessage(`{"protocol":"freedom"}`)}}}}, Routing: &r}
	plain, e := Compile(req)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(plain), tproxy.InboundTag) {
		t.Fatal("disabled request contains transparent inbound")
	}
	req.TransparentProxy = true
	data, e := Compile(req)
	if e != nil {
		t.Fatal(e)
	}
	var doc struct {
		Inbounds []map[string]any
		Routing  struct{ Rules []map[string]any }
	}
	if e = json.Unmarshal(data, &doc); e != nil {
		t.Fatal(e)
	}
	var in map[string]any
	for _, candidate := range doc.Inbounds {
		if candidate["tag"] == tproxy.InboundTag {
			in = candidate
		}
	}
	if in == nil || in["protocol"] != "dokodemo-door" || in["port"] != float64(tproxy.Port) || in["listen"] != "127.0.0.1" {
		t.Fatalf("%#v", in)
	}
	if in["settings"].(map[string]any)["followRedirect"] != true || in["settings"].(map[string]any)["network"] != "tcp,udp" {
		t.Fatalf("%#v", in)
	}
	if in["streamSettings"].(map[string]any)["sockopt"].(map[string]any)["tproxy"] != "tproxy" {
		t.Fatal(in)
	}
	if in["sniffing"].(map[string]any)["routeOnly"] != true {
		t.Fatal(in)
	}
	got := []map[string]any{}
	for _, rule := range doc.Routing.Rules {
		for _, tag := range rule["inboundTag"].([]any) {
			if tag == tproxy.InboundTag {
				got = append(got, rule)
			}
		}
	}
	if len(got) != 2 || got[0]["outboundTag"] != "direct" || got[1]["balancerTag"] != "hr_bal_foreign" {
		t.Fatalf("%+v", got)
	}
	req.Routing.Enabled = false
	if _, e = Compile(req); e == nil {
		t.Fatal("TProxy must require common routing")
	}
	req.Routing.Enabled = true
	req.Profiles[0].Port = tproxy.Port
	if _, e = Compile(req); e == nil {
		t.Fatal("transparent port collision accepted")
	}
}
