package api

import (
	"net/http"

	"hydraroute.local/core/internal/compiler"
)

// Analyze the supplied draft without saving, preparing or starting a configuration.
func (s *Server) routingDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, http.StatusForbidden, "local same-origin JSON request required")
		return
	}
	var cfg compiler.RoutingConfig
	if err := decodeStrictJSON(w, r, &cfg, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid routing draft")
		return
	}
	expansions, reasons := s.diagnosticGeoExpansionsDetailed(cfg)
	report := compiler.AnalyzeRoutingRulesWithGeo(cfg, expansions)
	for _, v := range report.GeoUnresolved {
		if _, ok := reasons[v]; !ok {
			reasons[v] = "analysis_rejected"
		}
	}
	report.GeoReasons = reasons
	writeJSON(w, http.StatusOK, report)
}
