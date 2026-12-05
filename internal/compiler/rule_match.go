package compiler

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// RuleMatchValues is shared by the compiler and domain-only consumers.
// ext: is a GeoSite reference; ext-ip: is an independent GeoIP reference.
func RuleMatchValues(rule RoutingRule) (domains, ips []string, err error) {
	if _, err := NormalizeDestinationPorts(rule.DestinationPorts); err != nil {
		return nil, nil, err
	}
	if _, err := NormalizeDestinationPorts(rule.SourcePorts); err != nil {
		return nil, nil, fmt.Errorf("source ports: %w", err)
	}
	if _, err := NormalizeSourceIPs(rule.SourceIPs); err != nil {
		return nil, nil, err
	}
	if rule.Network != "" && rule.Network != "tcp" && rule.Network != "udp" {
		return nil, nil, fmt.Errorf("network must be empty, tcp or udp")
	}
	if err := ValidateRuleProtocols(rule); err != nil {
		return nil, nil, err
	}
	if rule.MatchType == "transport" {
		if len(rule.Values) != 0 || !rule.HasTransportConditions() || (rule.MatchOperator != "" && rule.MatchOperator != "or") {
			return nil, nil, fmt.Errorf("transport rule requires connection conditions, no destination domain/IP values or AND")
		}
		return nil, nil, nil
	}
	if rule.MatchType != "domain" && rule.MatchType != "ip" && rule.MatchType != "mixed" {
		return nil, nil, fmt.Errorf("match_type must be domain, ip, mixed or transport")
	}
	if len(rule.Values) == 0 || len(rule.Values) > 512 {
		return nil, nil, fmt.Errorf("provide 1-512 match values")
	}
	switch rule.MatchOperator {
	case "", "or":
	case "and":
		if rule.MatchType != "mixed" {
			return nil, nil, fmt.Errorf("AND requires a mixed domain/IP rule")
		}
	default:
		return nil, nil, fmt.Errorf("match_operator must be or or and")
	}
	seen := make(map[string]bool, len(rule.Values))
	for _, raw := range rule.Values {
		v := strings.TrimSpace(raw)
		if seen[v] {
			return nil, nil, fmt.Errorf("duplicate match value %q", v)
		}
		seen[v] = true
		kind := rule.MatchType
		if kind == "mixed" {
			kind = matchValueKind(v)
		}
		if err := validateMatchValue(kind, v); err != nil {
			return nil, nil, err
		}
		if kind == "domain" {
			domains = append(domains, v)
		} else {
			ips = append(ips, v)
		}
	}
	if rule.MatchOperator == "and" && (len(domains) == 0 || len(ips) == 0) {
		return nil, nil, fmt.Errorf("AND requires at least one domain and one IP condition")
	}
	return domains, ips, nil
}

// HasTransportConditions indicates conditions that cannot be evaluated from a DNS name.
func (r RoutingRule) HasTransportConditions() bool {
	return strings.TrimSpace(r.DestinationPorts) != "" || r.Network != "" || len(r.SourceIPs) > 0 || strings.TrimSpace(r.SourcePorts) != "" || len(r.Protocols) > 0
}

// ValidateRuleProtocols limits the exposed protocol set to the supported L7 sniffers.
func ValidateRuleProtocols(rule RoutingRule) error {
	seen := map[string]bool{}
	if len(rule.Protocols) > 3 {
		return fmt.Errorf("at most three L7 protocols")
	}
	for _, p := range rule.Protocols {
		if p != "http" && p != "tls" && p != "quic" {
			return fmt.Errorf("unsupported L7 protocol %q", p)
		}
		if seen[p] {
			return fmt.Errorf("duplicate L7 protocol %q", p)
		}
		seen[p] = true
		if (rule.Network == "tcp" && p == "quic") || (rule.Network == "udp" && p != "quic") {
			return fmt.Errorf("L7 protocol %s is incompatible with network %s", p, rule.Network)
		}
	}
	return nil
}

// ValidateRoutingL7 prevents active protocol matches from depending on disabled sniffing.
// Dormant rules and independent profile listeners retain their previous behavior.
func ValidateRoutingL7(cfg *RoutingConfig, settings L7SniffingConfig) error {
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	for _, r := range cfg.Rules {
		if !r.AppliesToShared() || len(r.Protocols) == 0 {
			continue
		}
		if err := ValidateRuleProtocols(r); err != nil {
			return fmt.Errorf("rule %s: %w", r.ID, err)
		}
		for _, p := range r.Protocols {
			enabled := settings.Enabled && ((p == "http" && settings.HTTP) || (p == "tls" && settings.TLS) || (p == "quic" && settings.QUIC))
			if !enabled {
				return fmt.Errorf("rule %s requires L7 sniffing for %s; enable it in Hydra L7 settings", r.ID, p)
			}
		}
	}
	return nil
}

// NormalizeSourceIPs validates literal IPv4/IPv6 addresses and CIDRs.
// No DNS resolution is performed; addresses refer to the incoming connection.
func NormalizeSourceIPs(values []string) ([]string, error) {
	if len(values) > 128 {
		return nil, fmt.Errorf("at most 128 source IP entries")
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if len(v) > 128 {
			return nil, fmt.Errorf("source IP too long")
		}
		if p, err := netip.ParsePrefix(v); err == nil {
			v = p.Masked().String()
		} else if a, err := netip.ParseAddr(v); err == nil && a.Zone() == "" {
			v = a.String()
		} else {
			return nil, fmt.Errorf("invalid source IP or CIDR %q", v)
		}
		if !seen[v] {
			out = append(out, v)
			seen[v] = true
		}
	}
	return out, nil
}

// NormalizeDestinationPorts validates a bounded comma-separated list of ports/ranges.
func NormalizeDestinationPorts(raw string) (string, error) {
	if len(raw) > 2048 {
		return "", fmt.Errorf("destination ports too long")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	items := strings.Split(raw, ",")
	if len(items) > 128 {
		return "", fmt.Errorf("at most 128 destination port entries")
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		ends := strings.Split(strings.TrimSpace(item), "-")
		if len(ends) > 2 {
			return "", fmt.Errorf("invalid destination port range")
		}
		nums := make([]int, len(ends))
		for i, part := range ends {
			part = strings.TrimSpace(part)
			for _, ch := range part {
				if ch < '0' || ch > '9' {
					return "", fmt.Errorf("invalid destination port")
				}
			}
			n, err := strconv.Atoi(part)
			if err != nil || n < 1 || n > 65535 {
				return "", fmt.Errorf("destination ports must be 1-65535")
			}
			nums[i] = n
		}
		if len(nums) == 2 {
			if nums[0] > nums[1] {
				return "", fmt.Errorf("reversed destination port range")
			}
			out = append(out, strconv.Itoa(nums[0])+"-"+strconv.Itoa(nums[1]))
		} else {
			out = append(out, strconv.Itoa(nums[0]))
		}
	}
	return strings.Join(out, ","), nil
}

// NativeRuleEntries compiles a logical rule into ordered native field matches.
// Empty/or preserves the legacy union, while and uses Xray's native conjunction.
func NativeRuleEntries(rule RoutingRule, inbound string) ([]map[string]any, error) {
	domains, ips, err := RuleMatchValues(rule)
	if err != nil {
		return nil, err
	}
	ports, _ := NormalizeDestinationPorts(rule.DestinationPorts)
	sourcePorts, _ := NormalizeDestinationPorts(rule.SourcePorts)
	sourceIPs, _ := NormalizeSourceIPs(rule.SourceIPs)
	entry := func(tag string) map[string]any {
		e := map[string]any{"type": "field", "inboundTag": []string{inbound}, "ruleTag": tag}
		if ports != "" {
			e["port"] = ports
		}
		if rule.Network != "" {
			e["network"] = rule.Network
		}
		if len(sourceIPs) > 0 {
			e["source"] = sourceIPs
		}
		if sourcePorts != "" {
			e["sourcePort"] = sourcePorts
		}
		if len(rule.Protocols) > 0 {
			e["protocol"] = append([]string(nil), rule.Protocols...)
		}
		return e
	}
	if rule.MatchType == "transport" {
		return []map[string]any{entry(rule.Name)}, nil
	}
	if rule.MatchOperator == "and" {
		e := entry(rule.ID + ":and")
		e["domain"], e["ip"] = domains, ips
		return []map[string]any{e}, nil
	}
	var entries []map[string]any
	for _, part := range []struct {
		field  string
		values []string
	}{{"domain", domains}, {"ip", ips}} {
		if len(part.values) == 0 {
			continue
		}
		tag := rule.Name
		if rule.MatchType == "mixed" {
			tag = rule.ID + ":" + part.field
		}
		e := entry(tag)
		e[part.field] = part.values
		entries = append(entries, e)
	}
	return entries, nil
}

// DomainMatchValues projects the domain portion for domain-only consumers.
// It assumes the saved rule has already passed compiler validation.
func DomainMatchValues(rule RoutingRule) []string {
	if rule.MatchType == "domain" {
		return rule.Values
	}
	if rule.MatchType != "mixed" {
		return nil
	}
	values := make([]string, 0, len(rule.Values))
	for _, v := range rule.Values {
		if matchValueKind(strings.TrimSpace(v)) == "domain" {
			values = append(values, v)
		}
	}
	return values
}
func matchValueKind(v string) string {
	switch {
	case strings.HasPrefix(v, "domain:"), strings.HasPrefix(v, "full:"), strings.HasPrefix(v, "keyword:"), strings.HasPrefix(v, "regexp:"), strings.HasPrefix(v, "geosite:"), strings.HasPrefix(v, "ext:"):
		return "domain"
	default:
		return "ip"
	}
}
