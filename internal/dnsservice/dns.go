package dnsservice

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	mdns "github.com/miekg/dns"
	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/geodata"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Server struct {
	Name      string `json:"name"`
	Protocol  string `json:"protocol"`
	Address   string `json:"address"`
	Interface string `json:"interface,omitempty"`
	Enabled   bool   `json:"enabled"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Features  string `json:"features,omitempty"`
}
type Host struct {
	Domain  string `json:"domain"`
	Address string `json:"address"`
}
type Blocklist struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Entries int    `json:"entries"`
	Enabled bool   `json:"enabled"`
}
type Rule struct {
	Domain string `json:"domain"`
	Action string `json:"action"`
}
type DomainGroup struct {
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
	Source  string   `json:"source,omitempty"`
	Servers []string `json:"servers,omitempty"`
}
type Config struct {
	DomainGroups           []DomainGroup       `json:"domain_groups,omitempty"`
	RuleDNS                map[string][]string `json:"rule_dns,omitempty"`
	RuleDNSExcluded        map[string][]string `json:"rule_dns_excluded,omitempty"`
	DefaultRuleDNSExcluded []string            `json:"default_rule_dns_excluded,omitempty"`
	StatisticsEnabled      bool                `json:"statistics_enabled"`
	StatisticsLogEnabled   bool                `json:"statistics_log_enabled"`
	StatisticsLimit        int                 `json:"statistics_limit"`
	Enabled                bool                `json:"enabled"`
	Listen                 string              `json:"listen"`
	Port                   int                 `json:"port"`
	AutoProvider           bool                `json:"auto_provider"`
	ProviderID             string              `json:"provider_id"`
	ProviderName           string              `json:"provider_name"`
	ProviderServers        []string            `json:"provider_servers"`
	DefaultProvider        string              `json:"default_provider"`
	Servers                []Server            `json:"servers"`
	Hosts                  []Host              `json:"hosts"`
	Blocklists             []Blocklist         `json:"blocklists"`
	Rules                  []Rule              `json:"rules"`
	BlockingEnabled        bool                `json:"blocking_enabled"`
	BlocklistInitialized   bool                `json:"blocklist_initialized"`
}
type Stats struct {
	MemoryMB     float64 `json:"memory_mb"`
	Total        uint64  `json:"total"`
	Blocked      uint64  `json:"blocked"`
	Success      uint64  `json:"success"`
	Errors       uint64  `json:"errors"`
	AvgLatencyMS int64   `json:"avg_latency_ms"`
	Provider     string  `json:"provider"`
}
type Manager struct {
	mu                  sync.RWMutex
	path                string
	cfg                 Config
	udp, tcp            *mdns.Server
	serveDone           chan struct{}
	generation          uint64
	running             bool
	statistics          statisticsState
	hosts               map[string]net.IP
	blocklistBlocked    map[string]struct{}
	blocklistAllowed    map[string]struct{}
	smartDNSForwardAddr string
	routingRules        []compiler.RoutingRule
	routingEnabled      bool
	routingGeo          map[string]*geodata.DomainIndex
	routingGeoMissing   int
	routingGeoLimited   int
	routingGeoExcluded  int
	client              *http.Client
}

func DefaultConfig() Config {
	return Config{Listen: "127.0.0.1", Port: 5353, AutoProvider: true, Hosts: []Host{{Domain: "awgm-dnscheck.test", Address: "192.168.1.1"}}, Servers: []Server{{Name: "Yandex DNS · Basic", Protocol: "DoH", Address: "https://common.dot.dns.yandex.net/dns-query", Enabled: true}, {Name: "AdGuard DNS · Default", Protocol: "DoH", Address: "https://dns.adguard-dns.com/dns-query", Enabled: true}, {Name: "Cloudflare · 1.1.1.1", Protocol: "DoH", Address: "https://cloudflare-dns.com/dns-query", Enabled: true}, {Name: "Quad9 · Standard", Protocol: "DoH", Address: "https://dns.quad9.net/dns-query", Enabled: true}}}
}
func New(path string) *Manager {
	m := &Manager{path: path, client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("DoH redirect must remain HTTPS")
		}
		if len(via) >= 5 {
			return fmt.Errorf("too many DoH redirects")
		}
		return nil
	}}, hosts: map[string]net.IP{}, blocklistBlocked: map[string]struct{}{}, blocklistAllowed: map[string]struct{}{}}
	m.cfg = DefaultConfig()
	m.statistics.configure(m.cfg)
	_ = m.Load()
	return m
}
func (m *Manager) Load() error {
	b, e := os.ReadFile(m.path)
	if os.IsNotExist(e) {
		return m.Save(m.cfg)
	}
	if e != nil {
		return e
	}
	var c Config
	if e = json.Unmarshal(b, &c); e != nil {
		return e
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1"
	}
	if c.Port == 0 {
		c.Port = 5353
	}
	migrateRuleDNS(&c)
	m.mu.Lock()
	m.cfg = c
	m.statistics.configure(c)
	m.hosts = map[string]net.IP{}
	for _, h := range c.Hosts {
		if ip := net.ParseIP(h.Address); ip != nil {
			m.hosts[strings.ToLower(strings.TrimSuffix(h.Domain, "."))] = ip
		}
	}
	m.mu.Unlock()
	return nil
}

// Old nonempty allowlists are converted to exclusions against the saved
// server catalog. New servers inherit the default allowed state.
func migrateRuleDNS(c *Config) {
	if len(c.RuleDNS) == 0 {
		return
	}
	if c.RuleDNSExcluded == nil {
		c.RuleDNSExcluded = map[string][]string{}
	}
	for id, names := range c.RuleDNS {
		if _, exists := c.RuleDNSExcluded[id]; exists || len(names) == 0 {
			continue
		}
		allowed := map[string]bool{}
		for _, n := range names {
			allowed[n] = true
		}
		for _, server := range c.Servers {
			if !allowed[server.Name] {
				c.RuleDNSExcluded[id] = append(c.RuleDNSExcluded[id], server.Name)
			}
		}
	}
	c.RuleDNS = nil
}
func excludedRuleCandidates(c Config, id string) ([]Server, bool) {
	return excludedDNSCandidates(c, c.RuleDNSExcluded[id])
}
func excludedDNSCandidates(c Config, names []string) ([]Server, bool) {
	if len(names) == 0 {
		return nil, false
	}
	excluded := map[string]bool{}
	for _, n := range names {
		excluded[n] = true
	}
	var result []Server
	for _, server := range c.Servers {
		if server.Enabled && !excluded[server.Name] {
			result = append(result, server)
		}
	}
	for i, s := range result {
		if s.Name == c.DefaultProvider && i > 0 {
			copy(result[1:i+1], result[:i])
			result[0] = s
			break
		}
	}
	return result, true
}
func (m *Manager) Config() Config { m.mu.RLock(); defer m.mu.RUnlock(); return m.cfg }
func (m *Manager) Save(c Config) error {
	if c.StatisticsLimit < 0 || c.StatisticsLimit > 5000 {
		return fmt.Errorf("DNS statistics limit must be 0-5000")
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1"
	}
	if c.Port < 1024 || c.Port > 65535 {
		return fmt.Errorf("DNS port must be 1024-65535")
	}
	ip := net.ParseIP(c.Listen)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("DNS listener must be loopback; LAN exposure is not enabled")
	}
	for _, s := range c.Servers {
		p := strings.ToUpper(s.Protocol)
		if p != "DO53" && p != "DOT" && p != "DOH" {
			return fmt.Errorf("unsupported DNS protocol %q", s.Protocol)
		}
		if s.Address == "" || strings.ContainsAny(s.Address, " \t\r\n") {
			return fmt.Errorf("DNS server %q has no valid address", s.Name)
		}
		if p == "DOH" {
			u, err := url.Parse(s.Address)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
				return fmt.Errorf("DNS server %q must use a valid HTTPS DoH URL", s.Name)
			}
		}
	}
	for _, group := range c.DomainGroups {
		if strings.TrimSpace(group.Name) == "" {
			return fmt.Errorf("DNS domain group must have a name")
		}
		for _, domain := range group.Domains {
			if strings.TrimSpace(domain) == "" {
				return fmt.Errorf("DNS domain group %q has an empty entry", group.Name)
			}
		}
		for _, name := range group.Servers {
			found := false
			for _, server := range c.Servers {
				if server.Name == name {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("unknown DNS server %q in group %q", name, group.Name)
			}
		}
	}
	for _, names := range c.RuleDNS {
		for _, name := range names {
			found := false
			for _, server := range c.Servers {
				if server.Name == name {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("unknown rule DNS server %q", name)
			}
		}
	}
	for _, names := range c.RuleDNSExcluded {
		for _, name := range names {
			found := false
			for _, server := range c.Servers {
				if server.Name == name {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("unknown excluded rule DNS server %q", name)
			}
		}
	}
	for _, name := range c.DefaultRuleDNSExcluded {
		found := false
		for _, server := range c.Servers {
			if server.Name == name {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown excluded default rule DNS server %q", name)
		}
	}
	migrateRuleDNS(&c)
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(m.path), 0700); e != nil {
		return e
	}
	tmp, e := os.CreateTemp(filepath.Dir(m.path), ".dns-*")
	if e != nil {
		return e
	}
	n := tmp.Name()
	defer os.Remove(n)
	if e = tmp.Chmod(0600); e != nil {
		tmp.Close()
		return e
	}
	if _, e = tmp.Write(append(b, '\n')); e != nil {
		tmp.Close()
		return e
	}
	if e = tmp.Sync(); e != nil {
		tmp.Close()
		return e
	}
	if e = tmp.Close(); e != nil {
		return e
	}
	if e = os.Rename(n, m.path); e != nil {
		return e
	}
	m.mu.Lock()
	m.cfg = c
	m.statistics.configure(c)
	m.hosts = map[string]net.IP{}
	for _, h := range c.Hosts {
		if ip := net.ParseIP(h.Address); ip != nil {
			m.hosts[strings.ToLower(strings.TrimSuffix(h.Domain, "."))] = ip
		}
	}
	m.mu.Unlock()
	return nil
}
func (m *Manager) Status() map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return map[string]any{"running": m.running, "listen": m.cfg.Listen, "port": m.cfg.Port, "provider_name": m.cfg.ProviderName, "provider_servers": m.cfg.ProviderServers, "routing_geo_categories": len(m.routingGeo), "routing_geo_missing": m.routingGeoMissing, "routing_geo_limited": m.routingGeoLimited, "routing_geo_excluded": m.routingGeoExcluded}
}
func (m *Manager) Start() error {
	m.mu.Lock()
	if m.running || m.udp != nil || m.tcp != nil {
		m.mu.Unlock()
		return fmt.Errorf("DNS service already running or shutting down")
	}
	addr := net.JoinHostPort(m.cfg.Listen, fmt.Sprint(m.cfg.Port))
	mux := mdns.NewServeMux()
	mux.HandleFunc(".", m.handle)
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("DNS UDP listener: %w", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = pc.Close()
		m.mu.Unlock()
		return fmt.Errorf("DNS TCP listener: %w", err)
	}
	u := &mdns.Server{PacketConn: pc, Handler: mux}
	t := &mdns.Server{Listener: ln, Handler: mux}
	m.generation++
	generation := m.generation
	done := make(chan struct{})
	m.udp, m.tcp, m.serveDone = u, t, done
	m.running = true

	var wg sync.WaitGroup
	wg.Add(2)
	startErr := make(chan error, 2)
	launch := func(server *mdns.Server, peer *mdns.Server) {
		ready := make(chan struct{})
		var readyOnce sync.Once
		server.NotifyStartedFunc = func() { readyOnce.Do(func() { close(ready) }) }
		go func() {
			defer wg.Done()
			err := server.ActivateAndServe()
			if err != nil {
				startErr <- err
			}
			readyOnce.Do(func() { close(ready) })
			if err != nil {
				m.stopAfterServeFailure(generation, peer)
			}
		}()
		<-ready
	}
	launch(u, t)
	launch(t, u)
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case err := <-startErr:
		m.mu.Unlock()
		_ = m.Stop()
		return fmt.Errorf("DNS server failed during startup: %w", err)
	default:
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) stopAfterServeFailure(generation uint64, peer *mdns.Server) {
	m.mu.Lock()
	if m.generation == generation {
		m.running = false
	}
	m.mu.Unlock()
	if err := peer.Shutdown(); err != nil {
		if peer.PacketConn != nil {
			_ = peer.PacketConn.Close()
		}
		if peer.Listener != nil {
			_ = peer.Listener.Close()
		}
	}
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	u, t, done := m.udp, m.tcp, m.serveDone
	m.running = false
	m.mu.Unlock()
	var first error
	if u != nil {
		if err := u.Shutdown(); err != nil {
			if u.PacketConn != nil {
				_ = u.PacketConn.Close()
			}
			if !strings.Contains(err.Error(), "server not started") {
				first = err
			}
		}
	}
	if t != nil {
		if err := t.Shutdown(); err != nil {
			if t.Listener != nil {
				_ = t.Listener.Close()
			}
			if !strings.Contains(err.Error(), "server not started") && first == nil {
				first = err
			}
		}
	}
	if done != nil {
		<-done
	}
	m.mu.Lock()
	if m.serveDone == done {
		m.udp, m.tcp, m.serveDone = nil, nil, nil
	}
	m.mu.Unlock()
	return first
}
func (m *Manager) handle(w mdns.ResponseWriter, r *mdns.Msg) {
	start := time.Now()
	epoch, trackStats := m.statistics.begin()
	reply := new(mdns.Msg)
	reply.SetReply(r)
	blocked := false
	for _, q := range r.Question {
		host := strings.TrimSuffix(strings.ToLower(q.Name), ".")
		m.mu.RLock()
		ip := m.hosts[host]
		m.mu.RUnlock()
		if ip != nil {
			if q.Qtype == mdns.TypeA && ip.To4() != nil {
				rr, _ := mdns.NewRR(fmt.Sprintf("%s 60 IN A %s", q.Name, ip.To4()))
				reply.Answer = append(reply.Answer, rr)
				continue
			}
			if q.Qtype == mdns.TypeAAAA && ip.To4() == nil {
				rr, _ := mdns.NewRR(fmt.Sprintf("%s 60 IN AAAA %s", q.Name, ip))
				reply.Answer = append(reply.Answer, rr)
				continue
			}
			if q.Qtype == mdns.TypeA || q.Qtype == mdns.TypeAAAA {
				continue
			}
		}
		if isBlocked, source := m.blockDecision(host, q.Qtype); isBlocked {
			blocked = true
			if source == blockSourceManagedList {
				reply.Ns = append(reply.Ns, blocklistSOA(q.Name))
			} else if q.Qtype == mdns.TypeA {
				rr, _ := mdns.NewRR(q.Name + " 60 IN A 0.0.0.0")
				reply.Answer = append(reply.Answer, rr)
			}
		}
	}
	if !blocked && len(reply.Answer) == 0 {
		if e := m.forward(r, reply); e != nil {
			reply.Rcode = mdns.RcodeServerFailure
		}
	}
	writeErr := w.WriteMsg(reply)
	if trackStats {
		m.statistics.record(epoch, r, reply, blocked, writeErr, time.Since(start))
	}

}
func (m *Manager) SetBlocklistDomains(blocked, allowed []string) {
	blockedSet := make(map[string]struct{}, len(blocked))
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, raw := range blocked {
		if domain := normalizeBlocklistDomain(raw); domain != "" {
			blockedSet[domain] = struct{}{}
		}
	}
	for _, raw := range allowed {
		if domain := normalizeBlocklistDomain(raw); domain != "" {
			allowedSet[domain] = struct{}{}
		}
	}
	m.mu.Lock()
	m.blocklistBlocked = blockedSet
	m.blocklistAllowed = allowedSet
	m.mu.Unlock()
}

func (m *Manager) IsBlockedHost(host string) bool {
	return m.blockedHost(host)
}

func (m *Manager) blockedHost(host string) bool {
	return m.blockedHostForType(host, mdns.TypeA)
}

func blocklistQueryType(qtype uint16) bool {
	switch qtype {
	case mdns.TypeA, mdns.TypeAAAA, mdns.TypeSVCB, mdns.TypeHTTPS:
		return true
	default:
		return false
	}
}

type BlockCheck struct {
	Domain  string `json:"domain"`
	Enabled bool   `json:"enabled"`
	Matched bool   `json:"matched"`
	Blocked bool   `json:"blocked"`
	Source  string `json:"source,omitempty"`
}

type blockSource uint8

const (
	blockSourceNone blockSource = iota
	blockSourceExplicitRule
	blockSourceManagedList
)

func (m *Manager) blockedHostForType(host string, qtype uint16) bool {
	blocked, _ := m.blockDecision(host, qtype)
	return blocked
}

func (m *Manager) blockDecision(host string, qtype uint16) (bool, blockSource) {
	host = normalizeBlocklistDomain(host)
	if host == "" {
		return false, blockSourceNone
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.blockDecisionLocked(host, qtype)
}

func (m *Manager) blockDecisionLocked(host string, qtype uint16) (bool, blockSource) {
	if !m.cfg.BlockingEnabled {
		return false, blockSourceNone
	}
	// Explicit Core rules retain their existing first-match priority and
	// response behavior, independent of the HRDNS blocklist record-type filter.
	for _, rule := range m.cfg.Rules {
		domain := normalizeBlocklistDomain(rule.Domain)
		if domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)) {
			return !strings.EqualFold(rule.Action, "allow"), blockSourceExplicitRule
		}
	}
	if !blocklistQueryType(qtype) {
		return false, blockSourceNone
	}
	// HRDNS evaluates the most-specific matching suffix first. At each
	// candidate suffix an allow entry is checked before a block entry, so an
	// exact allow wins an exact duplicate, but a more-specific block wins over
	// a broader allow (and vice versa for a more-specific allow).
	for candidate := host; candidate != ""; {
		if _, ok := m.blocklistAllowed[candidate]; ok {
			return false, blockSourceManagedList
		}
		if _, ok := m.blocklistBlocked[candidate]; ok {
			return true, blockSourceManagedList
		}
		separator := strings.IndexByte(candidate, '.')
		if separator < 0 {
			break
		}
		candidate = candidate[separator+1:]
	}
	return false, blockSourceNone
}

func (m *Manager) CheckBlock(host string) (BlockCheck, error) {
	host = normalizeBlocklistDomain(host)
	if host == "" {
		return BlockCheck{}, fmt.Errorf("invalid DNS domain")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := BlockCheck{Domain: host, Enabled: m.cfg.BlockingEnabled}
	if !result.Enabled {
		return result, nil
	}
	blocked, source := m.blockDecisionLocked(host, mdns.TypeA)
	result.Blocked = blocked
	result.Matched = source != blockSourceNone
	switch source {
	case blockSourceExplicitRule:
		result.Source = "explicit_rule"
	case blockSourceManagedList:
		result.Source = "blocklist"
	}
	return result, nil
}

// blocklistSOA mirrors the pinned SmartDNS/HRDNS default negative SOA tuple.
func blocklistSOA(name string) *mdns.SOA {
	return &mdns.SOA{
		Hdr:     mdns.RR_Header{Name: mdns.Fqdn(name), Rrtype: mdns.TypeSOA, Class: mdns.ClassINET, Ttl: 30},
		Ns:      "a.gtld-servers.net.",
		Mbox:    "nstld.verisign-grs.com.",
		Serial:  1800,
		Refresh: 1800,
		Retry:   900,
		Expire:  604800,
		Minttl:  86400,
	}
}

func normalizeBlocklistDomain(raw string) string {
	domain := strings.ToLower(strings.TrimSpace(raw))
	domain = strings.TrimPrefix(domain, "*.")
	domain = strings.TrimPrefix(domain, ".")
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || len(domain) > 253 || net.ParseIP(domain) != nil || strings.ContainsAny(domain, "/\\ \t\r\n") {
		return ""
	}
	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, r := range label {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
				return ""
			}
		}
	}
	return domain
}

// SetSmartDNSForwarder makes SmartDNS the exclusive upstream for this
// resolver. Blocklist and explicit-rule decisions are made locally before
// forwarding; a SmartDNS failure must not fall back to unrelated public DNS.
func (m *Manager) SmartDNSForwarder() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.smartDNSForwardAddr
}

func (m *Manager) SetSmartDNSForwarder(address string) error {
	if address != "" {
		host, port, err := net.SplitHostPort(address)
		if err != nil || host != "127.0.0.1" {
			return fmt.Errorf("SmartDNS forwarder must be a 127.0.0.1 host:port")
		}
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return fmt.Errorf("SmartDNS forwarder port must be between 1 and 65535")
		}
	}
	m.mu.Lock()
	m.smartDNSForwardAddr = address
	m.mu.Unlock()
	return nil
}

// SetRoutingRules synchronizes the DNS matcher with the saved routing order.
func (m *Manager) SetRoutingRules(rules []compiler.RoutingRule) {
	m.publishRouting(rules, nil, 0, 0, 0, true)
}
func (m *Manager) publishRouting(rules []compiler.RoutingRule, geo map[string]*geodata.DomainIndex, missing, limited, excluded int, enabled bool) {
	snapshot := make([]compiler.RoutingRule, len(rules))
	for i, rule := range rules {
		snapshot[i] = rule
		snapshot[i].Values = append([]string(nil), rule.Values...)
		snapshot[i].SourceIPs = append([]string(nil), rule.SourceIPs...)
		snapshot[i].Protocols = append([]string(nil), rule.Protocols...)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routingRules = snapshot
	m.routingEnabled = enabled
	m.routingGeo = geo
	m.routingGeoMissing = missing
	m.routingGeoLimited = limited
	m.routingGeoExcluded = excluded
}

// SetRoutingConfig keeps DNS assignments dormant when shared routing is disabled.
func (m *Manager) SetRoutingConfig(cfg compiler.RoutingConfig) {
	m.SetRoutingConfigWithGeoData(cfg, nil)
}

// SetRoutingConfigWithGeoData builds an immutable, bounded index from the
// current local asset. No DNS request reads an asset or calls Xray RoutingService.
func (m *Manager) SetRoutingConfigWithGeoData(cfg compiler.RoutingConfig, data []byte) {
	if !cfg.Enabled {
		m.publishRouting(nil, nil, 0, 0, 0, false)
		return
	}
	seen := map[string]bool{}
	var selectors []string
	for _, rule := range cfg.Rules {
		if !rule.AppliesToShared() {
			continue
		}
		for _, value := range compiler.DomainMatchValues(rule) {
			if !strings.HasPrefix(value, "geosite:") {
				continue
			}
			selector := strings.TrimPrefix(value, "geosite:")
			if seen[selector] {
				continue
			}
			seen[selector] = true
			selectors = append(selectors, selector)
		}
	}
	indexes, missing, limited, excluded := geodata.BuildDomainIndexes(data, selectors, 256, 100000)
	m.publishRouting(cfg.Rules, indexes, missing, limited, excluded, true)
}
func dnsRuleMatches(host string, rule compiler.RoutingRule) bool {
	if !rule.AppliesToShared() {
		return false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, raw := range compiler.DomainMatchValues(rule) {
		raw = strings.ToLower(strings.TrimSpace(raw))
		switch {
		case strings.HasPrefix(raw, "domain:"):
			key := strings.TrimSuffix(strings.TrimPrefix(raw, "domain:"), ".")
			if key != "" && (host == key || strings.HasSuffix(host, "."+key)) {
				return true
			}
		case strings.HasPrefix(raw, "full:"):
			key := strings.TrimSuffix(strings.TrimPrefix(raw, "full:"), ".")
			if key != "" && host == key {
				return true
			}
		case strings.HasPrefix(raw, "keyword:"):
			key := strings.TrimPrefix(raw, "keyword:")
			if key != "" && strings.Contains(host, key) {
				return true
			}
		case !strings.Contains(raw, ":"):
			key := strings.TrimSuffix(raw, ".")
			if key != "" && (host == key || strings.HasSuffix(host, "."+key)) {
				return true
			}
		}
	}
	return false
}
func (m *Manager) ruleUpstreams(req *mdns.Msg, c Config) ([]Server, bool) {
	candidates, matched, _ := m.ruleUpstreamsWithDefault(req, c)
	return candidates, matched
}

// Third result identifies a known fallthrough, not a match with inherited DNS
// or a domain projection that cannot be resolved at DNS time.
func (m *Manager) ruleUpstreamsWithDefault(req *mdns.Msg, c Config) ([]Server, bool, bool) {
	if len(req.Question) == 0 {
		return nil, false, false
	}
	host := strings.TrimSuffix(strings.ToLower(req.Question[0].Name), ".")
	m.mu.RLock()
	rules := m.routingRules
	geo := m.routingGeo
	defaultEligible := m.routingEnabled
	m.mu.RUnlock()
	for _, rule := range rules {
		if !rule.AppliesToShared() {
			continue
		}
		matched := dnsRuleMatches(host, rule)
		if rule.MatchType == "ip" || rule.MatchType == "mixed" {
			_, ips, err := compiler.RuleMatchValues(rule)
			if err != nil || len(ips) > 0 {
				defaultEligible = false
			}
		}
		for _, value := range compiler.DomainMatchValues(rule) {
			if strings.HasPrefix(value, "regexp:") || strings.HasPrefix(value, "ext:") {
				defaultEligible = false
			}
		}
		uncertain := false
		for _, value := range compiler.DomainMatchValues(rule) {
			if !strings.HasPrefix(value, "geosite:") {
				continue
			}
			idx := geo[strings.TrimPrefix(value, "geosite:")]
			if idx == nil {
				uncertain = true
				continue
			}
			if idx.Match(host) {
				matched = true
				break
			}
			if idx.Excluded > 0 {
				uncertain = true
			}
		}
		// DNS has no resolved destination IP at this stage. An earlier
		// AND rule that might match must not select a rule-specific upstream,
		// or allow a lower-priority rule to do so.
		if rule.MatchOperator == "and" || rule.HasTransportConditions() {
			for _, value := range compiler.DomainMatchValues(rule) {
				if strings.HasPrefix(value, "regexp:") || strings.HasPrefix(value, "ext:") {
					uncertain = true
				}
			}
			// A connection-only or IP alternative could match despite no domain match.
			if rule.HasTransportConditions() && rule.MatchOperator != "and" {
				_, ips, err := compiler.RuleMatchValues(rule)
				if err != nil || rule.MatchType == "transport" || len(ips) > 0 {
					uncertain = true
				}
			}
			if matched || uncertain {
				return nil, false, false
			}
			continue
		}
		if !matched {
			// An incomplete earlier GeoSite must not silently select a later
			// rule-specific upstream. Keep the existing general DNS fallback.
			if uncertain {
				return nil, false, false
			}
			continue
		}
		if candidates, restricted := excludedRuleCandidates(c, rule.ID); restricted {
			return candidates, true, false
		}
		names, exists := c.RuleDNS[rule.ID]
		if !exists || len(names) == 0 {
			return nil, false, false
		}
		candidates := make([]Server, 0, len(names))
		for _, name := range names {
			for _, server := range c.Servers {
				if server.Enabled && server.Name == name {
					candidates = append(candidates, server)
					break
				}
			}
		}
		return candidates, true, false
	}
	return nil, false, defaultEligible
}

// domainGroupUpstreams chooses the first matching configured group with explicit
// upstreams. Unassigned groups do not alter default DNS routing.
func domainGroupUpstreams(req *mdns.Msg, c Config) ([]Server, bool) {
	if len(req.Question) == 0 {
		return nil, false
	}
	host := strings.TrimSuffix(strings.ToLower(req.Question[0].Name), ".")
	for _, group := range c.DomainGroups {
		if len(group.Servers) == 0 {
			continue
		}
		matched := false
		for _, raw := range group.Domains {
			domain := strings.ToLower(strings.TrimSpace(raw))
			exact := strings.HasPrefix(domain, "full:")
			domain = strings.TrimPrefix(strings.TrimPrefix(domain, "full:"), "domain:")
			domain = strings.TrimPrefix(domain, "*.")
			domain = strings.TrimSuffix(domain, ".")
			if domain == "" || strings.ContainsAny(domain, "/: ") {
				continue
			}
			if host == domain || (!exact && strings.HasSuffix(host, "."+domain)) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		candidates := make([]Server, 0, len(group.Servers))
		for _, name := range group.Servers {
			for _, server := range c.Servers {
				if server.Name == name && server.Enabled {
					candidates = append(candidates, server)
					break
				}
			}
		}
		return candidates, true
	}
	return nil, false
}

func (m *Manager) forward(req, resp *mdns.Msg) error {
	m.mu.RLock()
	smartDNSForwardAddr := m.smartDNSForwardAddr
	m.mu.RUnlock()
	if smartDNSForwardAddr != "" {
		return m.exchange(req, resp, Server{Name: "HydraRoute SmartDNS", Protocol: "Do53", Address: smartDNSForwardAddr, Enabled: true})
	}
	c := m.Config()
	ruleCandidates, matchedRule, useDefault := m.ruleUpstreamsWithDefault(req, c)
	if matchedRule {
		if len(ruleCandidates) == 0 {
			return fmt.Errorf("no enabled DNS upstream for matched routing rule")
		}
		var last error
		for _, server := range ruleCandidates {
			if err := m.exchange(req, resp, server); err == nil {
				return nil
			} else {
				last = err
			}
		}
		return fmt.Errorf("rule DNS upstreams failed: %w", last)
	}
	groupCandidates, matchedGroup := domainGroupUpstreams(req, c)
	if matchedGroup {
		if len(groupCandidates) == 0 {
			return fmt.Errorf("no enabled DNS upstream for matched domain group")
		}
		var last error
		for _, server := range groupCandidates {
			if err := m.exchange(req, resp, server); err == nil {
				return nil
			} else {
				last = err
			}
		}
		return fmt.Errorf("domain group DNS upstreams failed: %w", last)
	}
	if useDefault {
		if candidates, restricted := excludedDNSCandidates(c, c.DefaultRuleDNSExcluded); restricted {
			if len(candidates) == 0 {
				return fmt.Errorf("no enabled DNS upstream for default routing rule")
			}
			var last error
			for _, server := range candidates {
				if err := m.exchange(req, resp, server); err == nil {
					return nil
				} else {
					last = err
				}
			}
			return fmt.Errorf("default rule DNS upstreams failed: %w", last)
		}
	}
	var candidates []Server
	if c.AutoProvider {
		for _, ip := range DetectProviderDNS() {
			candidates = append(candidates, Server{Name: "DNS активного DHCP", Protocol: "Do53", Address: net.JoinHostPort(ip, "53"), Enabled: true})
		}
	}
	for i := range c.Servers {
		s := c.Servers[i]
		if !s.Enabled {
			continue
		}
		if c.DefaultProvider != "" && !strings.EqualFold(c.DefaultProvider, s.Name) {
			continue
		}
		candidates = append(candidates, s)
	}
	if len(candidates) == 0 && c.DefaultProvider != "" {
		for i := range c.Servers {
			if c.Servers[i].Enabled {
				candidates = append(candidates, c.Servers[i])
			}
		}
	}
	if len(candidates) == 0 {
		return fmt.Errorf("no active DNS upstream")
	}
	var last error
	for _, server := range candidates {
		if err := m.exchange(req, resp, server); err == nil {
			return nil
		} else {
			last = fmt.Errorf("%s: %w", server.Name, err)
		}
	}
	return fmt.Errorf("all DNS upstreams failed: %w", last)
}

func (m *Manager) exchange(req, resp *mdns.Msg, s Server) error {
	q := req.Copy()
	p := strings.ToUpper(s.Protocol)
	if p == "DOH" {
		u, err := url.Parse(s.Address)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("DoH endpoint must be a valid HTTPS URL")
		}
		b, err := q.Pack()
		if err != nil {
			return err
		}
		h, err := http.NewRequest("POST", s.Address, strings.NewReader(string(b)))
		if err != nil {
			return err
		}
		h.Header.Set("Content-Type", "application/dns-message")
		h.Header.Set("Accept", "application/dns-message")
		res, err := m.client.Do(h)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("DoH HTTP %d", res.StatusCode)
		}
		b, err = io.ReadAll(io.LimitReader(res.Body, 65536))
		if err != nil {
			return err
		}
		if err = resp.Unpack(b); err != nil {
			return err
		}
		resp.Id = req.Id
		return nil
	}
	network, port := "udp", "53"
	if p == "DOT" {
		network, port = "tcp-tls", "853"
	}
	address := s.Address
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(address, port)
	}
	cl := &mdns.Client{Net: network, Timeout: 5 * time.Second}
	if p == "DOT" {
		host, _, _ := net.SplitHostPort(address)
		cl.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	}
	a, _, err := cl.Exchange(q, address)
	if err != nil {
		return err
	}
	if p == "DO53" && a.Truncated {
		tcpClient := &mdns.Client{Net: "tcp", Timeout: 5 * time.Second}
		a, _, err = tcpClient.Exchange(q, address)
		if err != nil {
			return fmt.Errorf("DNS TCP retry after truncated UDP response: %w", err)
		}
	}
	*resp = *a
	resp.Id = req.Id
	return nil
}

func parseDHCPDNSServers(output string) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.FieldsFunc(output, func(r rune) bool { return r == '\n' || r == '|' }) {
		line = strings.TrimSpace(line)
		key, value, ok := strings.Cut(line, "=")
		if !ok || !strings.Contains(strings.ToLower(key), "domain_name_servers") {
			continue
		}
		for _, field := range strings.FieldsFunc(value, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t'
		}) {
			ip := net.ParseIP(strings.TrimSpace(field))
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
				continue
			}
			v := ip.String()
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// DetectProviderDNS returns only DNS servers explicitly supplied by DHCP on
// the interface carrying the active IPv4 default route. It intentionally
// does not read resolv.conf: that file can contain manual, VPN, or fallback DNS
// and therefore cannot identify the ISP/DHCP-provided resolver.
func defaultRouteInterfaceFromProc(data string) string {
	bestMetric := uint64(^uint64(0))
	best := ""
	lines := strings.Split(data, "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" {
			continue
		}
		flags, e1 := strconv.ParseUint(f[3], 16, 64)
		metric, e2 := strconv.ParseUint(f[6], 10, 64)
		if e1 != nil || e2 != nil || flags&3 != 3 || f[0] == "lo" {
			continue
		}
		if metric < bestMetric {
			bestMetric, best = metric, f[0]
		}
	}
	return best
}

// DetectProviderDNS returns only DNS servers explicitly supplied by DHCP on
// the interface carrying the active IPv4 default route. It intentionally
// avoids resolv.conf and NetworkManager's merged IP4.DNS field, which can
// contain manual, VPN, or fallback resolvers.
func DetectProviderDNS() []string {
	route, err := exec.Command("/usr/sbin/ip", "-4", "route", "show", "default").Output()
	dev := ""
	if err == nil {
		fields := strings.Fields(string(route))
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "dev" {
				dev = fields[i+1]
				break
			}
		}
	}
	// `ip route` may be unavailable inside a hardened systemd service's
	// sandbox. The kernel route table is read-only and provides the same
	// default-interface selection without changing any network state.
	if dev == "" {
		if b, e := os.ReadFile("/proc/net/route"); e == nil {
			dev = defaultRouteInterfaceFromProc(string(b))
		}
	}
	if dev == "" {
		return nil
	}
	for _, args := range [][]string{
		{"-g", "DHCP4.OPTION", "device", "show", dev},
		{"-g", "DHCP6.OPTION", "device", "show", dev},
	} {
		b, e := exec.Command("/usr/bin/nmcli", args...).CombinedOutput()
		if e != nil {
			continue
		}
		if ips := parseDHCPDNSServers(string(b)); len(ips) > 0 {
			return ips
		}
	}
	return nil
}

func (m *Manager) Detect() map[string]any {
	ips := DetectProviderDNS()
	name := "DNS оператора не определён"
	if len(ips) > 0 {
		name = "DNS получен из DHCP активного подключения"
	}
	return map[string]any{"provider_name": name, "provider_servers": ips}
}
func (m *Manager) Check(domain string) ([]string, error) {
	domain = strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if domain == "" || len(domain) > 253 || strings.ContainsAny(domain, "/\\\r\n \t") {
		return nil, fmt.Errorf("invalid domain")
	}
	var out []string
	var last error
	for _, qtype := range []uint16{mdns.TypeA, mdns.TypeAAAA} {
		q := new(mdns.Msg)
		q.SetQuestion(mdns.Fqdn(domain), qtype)
		resp := new(mdns.Msg)
		if err := m.forward(q, resp); err != nil {
			last = err
			continue
		}
		for _, answer := range resp.Answer {
			if rr, ok := answer.(*mdns.A); ok {
				out = append(out, rr.A.String())
			} else if rr, ok := answer.(*mdns.AAAA); ok {
				out = append(out, rr.AAAA.String())
			}
		}
	}
	if len(out) == 0 && last != nil {
		return nil, last
	}
	return out, nil
}
