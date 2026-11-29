package api

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"

	"hydraroute.local/core/internal/dnsservice"
)

var dnsProbeSlots = make(chan struct{}, 4)

func (s *Server) dnsProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, 403, "local same-origin JSON request required")
		return
	}
	var req struct {
		Protocol  string `json:"protocol"`
		Address   string `json:"address"`
		ProfileID string `json:"profile_id"`
	}
	if err := decodeStrictJSON(w, r, &req, 4096); err != nil {
		writeError(w, 400, "invalid DNS test")
		return
	}
	select {
	case dnsProbeSlots <- struct{}{}:
		defer func() { <-dnsProbeSlots }()
	default:
		writeError(w, 429, "DNS test busy")
		return
	}
	socks := ""
	if req.ProfileID != "" {
		if s.profileStore == nil || !s.supervisor.Status().Running {
			writeError(w, 409, "Xray не запущен")
			return
		}
		profile, err := s.profileStore.Get(req.ProfileID)
		if err != nil || !profile.Enabled {
			writeError(w, 400, "Подключение недоступно")
			return
		}
		// Match the actual prepared inbound rather than assuming stored ports
		// are already applied to Xray.
		data, err := s.supervisor.SnapshotConfig()
		var root struct {
			Inbounds []struct {
				Tag, Protocol, Listen string
				Port                  int
			}
		}
		if err != nil || json.Unmarshal(data, &root) != nil {
			writeError(w, 409, "Конфигурация Xray недоступна")
			return
		}
		for _, in := range root.Inbounds {
			if in.Tag != "hr_in_"+profile.ID || in.Protocol != "socks" || in.Port != int(profile.Port) {
				continue
			}
			host := in.Listen
			if host == "" || host == "0.0.0.0" {
				host = "127.0.0.1"
			} else if host == "::" {
				host = "::1"
			}
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				socks = net.JoinHostPort(host, strconv.Itoa(in.Port))
			}
		}
		if socks == "" {
			writeError(w, 409, "Локальный SOCKS5 выбранного подключения недоступен")
			return
		}
	}
	result := dnsservice.Probe(r.Context(), strings.ToUpper(req.Protocol), req.Address, socks)
	writeJSON(w, 200, result)
}
