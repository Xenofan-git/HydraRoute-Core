// Package tproxy contains the bounded native Linux gateway configuration.
// This package deliberately performs no host mutations. The privileged
// controller must first validate ownership, current interfaces and routes.
package tproxy

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

const (
	Port         = 17993
	Table        = "hrcore_tproxy_v1"
	Owner        = "HydraRoute Core TProxy v1"
	RouteTable   = 20436
	RulePriority = 4201
	Mark         = "0x10000000"
	InboundTag   = "hr_tproxy_in"
)

type Config struct {
	Enabled   bool   `json:"enabled"`
	Interface string `json:"interface,omitempty"`
	Subnet    string `json:"subnet,omitempty"`
	Gateway   string `json:"gateway,omitempty"` // optional router IP for shared LAN/WAN
}

var ifacePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)

func validInterface(s string) bool {
	if !ifacePattern.MatchString(s) {
		return false
	}
	for _, prefix := range []string{"lo", "tailscale", "tsmts-", "tun", "tap", "wg", "lalune", "veth", "docker", "csqtt"} {
		if strings.HasPrefix(strings.ToLower(s), prefix) {
			return false
		}
	}
	return true
}
func Normalize(c Config) (Config, error) {
	c.Interface = strings.TrimSpace(c.Interface)
	c.Subnet = strings.TrimSpace(c.Subnet)
	c.Gateway = strings.TrimSpace(c.Gateway)
	if !c.Enabled && c.Interface == "" && c.Subnet == "" && c.Gateway == "" {
		return c, nil
	}
	if !validInterface(c.Interface) {
		return c, fmt.Errorf("invalid LAN network interface")
	}
	subnet, e := netip.ParsePrefix(c.Subnet)
	if e != nil || !subnet.Addr().Is4() || subnet.Bits() < 8 || subnet.Bits() > 30 || subnet != subnet.Masked() || !subnet.Addr().IsPrivate() {
		return c, fmt.Errorf("canonical private IPv4 LAN subnet required")
	}
	// The entire prefix must be private, not merely its first address.
	last := subnet.Addr().As4()
	for i := subnet.Bits(); i < 32; i++ {
		last[i/8] |= 1 << uint(7-i%8)
	}
	if !netip.AddrFrom4(last).IsPrivate() {
		return c, fmt.Errorf("LAN prefix extends outside private IPv4")
	}
	if c.Gateway != "" {
		g, err := netip.ParseAddr(c.Gateway)
		if err != nil || !g.Is4() || !subnet.Contains(g) || g == subnet.Addr() || g == netip.AddrFrom4(last) {
			return c, fmt.Errorf("invalid on-link router address")
		}
		c.Gateway = g.String()
	}
	return c, nil
}

// Rules returns a deterministic nft batch for a single validated LAN,
// excluding administration/private destinations and the upstream router.
// Disabled means no interception rules, even if a previous choice is saved.
// The caller may replace only a table whose ownership was independently
// established; it must never flush other tables or choose unverified routes.
func Rules(input Config, replace bool) (string, error) {
	c, e := Normalize(input)
	if e != nil {
		return "", e
	}
	if !c.Enabled {
		return "", nil
	}
	var b strings.Builder
	if replace {
		fmt.Fprintf(&b, "delete table inet %s\n", Table)
	}
	fmt.Fprintf(&b, "table inet %s {\n comment %q\n", Table, Owner)
	fmt.Fprint(&b, " set local4 { type ipv4_addr; flags interval; elements = { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/4, 240.0.0.0/4 } }\n")
	scope := fmt.Sprintf("iifname %q ip saddr %s", c.Interface, c.Subnet)
	if c.Gateway != "" {
		scope += " ip saddr != " + c.Gateway
	}
	fmt.Fprintf(&b, " chain preroute { type filter hook prerouting priority mangle; policy accept;\n  %s jump intercept\n }\n", scope)
	fmt.Fprintf(&b, " chain intercept {\n  fib daddr type local return\n  ip daddr @local4 return\n  meta l4proto { tcp, udp } tproxy ip to 127.0.0.1:%d meta mark set meta mark | %s counter accept\n }\n", Port, Mark)
	fmt.Fprintf(&b, " chain forward_guard { type filter hook forward priority -5; policy accept;\n  iifname %q meta nfproto ipv6 counter drop\n  %s jump guard4\n }\n", c.Interface, scope)
	fmt.Fprint(&b, " chain guard4 {\n  ip daddr @local4 return\n  counter drop\n }\n}\n")
	return b.String(), nil
}
