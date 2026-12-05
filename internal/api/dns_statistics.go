package api

import "net/http"

func (s *Server) dnsStatistics(w http.ResponseWriter, r *http.Request) {
	if s.dns == nil {
		writeError(w, 503, "DNS state directory is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !validLocalReadRequest(r) {
			writeError(w, 403, "local request required")
			return
		}
	case http.MethodPut:
		if !validLocalJSONRequest(r) {
			writeError(w, 403, "local same-origin JSON request required")
			return
		}
		var req struct {
			Enabled    bool `json:"enabled"`
			LogEnabled bool `json:"log_enabled"`
			Limit      int  `json:"limit"`
		}
		if err := decodeStrictJSON(w, r, &req, 4096); err != nil || req.Limit < 1 || req.Limit > 5000 {
			writeError(w, 400, "invalid statistics settings")
			return
		}
		if !s.trySubscriptionOperation(w, r) {
			return
		}
		defer s.opMu.Unlock()
		c := s.dns.Config()
		c.StatisticsEnabled = req.Enabled
		c.StatisticsLogEnabled = req.LogEnabled
		c.StatisticsLimit = req.Limit
		if err := s.dns.Save(c); err != nil {
			writeError(w, 422, err.Error())
			return
		}
	case http.MethodPost:
		if !validLocalJSONRequest(r) {
			writeError(w, 403, "local same-origin JSON request required")
			return
		}
		var req struct {
			Action string `json:"action"`
		}
		if err := decodeStrictJSON(w, r, &req, 4096); err != nil || req.Action != "reset" {
			writeError(w, 400, "invalid statistics action")
			return
		}
		s.dns.ResetStatistics()
	default:
		methodNotAllowed(w)
		return
	}
	writeJSON(w, 200, s.dns.Statistics())
}
