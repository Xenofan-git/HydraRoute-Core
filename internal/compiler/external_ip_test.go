package compiler

import (
	"reflect"
	"testing"
)

func TestExternalIPAndSiteIndependent(t *testing.T) {
	r := RoutingRule{ID: "test", Name: "Test", Enabled: true, MatchType: "mixed", Values: []string{"ext-ip:custom-ip.dat:same", "ext:custom-site.dat:same"}, Action: "direct"}
	d, i, e := RuleMatchValues(r)
	if e != nil || !reflect.DeepEqual(d, []string{"ext:custom-site.dat:same"}) || !reflect.DeepEqual(i, []string{"ext-ip:custom-ip.dat:same"}) {
		t.Fatalf("%v %v %v", d, i, e)
	}
	entries, e := NativeRuleEntries(r, "test")
	if e != nil || len(entries) != 2 || !reflect.DeepEqual(entries[1]["ip"], i) {
		t.Fatalf("%v %v", entries, e)
	}
	r.MatchOperator = "and"
	entries, e = NativeRuleEntries(r, "test")
	if e != nil || len(entries) != 1 || !reflect.DeepEqual(entries[0]["ip"], i) {
		t.Fatalf("%v %v", entries, e)
	}
	r.Values[0] = "ext-ip:../bad.dat:same"
	if _, _, e = RuleMatchValues(r); e == nil {
		t.Fatal("path accepted")
	}
}
