package compiler

import "encoding/json"

// Profile is an independent proxy interface. Empty Picked means automatic mode:
// every supported pool member not listed in Excluded is eligible.
type Profile struct {
	ID                string    `json:"id"`
	Enabled           bool      `json:"enabled"`
	Listen            string    `json:"listen,omitempty"`
	Port              uint16    `json:"port"`
	Strategy          string    `json:"strategy"`
	OutboundInterface string    `json:"outbound_interface,omitempty"`
	MuxEnabled        bool      `json:"mux_enabled,omitempty"`
	DPIBypass         DPIBypass `json:"dpi_bypass,omitempty"`
	Nodes             []Node    `json:"nodes"`
	Picked            []string  `json:"picked,omitempty"`
	Excluded          []string  `json:"excluded,omitempty"`
	ManualSelection   bool      `json:"manual_selection,omitempty"`
	// FallbackKey is resolved internally from this profile runtime state.
	// It must never be accepted from an external compile request.
	FallbackKey string `json:"-"`
}

// Node contains a stable identity and a validated Xray outbound object.
// Outbound is supplied by a future protocol parser; it is never used as identity.
type Node struct {
	Key      string          `json:"key"`
	Outbound json.RawMessage `json:"outbound"`
}

// RoutingConfig optionally adds a dedicated shared SOCKS5 inbound. Its traffic
// is routed only by Rules and the explicit default action. Profile inbounds
// remain independently bound to their own balancers.
type DPIBypass struct {
	NoiseTraffic         bool `json:"noise_traffic,omitempty"`
	TLSFragmentation     bool `json:"tls_fragmentation,omitempty"`
	RandomTLSFingerprint bool `json:"random_tls_fingerprint,omitempty"`
}

type RoutingConfig struct {
	// Empty selects the automatic strategy. Explicit modes apply globally.
	DomainStrategy   string        `json:"domain_strategy,omitempty"`
	Enabled          bool          `json:"enabled"`
	Listen           string        `json:"listen,omitempty"`
	Port             uint16        `json:"port"`
	DefaultAction    string        `json:"default_action"`
	DefaultProfileID string        `json:"default_profile_id,omitempty"`
	Rules            []RoutingRule `json:"rules,omitempty"`
}

// RoutingRule is evaluated in slice order; the first matching rule wins.
// MatchType is domain, ip, mixed, or transport (no destination values). MatchOperator defaults to OR; AND requires both domain/IP groups. Additional connection conditions further constrain every branch.
type RoutingRule struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	MatchType     string `json:"match_type"`
	MatchOperator string `json:"match_operator,omitempty"`
	// SharedDisabled excludes this rule from the common inbound only. The zero value preserves old configurations.
	SharedDisabled   bool     `json:"shared_disabled,omitempty"`
	DestinationPorts string   `json:"destination_ports,omitempty"`
	SourceIPs        []string `json:"source_ips,omitempty"`
	SourcePorts      string   `json:"source_ports,omitempty"`
	Network          string   `json:"network,omitempty"`
	Protocols        []string `json:"protocols,omitempty"`
	Values           []string `json:"values"`
	Action           string   `json:"action"`
	ProfileID        string   `json:"profile_id,omitempty"`
}

// AppliesToShared reports whether the rule participates in the common SOCKS5 table.
func (r RoutingRule) AppliesToShared() bool { return r.Enabled && !r.SharedDisabled }

// DNSConfig connects only the managed HydraRoute Xray process to the local
// Core DNS service. It never changes the host resolver configuration.
type L7SniffingConfig struct {
	Enabled bool `json:"enabled"`
	HTTP    bool `json:"http"`
	TLS     bool `json:"tls"`
	QUIC    bool `json:"quic"`
}

type DNSConfig struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen"`
	Port    uint16 `json:"port"`
}

type CompileRequest struct {
	TransparentProxy                bool             `json:"-"` // native controller only; public compile inputs cannot enable interception
	Profiles                        []Profile        `json:"profiles"`
	Routing                         *RoutingConfig   `json:"routing,omitempty"`
	DNS                             *DNSConfig       `json:"dns,omitempty"`
	L7Sniffing                      L7SniffingConfig `json:"l7_sniffing,omitempty"`
	ObservatoryProbeIntervalSeconds int              `json:"observatory_probe_interval_seconds,omitempty"`
}
