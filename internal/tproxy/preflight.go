package tproxy

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
)

// LANAddress validates the exact currently assigned LAN prefix. A saved
// address is not proof of connectivity: an interface may have gone down or
// moved to another router since the user saved the configuration.
func LANAddress(input Config, iface net.Interface, addresses []net.Addr) (netip.Addr, error) {
	c, err := Normalize(input)
	if err != nil {
		return netip.Addr{}, err
	}
	if !c.Enabled {
		return netip.Addr{}, fmt.Errorf("TProxy is disabled")
	}
	if iface.Name != c.Interface || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return netip.Addr{}, fmt.Errorf("LAN interface is not up")
	}
	subnet := netip.MustParsePrefix(c.Subnet)
	var found netip.Addr
	for _, raw := range addresses {
		if raw == nil {
			continue
		}
		p, err := netip.ParsePrefix(raw.String())
		if err != nil || !p.Addr().Is4() || p.Masked() != subnet {
			continue
		}
		if found.IsValid() && found != p.Addr() {
			return netip.Addr{}, fmt.Errorf("ambiguous LAN address")
		}
		found = p.Addr()
	}
	if !found.IsValid() {
		return netip.Addr{}, fmt.Errorf("selected LAN subnet is not assigned to the interface")
	}
	if c.Gateway != "" && found == netip.MustParseAddr(c.Gateway) {
		return netip.Addr{}, fmt.Errorf("upstream gateway cannot be this device")
	}
	return found, nil
}

// CheckFreshNFT parses a complete nft -j list ruleset snapshot before fresh
// activation. Refuse even a different TProxy scope: this deliberately avoids
// assuming that arbitrary third-party rules cannot intersect with our ingress.
// The owner table must also be absent. Recovering a previous owned table is a
// separate operation and must never implicitly replace an unknown table.
func CheckFreshNFT(data []byte) error {
	var doc struct {
		NFT []map[string]json.RawMessage `json:"nftables"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.NFT == nil {
		return fmt.Errorf("cannot verify nftables ownership")
	}
	for _, entry := range doc.NFT {
		if raw, ok := entry["table"]; ok {
			var table struct{ Family, Name string }
			if err := json.Unmarshal(raw, &table); err != nil || table.Name == "" || table.Family == "" {
				return fmt.Errorf("invalid nft table")
			}
			if table.Name == Table || table.Name == "mui_fusion_tproxy_v1" {
				return fmt.Errorf("TProxy table already present: %s", table.Name)
			}
		}
		if raw, ok := entry["rule"]; ok {
			var rule struct {
				Family, Table, Chain string
				Expr                 []any
			}
			if err := json.Unmarshal(raw, &rule); err != nil || rule.Table == "" || rule.Expr == nil {
				return fmt.Errorf("invalid nft rule")
			}
			if rule.Table == Table || rule.Table == "mui_fusion_tproxy_v1" || containsTProxy(rule.Expr) {
				return fmt.Errorf("another interception rule is present: %s", rule.Table)
			}
		}
	}
	return nil
}
func containsTProxy(v any) bool {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if containsTProxy(e) {
				return true
			}
		}
	case map[string]any:
		for k, e := range x {
			if k == "tproxy" || containsTProxy(e) {
				return true
			}
		}
	}
	return false
}
