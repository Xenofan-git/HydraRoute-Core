package health

import (
	"fmt"
	"sync"
	"time"
)

type Settings struct {
	Enabled          bool    `json:"enabled"`
	WANEnabled       bool    `json:"wan_enabled"`
	ControlCatalog   Catalog `json:"control_catalog,omitempty"`
	ControlIDs       string  `json:"control_ids,omitempty"`
	NormalSeconds    int     `json:"normal_seconds,omitempty"`
	DegradedSeconds  int     `json:"degraded_seconds,omitempty"`
	ProxiesSeconds   int     `json:"proxies_seconds,omitempty"`
	OfflineSeconds   int     `json:"offline_seconds,omitempty"`
	AdaptiveEnabled  bool    `json:"adaptive_enabled"`
	IntervalSeconds  int     `json:"interval_seconds"`
	TimeoutSeconds   int     `json:"timeout_seconds"`
	FailThreshold    int     `json:"fail_threshold"`
	RecoverThreshold int     `json:"recover_threshold"`
}

func DefaultSettings() Settings {
	return Settings{Enabled: true, WANEnabled: true, AdaptiveEnabled: true, IntervalSeconds: 30, TimeoutSeconds: 4, FailThreshold: 2, RecoverThreshold: 2}
}

// Zero preserves compatibility with saved settings from earlier versions.
func (s Settings) WithAdaptiveDefaults() Settings {
	if s.NormalSeconds == 0 {
		s.NormalSeconds = 180
	}
	if s.DegradedSeconds == 0 {
		s.DegradedSeconds = 60
	}
	if s.ProxiesSeconds == 0 {
		s.ProxiesSeconds = 30
	}
	if s.OfflineSeconds == 0 {
		s.OfflineSeconds = 10
	}
	return s
}
func (s Settings) Validate() error {
	a := s.WithAdaptiveDefaults()
	if a.NormalSeconds < 30 || a.NormalSeconds > 3600 || a.DegradedSeconds < 10 || a.DegradedSeconds > a.NormalSeconds || a.ProxiesSeconds < 5 || a.ProxiesSeconds > a.DegradedSeconds || a.OfflineSeconds < 5 || a.OfflineSeconds > 20 || a.OfflineSeconds > a.ProxiesSeconds {
		return fmt.Errorf("invalid adaptive intervals: normal 30–3600, degraded 10–normal, proxies 5–degraded, offline 5–20 and at most proxies")
	}
	if _, err := s.SelectedControls(); err != nil {
		return err
	}
	if s.AdaptiveEnabled && (!s.Enabled || !s.WANEnabled) {
		return fmt.Errorf("adaptive Observatory requires enabled WAN monitoring")
	}
	if s.IntervalSeconds < 5 || s.IntervalSeconds > 3600 {
		return fmt.Errorf("health interval must be between 5 and 3600 seconds")
	}
	if s.TimeoutSeconds < 1 || s.TimeoutSeconds > 30 || s.TimeoutSeconds >= s.IntervalSeconds {
		return fmt.Errorf("health timeout must be between 1 and 30 seconds and less than the interval")
	}
	if s.FailThreshold < 1 || s.FailThreshold > 10 || s.RecoverThreshold < 1 || s.RecoverThreshold > 10 {
		return fmt.Errorf("health fail and recovery thresholds must be between 1 and 10")
	}
	return nil
}

type Check struct {
	Name             string `json:"name"`
	State            string `json:"state"`
	Message          string `json:"message"`
	ThresholdApplied bool   `json:"-"`
}

type Metrics struct {
	DiskFreeBytes    uint64  `json:"disk_free_bytes,omitempty"`
	DiskTotalBytes   uint64  `json:"disk_total_bytes,omitempty"`
	MemoryFreeBytes  uint64  `json:"memory_available_bytes,omitempty"`
	MemoryTotalBytes uint64  `json:"memory_total_bytes,omitempty"`
	Load1            float64 `json:"load_1m,omitempty"`
	UptimeSeconds    float64 `json:"uptime_seconds,omitempty"`
}

type Snapshot struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	Checks    []Check   `json:"checks"`
	Metrics   Metrics   `json:"metrics"`
}

type Monitor struct {
	mu       sync.Mutex
	settings Settings
	last     Snapshot
	states   map[string]string
	failures map[string]int
	recovery map[string]int
}

func New(settings Settings) *Monitor {
	if settings.Validate() != nil {
		settings = DefaultSettings()
	}
	return &Monitor{settings: settings, states: make(map[string]string), failures: make(map[string]int), recovery: make(map[string]int)}
}

func (m *Monitor) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

func (m *Monitor) Configure(settings Settings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	if m.settings.FailThreshold != settings.FailThreshold || m.settings.RecoverThreshold != settings.RecoverThreshold {
		// Threshold changes start a fresh observation window; counters
		// accumulated under the old policy must not trigger transitions.
		m.failures = make(map[string]int)
		m.recovery = make(map[string]int)
	}
	m.settings = settings
	m.mu.Unlock()
	return nil
}

func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.last
	out.Checks = append([]Check(nil), m.last.Checks...)
	return out
}

func (m *Monitor) Apply(checks []Check, metrics Metrics, at time.Time) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := Snapshot{CheckedAt: at.UTC(), Metrics: metrics, Checks: make([]Check, 0, len(checks))}
	warning, degraded := false, false
	for _, check := range checks {
		state := check.State
		if check.ThresholdApplied {
			m.failures[check.Name], m.recovery[check.Name] = 0, 0
		} else {
			switch state {
			case "failed":
				m.failures[check.Name]++
				m.recovery[check.Name] = 0
				if m.failures[check.Name] >= m.settings.FailThreshold || m.states[check.Name] == "degraded" {
					// Once degraded, remain degraded until enough consecutive
					// healthy probes satisfy the recovery threshold.
					state = "degraded"
				} else {
					// A failing probe must never be reported as healthy, even
					// while waiting for the configured failure threshold.
					state = "checking"
				}
			case "healthy":
				m.failures[check.Name] = 0
				if m.states[check.Name] == "degraded" {
					m.recovery[check.Name]++
					if m.recovery[check.Name] < m.settings.RecoverThreshold {
						state = "degraded"
					} else {
						m.recovery[check.Name] = 0
					}
				} else {
					m.recovery[check.Name] = 0
				}
			case "warning", "disabled", "not_configured", "checking", "degraded":
				m.failures[check.Name] = 0
				m.recovery[check.Name] = 0
			default:
				state = "warning"
			}
		}
		m.states[check.Name] = state
		check.State = state
		result.Checks = append(result.Checks, check)
		switch state {
		case "degraded":
			degraded = true
		case "warning", "checking", "not_configured":
			warning = true
		}
	}
	result.Status = "healthy"
	if warning {
		result.Status = "warning"
	}
	if degraded {
		result.Status = "degraded"
	}
	m.last = result
	return result
}
