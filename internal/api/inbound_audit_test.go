package api

import (
	"encoding/json"
	"hydraroute.local/core/internal/compiler"
	"testing"
)

func TestPreparedInboundAudit(t *testing.T) {
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16312, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "test", Name: "Test", Enabled: true, MatchType: "domain", Values: []string{"domain:example.org"}, Action: "profile", ProfileID: "test"}}}
	data, err := compiler.Compile(compiler.CompileRequest{Routing: &cfg, Profiles: []compiler.Profile{{ID: "test", Enabled: true, Port: 16311, Nodes: []compiler.Node{{Key: "test", Outbound: json.RawMessage(`{"protocol":"vless","settings":{}}`)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	got := auditPreparedInbounds(cfg, data)
	if got.State != "consistent" || got.ProfilePorts != 1 || got.VerifiedProfiles != 1 || !got.SharedPresent {
		t.Fatalf("%+v", got)
	}
	for _, change := range []func(map[string]any){
		func(d map[string]any) {
			for _, x := range d["inbounds"].([]any) {
				i := x.(map[string]any)
				if i["tag"] == "hr_shared_in" {
					i["port"] = float64(16311)
				}
			}
		},
		func(d map[string]any) {
			for _, x := range d["routing"].(map[string]any)["rules"].([]any) {
				r := x.(map[string]any)
				if reflectTag(r, "hr_in_test") {
					r["balancerTag"] = "missing"
				}
			}
		},
		func(d map[string]any) { d["routing"].(map[string]any)["balancers"] = []any{} },
	} {
		var doc map[string]any
		if json.Unmarshal(data, &doc) != nil {
			t.Fatal("decode")
		}
		change(doc)
		raw, _ := json.Marshal(doc)
		if a := auditPreparedInbounds(cfg, raw); a.State != "mismatch" {
			t.Fatalf("%+v", a)
		}
	}
}
func reflectTag(r map[string]any, tag string) bool {
	tags, _ := r["inboundTag"].([]any)
	for _, v := range tags {
		if v == tag {
			return true
		}
	}
	return false
}
