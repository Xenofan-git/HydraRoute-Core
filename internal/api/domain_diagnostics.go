package api

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

func diagnosticTarget(raw string) (string, netip.Addr, bool) {
	host := strings.TrimSpace(raw)
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return ip.String(), ip, true
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) == 0 || len(host) > 253 || !strings.Contains(host, ".") {
		return "", netip.Addr{}, false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", netip.Addr{}, false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", netip.Addr{}, false
			}
		}
	}
	return host, netip.Addr{}, true
}
func diagnosticIPType(ip netip.Addr) string {
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback():
		return "loopback"
	case ip.IsPrivate():
		return "private"
	case ip.IsLinkLocalUnicast():
		return "link_local"
	case ip.IsMulticast():
		return "multicast"
	case ip.IsUnspecified():
		return "unspecified"
	case ip.IsGlobalUnicast():
		return "unicast"
	default:
		return "special"
	}
}
func (s *Server) domainDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, 403, "local same-origin JSON request required")
		return
	}
	var req struct {
		Target string `json:"target"`
	}
	if decodeStrictJSON(w, r, &req, 2048) != nil {
		writeError(w, 400, "Некорректный запрос")
		return
	}
	host, ip, ok := diagnosticTarget(req.Target)
	if !ok {
		writeError(w, 400, "Введите домен без URL, портов и пути или IPv4/IPv6. IDN — в формате Punycode.")
		return
	}
	if ip.IsValid() {
		writeJSON(w, 200, map[string]any{"target": host, "kind": "ip", "ip_type": diagnosticIPType(ip), "addresses": []string{ip.String()}, "routing_audit": s.savedRoutingAudit(), "reachability": checkHTTPS(r.Context(), host, []netip.Addr{ip})})
		return
	}
	// Resolve once, then use only the verified address for the bounded HTTPS check.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	started := time.Now()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
	addresses := []string{}
	seen := map[string]bool{}
	for _, a := range ips {
		v := a.Unmap().String()
		if !seen[v] && len(addresses) < 64 {
			seen[v] = true
			addresses = append(addresses, v)
		}
	}
	status := "resolved"
	if len(addresses) == 0 {
		status = "no_addresses"
	}
	if err != nil {
		status = "dns_error"
		if ctx.Err() != nil {
			status = "timeout"
		} else if e, ok := err.(*net.DNSError); ok && e.IsNotFound {
			status = "not_found"
		}
	}
	elapsed := time.Since(started).Milliseconds()
	result := map[string]any{"target": host, "kind": "domain", "resolver": "system", "status": status, "addresses": addresses, "elapsed_ms": elapsed, "routing_audit": s.savedRoutingAudit()}
	if status == "resolved" {
		result["reachability"] = checkHTTPS(r.Context(), host, ips)
	}
	writeJSON(w, 200, result)
}
