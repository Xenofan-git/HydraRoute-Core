package dnsservice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	mdns "github.com/miekg/dns"
	"golang.org/x/net/proxy"
)

type ProbeResult struct {
	OK          bool   `json:"ok"`
	LatencyMS   int64  `json:"latency_ms"`
	Transport   string `json:"transport"`
	RCode       string `json:"rcode,omitempty"`
	HTTPVersion string `json:"http_version,omitempty"`
	Error       string `json:"error,omitempty"`
}

// Probe queries a unique name without using the Core DNS cache or changing its
// configuration. SOCKS5 tests use TCP (including classic DNS); never fall back
// to a direct connection if a selected profile fails.
func Probe(ctx context.Context, protocol, address, socks string) ProbeResult {
	return probeWithRoots(ctx, protocol, address, socks, nil)
}
func probeWithRoots(ctx context.Context, protocol, address, socks string, roots *x509.CertPool) ProbeResult {
	start := time.Now()
	result := ProbeResult{}
	finish := func(err error) ProbeResult {
		result.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			result.Error = err.Error()
		}
		return result
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	d := &net.Dialer{Timeout: 3 * time.Second}
	dial := d.DialContext
	if socks != "" {
		p, err := proxy.SOCKS5("tcp", socks, nil, d)
		if err != nil {
			return finish(err)
		}
		pd, ok := p.(proxy.ContextDialer)
		if !ok {
			return finish(fmt.Errorf("SOCKS5 context unavailable"))
		}
		dial = pd.DialContext
	}
	protocol = strings.ToUpper(strings.TrimSpace(protocol))
	address = strings.TrimSpace(address)
	if len(address) == 0 || len(address) > 512 {
		return finish(fmt.Errorf("invalid DNS address"))
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return finish(err)
	}
	q := new(mdns.Msg)
	q.SetQuestion(hex.EncodeToString(nonce[:])+".example.com.", mdns.TypeA)
	var answer *mdns.Msg
	if protocol == "DOH" {
		result.Transport = "HTTPS"
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return finish(fmt.Errorf("DoH requires HTTPS URL"))
		}
		b, err := q.Pack()
		if err != nil {
			return finish(err)
		}
		tr := &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, DisableKeepAlives: true, ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("DNS redirect rejected") }}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(b))
		if err != nil {
			return finish(err)
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		req.Header.Set("Cache-Control", "no-cache")
		resp, err := client.Do(req)
		if err != nil {
			return finish(err)
		}
		defer resp.Body.Close()
		result.HTTPVersion = resp.Proto
		if resp.StatusCode != 200 {
			return finish(fmt.Errorf("HTTP %d", resp.StatusCode))
		}
		b, err = io.ReadAll(io.LimitReader(resp.Body, 65536))
		if err != nil || len(b) > 65535 {
			return finish(fmt.Errorf("invalid DNS response size"))
		}
		answer = new(mdns.Msg)
		if err = answer.Unpack(b); err != nil {
			return finish(err)
		}
	} else if protocol == "DO53" || protocol == "DOT" {
		port := "53"
		if protocol == "DOT" {
			port = "853"
			address = strings.TrimPrefix(address, "tls://")
		}
		host, p, err := net.SplitHostPort(address)
		if err != nil {
			host = strings.Trim(address, "[]")
			p = port
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/ @?#") {
			return finish(fmt.Errorf("invalid DNS endpoint"))
		}
		endpoint := net.JoinHostPort(host, p)
		network := "tcp"
		result.Transport = "TCP"
		if protocol == "DO53" && socks == "" {
			network = "udp"
			result.Transport = "UDP"
		}
		exchange := func(network string) (*mdns.Msg, error) {
			conn, err := dial(ctx, network, endpoint)
			if err != nil {
				return nil, err
			}
			defer conn.Close()
			deadline, _ := ctx.Deadline()
			_ = conn.SetDeadline(deadline)
			if protocol == "DOT" {
				result.Transport = "TLS"
				tc := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: roots})
				if err = tc.HandshakeContext(ctx); err != nil {
					return nil, err
				}
				conn = tc
			}
			cl := &mdns.Client{Timeout: 3 * time.Second}
			a, _, err := cl.ExchangeWithConnContext(ctx, q, &mdns.Conn{Conn: conn})
			return a, err
		}
		answer, err = exchange(network)
		if err == nil && answer != nil && answer.Truncated && network == "udp" {
			result.Transport = "TCP"
			answer, err = exchange("tcp")
		}
		if err != nil {
			return finish(err)
		}
	} else {
		return finish(fmt.Errorf("unsupported DNS protocol"))
	}
	if answer == nil || !answer.Response || answer.Id != q.Id || len(answer.Question) != 1 || !strings.EqualFold(answer.Question[0].Name, q.Question[0].Name) || answer.Question[0].Qtype != q.Question[0].Qtype || answer.Question[0].Qclass != q.Question[0].Qclass || answer.Truncated {
		return finish(fmt.Errorf("invalid DNS response"))
	}
	result.RCode = mdns.RcodeToString[answer.Rcode]
	if answer.Rcode != mdns.RcodeSuccess && answer.Rcode != mdns.RcodeNameError {
		return finish(fmt.Errorf("DNS %s", result.RCode))
	}
	result.OK = true
	return finish(nil)
}
