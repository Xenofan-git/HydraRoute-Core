package tproxy

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
)

type LANChoice struct {
	Interface string `json:"interface"`
	Subnet    string `json:"subnet"`
	Address   string `json:"address"`
	Gateway   string `json:"gateway,omitempty"`
}

// DiscoverLANs offers only assigned, currently up, unambiguous private IPv4
// network interfaces. The privileged helper repeats these checks at apply time.
func DiscoverLANs() []LANChoice {
	result := []LANChoice{}
	ifaces, e := net.Interfaces()
	if e != nil {
		return result
	}
	gateways := defaultGateways()
	for _, iface := range ifaces {
		if !validInterface(iface.Name) || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, e := iface.Addrs()
		if e != nil {
			continue
		}
		for _, raw := range addrs {
			p, e := netip.ParsePrefix(raw.String())
			if e != nil || !p.Addr().Is4() {
				continue
			}
			cfg := Config{Enabled: true, Interface: iface.Name, Subnet: p.Masked().String()}
			if g := gateways[iface.Name]; g.IsValid() && p.Masked().Contains(g) {
				cfg.Gateway = g.String()
			}
			normalized, e := Normalize(cfg)
			if e != nil {
				continue
			}
			actual, e := LANAddress(normalized, iface, addrs)
			if e != nil || actual != p.Addr() {
				continue
			}
			result = append(result, LANChoice{cfg.Interface, cfg.Subnet, actual.String(), cfg.Gateway})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Interface != result[j].Interface {
			return result[i].Interface < result[j].Interface
		}
		return result[i].Address < result[j].Address
	})
	return result
}
func defaultGateways() map[string]netip.Addr {
	b, e := os.ReadFile("/proc/net/route")
	if e != nil {
		return nil
	}
	values := map[string]netip.Addr{}
	ambiguous := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, e := strconv.ParseUint(f[3], 16, 32)
		if e != nil || flags&3 != 3 {
			continue
		}
		raw, e := strconv.ParseUint(f[2], 16, 32)
		if e != nil || raw == 0 {
			continue
		}
		var a [4]byte
		binary.LittleEndian.PutUint32(a[:], uint32(raw))
		addr := netip.AddrFrom4(a)
		if old, ok := values[f[0]]; ok && old != addr {
			ambiguous[f[0]] = true
		}
		values[f[0]] = addr
	}
	for iface := range ambiguous {
		delete(values, iface)
	}
	return values
}
