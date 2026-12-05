package api

import (
	"hydraroute.local/core/internal/xrayapi"
	"os"
	"path/filepath"
	"time"
)

type handoffView struct {
	WaitingSince   time.Time `json:"waiting_since,omitempty"`
	NeedsAttention bool      `json:"needs_attention"`
	Name           string    `json:"name"`
	State          string    `json:"state"`
	Confirmations  int       `json:"confirmations"`
	NewPoolSize    int       `json:"new_pool_size"`
	UsingFallback  bool      `json:"using_fallback"`
}

// Read-only status. Do not treat a strategy candidate as an established
// connection, nor expose an outbound configuration or provider URL.
func (s *Server) handoffViews(live bool, byTag map[string]xrayapi.OutboundStatus) map[string]*handoffView {
	result := map[string]*handoffView{}
	if s.stateDir == "" {
		return result
	}
	if _, err := os.Lstat(filepath.Join(s.stateDir, "subscription-handoff.json")); err != nil {
		return result
	}
	if !s.opMu.TryLock() {
		return result
	}
	defer s.opMu.Unlock()
	records, err := s.activeHandoffs()
	if err != nil {
		return result
	}
	now := time.Now()
	for _, h := range records {
		v := &handoffView{WaitingSince: h.CreatedAt, NeedsAttention: !h.CreatedAt.IsZero() && now.Sub(h.CreatedAt) >= 30*time.Minute, Name: h.RetainedName, State: "unknown", NewPoolSize: len(h.NewTags)}
		if v.Name == "" {
			v.Name = "Предыдущий рабочий сервер"
		}
		if live {
			if st, ok := byTag[h.RetainedTag]; ok && !st.Stale && st.LastTryTime > 0 {
				if st.Alive {
					v.State = "alive"
				} else {
					v.State = "offline"
				}
			}
			v.UsingFallback = true
			for _, tag := range h.NewTags {
				if st, ok := byTag[tag]; ok && !st.Stale && st.LastTryTime > 0 && st.Alive {
					v.UsingFallback = false
					break
				}
			}
		}
		if p := s.handoffProgress[h.RetainedTag]; p != nil && s.supervisor != nil && p.PID == s.supervisor.Status().PID {
			v.Confirmations = min(2, p.Confirmations)
		}
		if now.Before(s.handoffRetryAt) || now.Before(h.RetryAfter) {
			v.State = "retry"
		}
		result[h.ProfileID] = v
	}
	return result
}
