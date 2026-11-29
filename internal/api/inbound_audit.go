package api

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"strings"

	"hydraroute.local/core/internal/compiler"
)

// Inspect only prepared configuration metadata. Never return node settings,
// credentials, or claim that a listener is actually accepting connections.
type inboundAudit struct {
	State            string `json:"state"`
	SharedPresent    bool   `json:"shared_present"`
	ProfilePorts     int    `json:"profile_ports"`
	VerifiedProfiles int    `json:"verified_profiles"`
}

func auditPreparedInbounds(cfg compiler.RoutingConfig, data []byte) inboundAudit {
	result := inboundAudit{State: "not_prepared"}
	if len(data) == 0 {
		return result
	}
	var doc struct {
		Inbounds []struct {
			Tag, Listen, Protocol string
			Port                  uint16
		} `json:"inbounds"`
		Routing struct {
			Rules     []map[string]any       `json:"rules"`
			Balancers []struct{ Tag string } `json:"balancers"`
		} `json:"routing"`
	}
	if json.Unmarshal(data, &doc) != nil {
		result.State = "unavailable"
		return result
	}
	good := true
	tags := map[string]bool{}
	ports := map[uint16]bool{}
	balancers := map[string]int{}
	for _, b := range doc.Routing.Balancers {
		balancers[b.Tag]++
	}
	for _, in := range doc.Inbounds {
		if in.Tag != "hr_shared_in" && !strings.HasPrefix(in.Tag, "hr_in_") {
			continue
		}
		ip, err := netip.ParseAddr(in.Listen)
		valid := in.Protocol == "socks" && err == nil && ip.IsLoopback() && in.Port >= 1024 && !tags[in.Tag] && !ports[in.Port]
		tags[in.Tag] = true
		ports[in.Port] = true
		if in.Tag == "hr_shared_in" {
			result.SharedPresent = true
			listen := cfg.Listen
			if listen == "" {
				listen = "127.0.0.1"
			}
			if !valid || !cfg.Enabled || in.Listen != listen || in.Port != cfg.Port {
				good = false
			}
			continue
		}
		result.ProfilePorts++
		target := "hr_bal_" + strings.TrimPrefix(in.Tag, "hr_in_")
		expected := map[string]any{"type": "field", "inboundTag": []any{in.Tag}, "balancerTag": target}
		count := 0
		// A managed profile port must have exactly its independent binding.
		for _, rule := range doc.Routing.Rules {
			members, _ := rule["inboundTag"].([]any)
			for _, tag := range members {
				if tag == in.Tag {
					count++
					if !reflect.DeepEqual(rule, expected) {
						valid = false
					}
					break
				}
			}
		}
		if valid && count == 1 && balancers[target] == 1 {
			result.VerifiedProfiles++
		} else {
			good = false
		}
	}
	if cfg.Enabled != result.SharedPresent {
		good = false
	}
	// Detect references to missing managed inbounds and balancers.
	for _, rule := range doc.Routing.Rules {
		members, _ := rule["inboundTag"].([]any)
		for _, v := range members {
			tag, ok := v.(string)
			if ok && (tag == "hr_shared_in" || strings.HasPrefix(tag, "hr_in_")) {
				if !tags[tag] {
					good = false
				}
				if b, ok := rule["balancerTag"].(string); ok && balancers[b] != 1 {
					good = false
				}
			}
		}
	}
	if good {
		result.State = "consistent"
	} else {
		result.State = "mismatch"
	}
	return result
}
