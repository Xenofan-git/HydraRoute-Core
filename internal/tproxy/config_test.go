package tproxy

import (
	"strings"
	"testing"
)

func TestDisabledNoMutationPlan(t *testing.T) {
	got, err := Rules(Config{}, false)
	if err != nil || got != "" {
		t.Fatalf("%q %v", got, err)
	}
}
func TestScopedRules(t *testing.T) {
	c := Config{Enabled: true, Interface: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1"}
	s, e := Rules(c, false)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{`iifname "eth0" ip saddr 192.168.1.0/24 ip saddr != 192.168.1.1`, `tproxy ip to 127.0.0.1:17993`, Mark, "fib daddr type local return", "ip daddr @local4 return", "meta nfproto ipv6 counter drop", "counter drop", Owner} {
		if !strings.Contains(s, v) {
			t.Fatal(v, s)
		}
	}
	for _, v := range []string{"mui_fusion_tproxy_v1", "flush ruleset", "0x40000000"} {
		if strings.Contains(s, v) {
			t.Fatal(v)
		}
	}
}
func TestInvalidScope(t *testing.T) {
	for _, c := range []Config{
		{Enabled: true, Interface: "tailscale0", Subnet: "192.168.1.0/24"},
		{Enabled: true, Interface: "eth0\n", Subnet: "192.168.1.0/24", Gateway: "192.168.2.1"},
		{Enabled: true, Interface: "eth0;bad", Subnet: "192.168.1.0/24"},
		{Enabled: true, Interface: "eth0", Subnet: "192.168.1.5/24"},
		{Enabled: true, Interface: "eth0", Subnet: "10.0.0.0/7"},
		{Enabled: true, Interface: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.255"},
	} {
		if _, e := Rules(c, false); e == nil {
			t.Fatalf("invalid scope accepted: %+v", c)
		}
	}
}
