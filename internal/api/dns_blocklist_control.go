package api

import (
	dnsblocklist "hydraroute.local/core/internal/dnsservice/blocklist"
	"net/http"
	"strings"
	"time"
)

// The filter switch only changes DNS policy, never restarts a listener.
func (s *Server) dnsBlocklistControl(w http.ResponseWriter, r *http.Request) {
	if s.dns == nil || s.blocklists == nil {
		writeError(w, 503, "DNS blocklist unavailable")
		return
	}
	if r.Method != http.MethodPut {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, 403, "local same-origin JSON request required")
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeStrictJSON(w, r, &req, 4096); err != nil || req.Enabled == nil {
		writeError(w, 400, "enabled boolean required")
		return
	}
	if !s.trySubscriptionOperation(w, r) {
		return
	}
	defer s.opMu.Unlock()
	c := s.dns.Config()
	var created string
	if *req.Enabled && !c.BlocklistInitialized {
		if len(s.blocklists.List()) == 0 {
			for _, p := range dnsblocklist.Catalog() {
				if p.ID == "hagezi-pro" {
					source, err := s.blocklists.SaveSource(dnsblocklist.Source{Name: p.Name, URL: p.URL, Enabled: true})
					if err != nil {
						writeError(w, 422, err.Error())
						return
					}
					created = source.ID
					break
				}
			}
			settings := s.blocklists.Settings()
			settings.AutoUpdate = true
			settings.UpdateTime = "04:30"
			if _, err := s.blocklists.SaveSettings(settings); err != nil {
				writeError(w, 422, err.Error())
				return
			}
			s.wakeBlocklistScheduler()
		}
		c.BlocklistInitialized = true
	}
	c.BlockingEnabled = *req.Enabled
	if err := s.dns.Save(c); err != nil {
		writeError(w, 422, err.Error())
		return
	}
	s.applyDNSBlocklists()
	writeJSON(w, 200, map[string]any{"enabled": c.BlockingEnabled, "created_source": created})
}

func (s *Server) dnsBlocklistCheck(w http.ResponseWriter, r *http.Request) {
	if s.dns == nil {
		writeError(w, 503, "DNS unavailable")
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, 403, "local same-origin JSON request required")
		return
	}
	var req struct {
		Domain string `json:"domain"`
	}
	if err := decodeStrictJSON(w, r, &req, 4096); err != nil {
		writeError(w, 400, "invalid domain check")
		return
	}
	req.Domain = strings.TrimSpace(req.Domain)
	if req.Domain == "" || len(req.Domain) > 253 || strings.ContainsAny(req.Domain, "/\\ \r\n") {
		writeError(w, 400, "invalid domain")
		return
	}
	result, err := s.dns.CheckBlock(req.Domain)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) dnsBlocklistSummary(w http.ResponseWriter) {
	snap := s.blocklists.Snapshot()
	next := any(nil)
	if snap.Settings.AutoUpdate {
		next = nextDailyBlocklistUpdate(time.Now(), snap.Settings.UpdateTime)
	}
	writeJSON(w, 200, map[string]any{"sources": snap.Sources, "blocked_count": len(snap.Blocked), "allowed_count": len(snap.Allowed), "custom_block": snap.CustomBlock, "custom_allow": snap.CustomAllow, "missing": snap.Missing, "settings": snap.Settings, "next_update": next})
}
