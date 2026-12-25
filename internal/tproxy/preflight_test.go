package tproxy

import (
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestLiveLAN(t *testing.T) {
	c := Config{Enabled: true, Interface: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1"}
	iface := net.Interface{Name: "eth0", Flags: net.FlagUp}
	addr := func(s string) net.Addr {
		ip, p, e := net.ParseCIDR(s)
		if e != nil {
			t.Fatal(e)
		}
		p.IP = ip
		return p
	}
	got, e := LANAddress(c, iface, []net.Addr{addr("192.168.1.250/24")})
	if e != nil || got != netip.MustParseAddr("192.168.1.250") {
		t.Fatal(got, e)
	}
	for _, a := range [][]net.Addr{{addr("192.168.2.250/24")}, {addr("192.168.1.250/25")}, {addr("192.168.1.1/24")}, {addr("192.168.1.250/24"), addr("192.168.1.251/24")}, nil} {
		if _, e := LANAddress(c, iface, a); e == nil {
			t.Fatal("unexpected LAN", a)
		}
	}
	iface.Flags = 0
	if _, e := LANAddress(c, iface, []net.Addr{addr("192.168.1.250/24")}); e == nil {
		t.Fatal("down accepted")
	}
}
func TestFreshNFTFailClosed(t *testing.T) {
	for _, s := range []string{
		`{"nftables":[]}`,
		`{"nftables":[{"metainfo":{"version":"1"}},{"table":{"family":"inet","name":"filter"}},{"rule":{"family":"inet","table":"filter","chain":"input","expr":[{"counter":null},{"accept":null}]}}]}`,
	} {
		if e := CheckFreshNFT([]byte(s)); e != nil {
			t.Fatal(s, e)
		}
	}
	for _, s := range []string{
		`{}`, `not json`, `{"nftables":[{"table":{"family":"inet","name":"mui_fusion_tproxy_v1"}}]}`,
		`{"nftables":[{"table":{"family":"inet","name":"hrcore_tproxy_v1","comment":"HydraRoute Core TProxy v1"}}]}`,
		`{"nftables":[{"rule":{"family":"inet","table":"other","chain":"preroute","expr":[{"tproxy":{"family":"ip","port":9999}}]}}]}`,
		`{"nftables":[{"rule":{"family":"inet","table":"other","chain":"preroute"}}]}`,
	} {
		if e := CheckFreshNFT([]byte(s)); e == nil {
			t.Fatal("unsafe fresh activation", strings.TrimSpace(s))
		}
	}
}
