package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// HTTPSConfig describes an explicitly enabled, certificate-backed direct
// panel listener. The original loopback listener stays available for local
// lifecycle and updater health checks.
type HTTPSConfig struct {
	address   string
	authority string
	tlsConfig *tls.Config
}

type httpsPeerKey struct{}

func NewHTTPSConfig(address, authority, certFile, keyFile string) (*HTTPSConfig, error) {
	if address == "" && authority == "" && certFile == "" && keyFile == "" {
		return nil, nil
	}
	if address == "" || authority == "" || certFile == "" || keyFile == "" {
		return nil, errors.New("HTTPS requires listen, authority, cert and key")
	}
	host, port, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || ip == nil || ip.IsUnspecified() || ip.IsMulticast() || n < 1 || n > 65535 {
		return nil, errors.New("HTTPS listen must be a specific literal IP and port")
	}
	u, err := url.Parse("https://" + authority)
	if err != nil || u.Host != authority || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(authority, " \t\r\n") {
		return nil, errors.New("invalid HTTPS authority")
	}
	expectedPort := u.Port()
	if expectedPort == "" {
		expectedPort = "443"
	}
	if expectedPort != port {
		return nil, errors.New("HTTPS authority must match the configured port")
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load HTTPS certificate: %w", err)
	}
	if pair.Leaf == nil {
		return nil, errors.New("certificate leaf unavailable")
	}
	if err = pair.Leaf.VerifyHostname(u.Hostname()); err != nil {
		return nil, fmt.Errorf("certificate does not match HTTPS authority: %w", err)
	}
	now := time.Now()
	if now.Before(pair.Leaf.NotBefore) || now.After(pair.Leaf.NotAfter) {
		return nil, errors.New("HTTPS certificate is not currently valid")
	}
	return &HTTPSConfig{address: address, authority: authority, tlsConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}}, nil
}

func (c *HTTPSConfig) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || !strings.EqualFold(r.Host, c.authority) {
			writeError(w, http.StatusForbidden, "HTTPS authority mismatch")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), httpsPeerKey{}, true)))
	})
}

func validRequestPeer(r *http.Request) bool {
	if r.TLS != nil {
		ok, _ := r.Context().Value(httpsPeerKey{}).(bool)
		return ok
	}
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || net.ParseIP(remoteHost) == nil || !net.ParseIP(remoteHost).IsLoopback() {
		return false
	}
	host := r.Host
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return strings.EqualFold(host, "localhost")
}
