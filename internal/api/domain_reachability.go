package api

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

// Only a single public HTTPS endpoint is checked. Never follow redirects,
// use a proxy, or connect to private/special addresses.
var diagnosticSpecial = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

func diagnosticPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, p := range diagnosticSpecial {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type diagnosticStage struct {
	Status    string `json:"status"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Code      int    `json:"code,omitempty"`
}
type reachabilityResult struct {
	Address      string          `json:"address,omitempty"`
	LocalAddress string          `json:"local_address,omitempty"`
	TCP          diagnosticStage `json:"tcp"`
	TLS          diagnosticStage `json:"tls"`
	HTTPS        diagnosticStage `json:"https"`
}

var diagnosticSlots = make(chan struct{}, 2)

func checkHTTPS(ctx context.Context, host string, ips []netip.Addr) reachabilityResult {
	r := reachabilityResult{TCP: diagnosticStage{Status: "skipped"}, TLS: diagnosticStage{Status: "skipped"}, HTTPS: diagnosticStage{Status: "skipped"}}
	if len(ips) == 0 {
		return r
	}
	for _, a := range ips {
		if !diagnosticPublic(a) {
			r.TCP.Status = "non_public"
			return r
		}
	}
	// Prefer IPv4 for the single bounded check; identify the actual tested address.
	ip := ips[0].Unmap()
	for _, a := range ips {
		if a.Unmap().Is4() {
			ip = a.Unmap()
			break
		}
	}
	select {
	case diagnosticSlots <- struct{}{}:
		defer func() { <-diagnosticSlots }()
	default:
		r.TCP.Status = "busy"
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	r.Address = ip.String()
	start := time.Now()
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "443"))
	r.TCP.ElapsedMS = time.Since(start).Milliseconds()
	if err != nil {
		r.TCP.Status = "failed"
		return r
	}
	defer conn.Close()
	r.TCP.Status = "ok"
	if a, ok := conn.LocalAddr().(*net.TCPAddr); ok {
		r.LocalAddress = a.IP.String()
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	secure := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	start = time.Now()
	err = secure.HandshakeContext(ctx)
	r.TLS.ElapsedMS = time.Since(start).Milliseconds()
	if err != nil {
		r.TLS.Status = "failed"
		return r
	}
	r.TLS.Status = "ok"
	start = time.Now()
	u := &url.URL{Scheme: "https", Host: net.JoinHostPort(host, "443"), Path: "/"}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.String(), nil)
	if err != nil {
		r.HTTPS.Status = "failed"
		return r
	}
	req.Close = true
	if err = req.Write(secure); err != nil {
		r.HTTPS.Status = "failed"
		r.HTTPS.ElapsedMS = time.Since(start).Milliseconds()
		return r
	}
	resp, err := http.ReadResponse(bufio.NewReader(io.LimitReader(secure, 64<<10)), req)
	r.HTTPS.ElapsedMS = time.Since(start).Milliseconds()
	if err != nil {
		r.HTTPS.Status = "failed"
		return r
	}
	defer resp.Body.Close()
	r.HTTPS.Status = "response"
	r.HTTPS.Code = resp.StatusCode
	return r
}
