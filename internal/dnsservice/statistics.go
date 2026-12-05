package dnsservice

import (
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"time"

	mdns "github.com/miekg/dns"
)

const defaultStatisticsLimit = 1000

type DNSQueryRecord struct {
	Time      time.Time `json:"time"`
	Domain    string    `json:"domain"`
	Type      string    `json:"type"`
	Result    string    `json:"result"`
	RCode     string    `json:"rcode"`
	LatencyMS int64     `json:"latency_ms"`
}
type DNSDomainCount struct {
	Domain string `json:"domain"`
	Count  int    `json:"count"`
}
type StatisticsSnapshot struct {
	Enabled    bool             `json:"enabled"`
	LogEnabled bool             `json:"log_enabled"`
	Limit      int              `json:"limit"`
	Since      time.Time        `json:"since"`
	Stats      Stats            `json:"stats"`
	Queries    []DNSQueryRecord `json:"queries"`
	TopDomains []DNSDomainCount `json:"top_domains"`
	TopBlocked []DNSDomainCount `json:"top_blocked"`
}
type statisticsState struct {
	mu                  sync.Mutex
	enabled, logEnabled bool
	limit               int
	epoch               uint64
	since               time.Time
	stats               Stats
	latency             uint64
	ring                []DNSQueryRecord
	next                int
}

func (s *statisticsState) configure(c Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := c.StatisticsLimit
	if limit <= 0 {
		limit = defaultStatisticsLimit
	}
	if limit > 5000 {
		limit = 5000
	}
	if s.enabled != c.StatisticsEnabled || s.logEnabled != c.StatisticsLogEnabled || s.limit != limit {
		s.epoch++
	}
	if s.since.IsZero() {
		s.since = time.Now()
	}
	if s.limit != limit || s.logEnabled != c.StatisticsLogEnabled {
		old := s.orderedLocked()
		s.ring = nil
		s.next = 0
		if c.StatisticsLogEnabled {
			if len(old) > limit {
				old = old[:limit]
			}
			for i := len(old) - 1; i >= 0; i-- {
				s.ring = append(s.ring, old[i])
			}
		}
	}
	s.limit = limit
	s.enabled = c.StatisticsEnabled
	s.logEnabled = c.StatisticsLogEnabled
}
func (s *statisticsState) begin() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch, s.enabled
}
func (s *statisticsState) record(epoch uint64, req, reply *mdns.Msg, blocked bool, writeErr error, elapsed time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled || s.epoch != epoch {
		return
	}
	s.stats.Total++
	outcome := "success"
	if blocked {
		s.stats.Blocked++
		outcome = "blocked"
	} else if writeErr != nil || (reply.Rcode != mdns.RcodeSuccess && reply.Rcode != mdns.RcodeNameError) {
		s.stats.Errors++
		outcome = "error"
	} else {
		s.stats.Success++
	}
	ms := elapsed.Milliseconds()
	s.latency += uint64(ms)
	s.stats.AvgLatencyMS = int64(s.latency / s.stats.Total)
	if !s.logEnabled {
		return
	}
	r := DNSQueryRecord{Time: time.Now(), Result: outcome, RCode: mdns.RcodeToString[reply.Rcode], LatencyMS: ms}
	if len(req.Question) > 0 {
		r.Domain = strings.TrimSuffix(strings.ToLower(req.Question[0].Name), ".")
		if len(r.Domain) > 253 {
			r.Domain = r.Domain[:253]
		}
		r.Type = mdns.TypeToString[req.Question[0].Qtype]
	}
	if len(s.ring) < s.limit {
		s.ring = append(s.ring, r)
		s.next = len(s.ring) % s.limit
	} else {
		s.ring[s.next] = r
		s.next = (s.next + 1) % s.limit
	}
}
func (s *statisticsState) orderedLocked() []DNSQueryRecord {
	n := len(s.ring)
	out := make([]DNSQueryRecord, 0, n)
	if n == 0 {
		return out
	}
	next := s.next
	if n < s.limit {
		next = n
	}
	for i := 0; i < n; i++ {
		out = append(out, s.ring[(next-1-i+n)%n])
	}
	return out
}
func (s *statisticsState) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epoch++
	s.stats = Stats{}
	s.latency = 0
	s.since = time.Now()
	s.ring = nil
	s.next = 0
}
func (m *Manager) ResetStatistics() { m.statistics.reset() }
func (m *Manager) Stats() Stats {
	c := m.Config()
	m.statistics.mu.Lock()
	st := m.statistics.stats
	m.statistics.mu.Unlock()
	var mem goruntime.MemStats
	goruntime.ReadMemStats(&mem)
	st.MemoryMB = float64(mem.Alloc) / (1024 * 1024)
	st.Provider = c.ProviderName
	return st
}
func (m *Manager) Statistics() StatisticsSnapshot {
	s := &m.statistics
	s.mu.Lock()
	snap := StatisticsSnapshot{Enabled: s.enabled, LogEnabled: s.logEnabled, Limit: s.limit, Since: s.since, Stats: s.stats, Queries: s.orderedLocked()}
	s.mu.Unlock()
	counts := map[string]int{}
	blocked := map[string]int{}
	for _, q := range snap.Queries {
		if q.Domain == "" {
			continue
		}
		counts[q.Domain]++
		if q.Result == "blocked" {
			blocked[q.Domain]++
		}
	}
	top := func(m map[string]int) []DNSDomainCount {
		a := make([]DNSDomainCount, 0, len(m))
		for d, n := range m {
			a = append(a, DNSDomainCount{d, n})
		}
		sort.Slice(a, func(i, j int) bool {
			if a[i].Count == a[j].Count {
				return a[i].Domain < a[j].Domain
			}
			return a[i].Count > a[j].Count
		})
		if len(a) > 10 {
			a = a[:10]
		}
		return a
	}
	snap.TopDomains = top(counts)
	snap.TopBlocked = top(blocked)
	return snap
}
