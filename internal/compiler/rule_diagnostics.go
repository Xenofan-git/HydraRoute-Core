package compiler

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

// RuleDiagnostic describes a structural relation between ordered logical rules.
// It does not claim that a particular live connection will match.
type RuleDiagnostic struct {
	EarlierID       string   `json:"earlier_id"`
	LaterID         string   `json:"later_id"`
	EarlierPosition int      `json:"earlier_position"`
	LaterPosition   int      `json:"later_position"`
	Kind            string   `json:"kind"`
	DifferentTarget bool     `json:"different_target"`
	CoveredBranches int      `json:"covered_branches"`
	TotalBranches   int      `json:"total_branches"`
	CoveredDomains  int      `json:"covered_domains,omitempty"`
	TotalDomains    int      `json:"total_domains,omitempty"`
	Examples        []string `json:"examples,omitempty"`
}
type RuleDiagnostics struct {
	State         string            `json:"state"`
	CheckedRules  int               `json:"checked_rules"`
	InvalidRules  []string          `json:"invalid_rules,omitempty"`
	Findings      []RuleDiagnostic  `json:"findings"`
	Truncated     bool              `json:"truncated"`
	GeoExpanded   int               `json:"geo_expanded"`
	GeoUnresolved []string          `json:"geo_unresolved,omitempty"`
	GeoReasons    map[string]string `json:"geo_reasons,omitempty"`
}
type diagnosticBranch struct {
	lists    map[string]map[string]bool
	prefixes map[string][]netip.Prefix
	ports    map[string][]diagnosticPortRange
	network  string
}
type diagnosticPortRange struct{ low, high int }
type diagnosticRule struct {
	rule     RoutingRule
	pos      int
	branches []diagnosticBranch
}

func diagnosticPorts(value string) []diagnosticPortRange {
	var ranges []diagnosticPortRange
	for _, v := range strings.Split(value, ",") {
		if v == "" {
			continue
		}
		a, b, ok := strings.Cut(v, "-")
		if !ok {
			b = a
		}
		lo, _ := strconv.Atoi(a)
		hi, _ := strconv.Atoi(b)
		ranges = append(ranges, diagnosticPortRange{lo, hi})
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].low < ranges[j].low })
	merged := make([]diagnosticPortRange, 0, len(ranges))
	for _, r := range ranges {
		n := len(merged)
		if n > 0 && r.low <= merged[n-1].high+1 {
			if r.high > merged[n-1].high {
				merged[n-1].high = r.high
			}
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}
func diagnosticPrefix(v string) (netip.Prefix, bool) {
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(v); err == nil && a.Zone() == "" {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}
func makeDiagnosticBranch(entry map[string]any) diagnosticBranch {
	b := diagnosticBranch{lists: map[string]map[string]bool{}, prefixes: map[string][]netip.Prefix{}, ports: map[string][]diagnosticPortRange{}}
	for _, key := range []string{"domain", "ip", "source", "protocol"} {
		values, _ := entry[key].([]string)
		if len(values) == 0 {
			continue
		}
		set := map[string]bool{}
		for _, v := range values {
			set[v] = true
			if key == "ip" || key == "source" {
				if p, ok := diagnosticPrefix(v); ok {
					b.prefixes[key] = append(b.prefixes[key], p)
				}
			}
		}
		b.lists[key] = set
	}
	for _, key := range []string{"port", "sourcePort"} {
		if value, ok := entry[key].(string); ok {
			b.ports[key] = diagnosticPorts(value)
		}
	}
	b.network, _ = entry["network"].(string)
	return b
}

// domainCoverage only proves literal/suffix relations; opaque GeoSite, regexp
// and keyword predicates can be compared for exact equality only.
func domainCoverage(earlier map[string]bool, value string) bool {
	if earlier[value] {
		return true
	}
	var host string
	if strings.HasPrefix(value, "domain:") {
		host = strings.TrimPrefix(value, "domain:")
	} else if strings.HasPrefix(value, "full:") {
		host = strings.TrimPrefix(value, "full:")
	} else {
		return false
	}
	// Do not assume equivalence of differently normalized names.
	for {
		if earlier["domain:"+host] {
			return true
		}
		_, rest, ok := strings.Cut(host, ".")
		if !ok || rest == "" {
			return false
		}
		host = rest
	}
}
func branchCovers(a, b diagnosticBranch, budget *int) bool {
	if a.network != "" && a.network != b.network {
		return false
	}
	for key, early := range a.lists {
		late := b.lists[key]
		if len(late) == 0 {
			return false
		}
		for v := range late {
			*budget--
			if *budget < 0 {
				return false
			}
			if early[v] {
				continue
			}
			if key == "domain" && domainCoverage(early, v) {
				continue
			}
			if key == "source" || key == "ip" {
				if p, ok := diagnosticPrefix(v); ok {
					found := false
					for _, ep := range a.prefixes[key] {
						*budget--
						if *budget < 0 {
							return false
						}
						if ep.Addr().BitLen() == p.Addr().BitLen() && ep.Bits() <= p.Bits() && ep.Contains(p.Addr()) {
							found = true
							break
						}
					}
					if found {
						continue
					}
				}
			}
			return false
		}
	}
	for key, early := range a.ports {
		late := b.ports[key]
		if len(late) == 0 {
			return false
		}
		i := 0
		for _, r := range late {
			for i < len(early) && early[i].high < r.low {
				i++
			}
			if i == len(early) || early[i].low > r.low || early[i].high < r.high {
				return false
			}
		}
	}
	return true
}

func partialDomainCoverage(a, b diagnosticBranch, budget *int) (int, int, []string) {
	if a.network != "" || b.network != "" || len(a.ports) != 0 || len(b.ports) != 0 || len(a.lists) != 1 || len(b.lists) != 1 {
		return 0, 0, nil
	}
	early, late := a.lists["domain"], b.lists["domain"]
	if len(early) == 0 || len(late) < 2 {
		return 0, 0, nil
	}
	count := 0
	examples := []string{}
	for v := range late {
		*budget--
		if *budget < 0 {
			return 0, 0, nil
		}
		if !strings.HasPrefix(v, "domain:") && !strings.HasPrefix(v, "full:") {
			continue
		}
		if domainCoverage(early, v) {
			count++
			if len(examples) < 8 {
				examples = append(examples, v)
			}
		}
	}
	sort.Strings(examples)
	return count, len(late), examples
}

// AnalyzeRoutingRules checks only the common SOCKS5 table. It reports exact
// or provable condition containment, not arbitrary regex/GeoData intersection.
// A bounded work budget prevents expensive configurations from blocking the UI.
func AnalyzeRoutingRules(cfg RoutingConfig) RuleDiagnostics {
	return AnalyzeRoutingRulesWithGeo(cfg, nil)
}

// AnalyzeRoutingRulesWithGeo accepts complete, locally validated category
// expansions. Missing or unsupported categories remain opaque predicates.
func AnalyzeRoutingRulesWithGeo(cfg RoutingConfig, expansions map[string][]string) RuleDiagnostics {
	report := RuleDiagnostics{State: "checked", Findings: []RuleDiagnostic{}}
	if !cfg.Enabled {
		report.State = "disabled"
		return report
	}
	if len(cfg.Rules) > 256 {
		report.State = "invalid"
		report.InvalidRules = []string{"more than 256 rules"}
		return report
	}
	rules := []diagnosticRule{}
	resolved, unresolved := map[string]bool{}, map[string]bool{}
	expansionBudget := 150000

	for i, r := range cfg.Rules {
		if !r.AppliesToShared() {
			continue
		}
		entries, err := NativeRuleEntries(r, "hr_shared_in")
		if err != nil {
			report.InvalidRules = append(report.InvalidRules, fmt.Sprintf("%d: %s", i+1, r.ID))
			continue
		}
		d := diagnosticRule{rule: r, pos: i + 1}
		for _, entry := range entries {
			for _, key := range []string{"domain", "ip"} {
				values, _ := entry[key].([]string)
				if len(values) == 0 {
					continue
				}
				expanded := []string{}
				for _, v := range values {
					if !strings.HasPrefix(v, "geosite:") && !strings.HasPrefix(v, "geoip:") && !strings.HasPrefix(v, "ext:") && !strings.HasPrefix(v, "ext-ip:") {
						expanded = append(expanded, v)
						continue
					}
					items := expansions[v]
					valid := len(items) > 0 && len(items) <= expansionBudget
					if valid {
						for _, item := range items {
							if validateMatchValue(key, item) != nil || strings.HasPrefix(item, "geoip:") || strings.HasPrefix(item, "geosite:") || strings.HasPrefix(item, "ext:") || strings.HasPrefix(item, "ext-ip:") {
								valid = false
								break
							}
						}
					}
					if !valid {
						unresolved[v] = true
						expanded = append(expanded, v)
						continue
					}
					expansionBudget -= len(items)
					resolved[v] = true
					expanded = append(expanded, items...)
				}
				entry[key] = expanded
			}
			d.branches = append(d.branches, makeDiagnosticBranch(entry))
		}
		rules = append(rules, d)
	}
	for v := range unresolved {
		report.GeoUnresolved = append(report.GeoUnresolved, v)
	}
	sort.Strings(report.GeoUnresolved)
	for v := range resolved {
		if !unresolved[v] {
			report.GeoExpanded++
		}
	}
	report.CheckedRules = len(rules)
	if len(report.InvalidRules) > 0 {
		report.State = "invalid"
	}
	budget := 1000000
	for j, b := range rules {
		for _, a := range rules[:j] {
			covered := 0
			for _, late := range b.branches {
				for _, early := range a.branches {
					if branchCovers(early, late, &budget) {
						covered++
						break
					}
					if budget < 0 {
						report.Truncated = true
						return report
					}
				}
			}
			if covered == 0 {
				if len(a.branches) == 1 && len(b.branches) == 1 {
					n, total, examples := partialDomainCoverage(a.branches[0], b.branches[0], &budget)
					if budget < 0 || len(report.Findings) >= 256 {
						report.Truncated = true
						return report
					}
					if n > 0 {
						report.Findings = append(report.Findings, RuleDiagnostic{EarlierID: a.rule.ID, LaterID: b.rule.ID, EarlierPosition: a.pos, LaterPosition: b.pos, Kind: "partial_domains", DifferentTarget: a.rule.Action != b.rule.Action || a.rule.ProfileID != b.rule.ProfileID, CoveredDomains: n, TotalDomains: total, Examples: examples})
					}
				}
				continue
			}
			kind := "partial_branch"
			if covered == len(b.branches) {
				kind = "shadowed"
			}
			if len(report.Findings) >= 256 {
				report.Truncated = true
				return report
			}
			report.Findings = append(report.Findings, RuleDiagnostic{EarlierID: a.rule.ID, LaterID: b.rule.ID, EarlierPosition: a.pos, LaterPosition: b.pos, Kind: kind, DifferentTarget: a.rule.Action != b.rule.Action || a.rule.ProfileID != b.rule.ProfileID, CoveredBranches: covered, TotalBranches: len(b.branches)})
		}
	}
	return report
}
