package api

import (
	"encoding/json"
	"reflect"

	"hydraroute.local/core/internal/compiler"
)

// This audit compares saved shared-inbound rules with the prepared file.
// It does not simulate traffic, resolve categories, or attest live routing.
type routingAudit struct {
	RuleDiagnostics compiler.RuleDiagnostics `json:"rule_diagnostics"`
	State           string                   `json:"state"`
	LogicalRules    int                      `json:"logical_rules"`
	ExpectedEntries int                      `json:"expected_entries"`
	PreparedEntries int                      `json:"prepared_entries"`
	MixedRules      int                      `json:"mixed_rules"`
	Inbounds        inboundAudit             `json:"inbounds"`
}

func auditSharedRules(cfg compiler.RoutingConfig, data []byte) routingAudit {
	result := routingAudit{State: "unavailable", Inbounds: auditPreparedInbounds(cfg, data), RuleDiagnostics: compiler.AnalyzeRoutingRules(cfg)}
	expected := []map[string]any{}
	strategy, err := compiler.EffectiveRoutingDomainStrategy(&cfg)
	if err != nil {
		result.State = "invalid_saved"
		return result
	}
	target := func(entry map[string]any, action, id string) bool {
		switch action {
		case "direct", "block":
			if id != "" {
				return false
			}
			entry["outboundTag"] = action
		case "profile":
			if id == "" {
				return false
			}
			entry["balancerTag"] = "hr_bal_" + id
		default:
			return false
		}
		return true
	}
	if cfg.Enabled {
		for _, rule := range cfg.Rules {
			if !rule.AppliesToShared() {
				continue
			}
			result.LogicalRules++
			if rule.MatchType == "mixed" {
				result.MixedRules++
			}
			entries, err := compiler.NativeRuleEntries(rule, "hr_shared_in")
			if err != nil {
				result.State = "invalid_saved"
				return result
			}
			for _, entry := range entries {
				if !target(entry, rule.Action, rule.ProfileID) {
					result.State = "invalid_saved"
					return result
				}
				expected = append(expected, entry)
			}
		}
		fallback := map[string]any{"type": "field", "inboundTag": []string{"hr_shared_in"}, "ruleTag": "shared-default"}
		if !target(fallback, cfg.DefaultAction, cfg.DefaultProfileID) {
			result.State = "invalid_saved"
			return result
		}
		expected = append(expected, fallback)
	}
	result.ExpectedEntries = len(expected)
	if len(data) == 0 {
		if !cfg.Enabled {
			result.State = "disabled"
		} else {
			result.State = "not_prepared"
		}
		return result
	}
	var doc struct {
		Routing struct {
			Rules          []map[string]any `json:"rules"`
			DomainStrategy string           `json:"domainStrategy"`
		} `json:"routing"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return result
	}
	actual := []map[string]any{}
	for _, r := range doc.Routing.Rules {
		tags, _ := r["inboundTag"].([]any)
		for _, tag := range tags {
			if tag == "hr_shared_in" {
				actual = append(actual, r)
				break
			}
		}
	}
	result.PreparedEntries = len(actual)
	// Normalize Go string slices to JSON arrays before comparing.
	raw, err := json.Marshal(expected)
	if err != nil {
		return result
	}
	var normalized []map[string]any
	if json.Unmarshal(raw, &normalized) != nil {
		return result
	}
	if !reflect.DeepEqual(normalized, actual) || (cfg.Enabled && doc.Routing.DomainStrategy != strategy) {
		result.State = "mismatch"
		return result
	}
	if !cfg.Enabled {
		result.State = "disabled"
	} else {
		result.State = "consistent"
	}
	return result
}

func (s *Server) savedRoutingAudit() routingAudit {
	if s.routingStore == nil {
		return routingAudit{State: "unavailable"}
	}
	if !s.opMu.TryLock() {
		return routingAudit{State: "busy"}
	}
	defer s.opMu.Unlock()
	cfg, _, err := s.routingStore.Load()
	if err != nil {
		return routingAudit{State: "unavailable"}
	}
	data, err := s.supervisor.SnapshotConfig()
	if err != nil {
		return routingAudit{State: "unavailable"}
	}
	return auditSharedRules(cfg, data)
}
