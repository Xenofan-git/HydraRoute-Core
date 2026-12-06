package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"runtime"

	"hydraroute.local/core/internal/panelupdate"
)

func (s *Server) panelUpdate(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if !validLocalReadRequest(r) {
			writeError(w, 403, "local request required")
			return
		}
		if s.refreshOpts.ContainerMode {
			writeJSON(w, http.StatusOK, map[string]any{"installed": panelupdate.Version, "revision": panelupdate.Revision(), "architecture": runtime.GOARCH, "phase": "container", "ready": false, "message": "Docker: обновите образ через Docker Compose. Настройки сохраняются в постоянном томе."})
			return
		}
		st, e := panelupdate.Request(r.Context(), "/status", "GET", nil)
		if e != nil {
			writeJSON(w, 200, map[string]any{"installed": panelupdate.Version, "revision": panelupdate.Revision(), "architecture": runtime.GOARCH, "phase": "unavailable", "message": "Системный помощник обновления не установлен или недоступен"})
			return
		}
		writeJSON(w, 200, st)
	case http.MethodPost:
		if !validLocalJSONRequest(r) {
			writeError(w, 403, "local same-origin JSON request required")
			return
		}
		var req struct {
			Action string `json:"action"`
			Tag    string `json:"tag,omitempty"`
		}
		if e := decodeStrictJSON(w, r, &req, 4096); e != nil {
			writeError(w, 400, "invalid update action")
			return
		}
		if s.refreshOpts.ContainerMode {
			writeError(w, http.StatusConflict, "Container updates require image replacement")
			return
		}
		path := ""
		switch req.Action {
		case "check":
			path = "/check"
		case "install":
			path = "/install"
		default:
			writeError(w, 400, "invalid update action")
			return
		}
		b, _ := json.Marshal(map[string]string{"tag": req.Tag})
		st, e := panelupdate.Request(r.Context(), path, "POST", bytes.NewReader(b))
		if e != nil {
			writeError(w, 503, "Помощник обновления недоступен или занят: "+e.Error())
			return
		}
		writeJSON(w, 200, st)
	default:
		methodNotAllowed(w)
	}
}
