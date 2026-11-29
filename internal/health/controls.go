package health

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/miekg/dns"
)

type Control struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	TLSName  string `json:"tls_name,omitempty"`
}

// Built-in public catalog for fresh installations. Custom catalogs use
// the same public-address validation and pinned resolver dialer.
var controlCatalog = []Control{
	{"yandex-doh", "Яндекс DNS", "DoH", "77.88.8.8", "common.dot.dns.yandex.net"},
	{"yandex-dot", "Яндекс DNS", "DoT", "77.88.8.8", "common.dot.dns.yandex.net"},
	{"yandex-dns", "Яндекс DNS", "Do53", "77.88.8.1", ""},
	{"yandex", "Яндекс", "HTTPS", "ya.ru", ""},
	{"vk", "ВКонтакте", "HTTPS", "vk.com", ""},
	{"mail", "Mail.ru", "HTTPS", "mail.ru", ""},
	{"ozon", "Ozon", "HTTPS", "ozon.ru", ""},
	{"wildberries", "Wildberries", "HTTPS", "wildberries.ru", ""},
	{"avito", "Авито", "HTTPS", "avito.ru", ""},
	{"gosuslugi", "Госуслуги", "HTTPS", "gosuslugi.ru", ""},
	{"mts", "МТС", "HTTPS", "mts.ru", ""},
	{"beeline", "Билайн", "HTTPS", "beeline.ru", ""},
}

const DefaultControlIDs = "yandex-doh,yandex-dot,yandex,vk,mail,ozon"

func Controls() []Control { return append([]Control(nil), controlCatalog...) }
func SelectedControls(ids string) ([]Control, error) {
	if ids == "" {
		ids = DefaultControlIDs
	}
	return selectControls(controlCatalog, ids)
}

func selectControls(catalog []Control, ids string) ([]Control, error) {
	if len(ids) > MaxControls*41 {
		return nil, fmt.Errorf("invalid WAN control selection")
	}
	seen := map[string]bool{}
	out := []Control{}
	for _, id := range strings.Split(ids, ",") {
		if seen[id] {
			return nil, fmt.Errorf("duplicate WAN control")
		}
		seen[id] = true
		found := false
		for _, c := range catalog {
			if c.ID == id {
				out = append(out, c)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown WAN control")
		}
	}
	return out, nil
}

type ControlResult struct {
	ID string
	OK bool
}
type ControlSummary struct {
	Selected, Finished, Successful int
}

// Return at the first valid answer; unfinished checks are unknown, not failed.
func CheckControls(ctx context.Context, controls []Control, probe func(context.Context, Control) bool) ControlSummary {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan ControlResult, len(controls))
	for _, c := range controls {
		go func(c Control) { results <- ControlResult{c.ID, probe(ctx, c)} }(c)
	}
	result := ControlSummary{Selected: len(controls)}
	for range controls {
		select {
		case r := <-results:
			result.Finished++
			if r.OK {
				result.Successful++
				return result
			}
		case <-ctx.Done():
			// Count results already available at the deadline, if any.
			for {
				select {
				case r := <-results:
					result.Finished++
					if r.OK {
						result.Successful++
					}
				default:
					return result
				}
			}
		}
	}
	return result
}

type controlDial func(context.Context, string, string) (net.Conn, error)

func publicIPv4(ip net.IP) bool {
	v := ip.To4()
	if v == nil || !v.IsGlobalUnicast() || v.IsPrivate() {
		return false
	}
	for _, prefix := range []string{"0.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3"} {
		_, n, _ := net.ParseCIDR(prefix)
		if n.Contains(v) {
			return false
		}
	}
	return true
}
func publicControlDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || !(network == "tcp4" && (port == "443" || port == "853" || port == "53") || network == "udp4" && port == "53") {
		return nil, fmt.Errorf("invalid control destination")
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil, err
	}
	// Reject mixed public/private results and dial the verified numeric IP,
	// avoiding a second DNS lookup.
	for _, ip := range ips {
		if !publicIPv4(ip) {
			return nil, fmt.Errorf("non-public control address")
		}
	}
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	for i, ip := range ips {
		if i >= 4 {
			break
		}
		c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if e == nil {
			return c, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("control unreachable")
}
func ProbeControl(ctx context.Context, c Control) bool {
	return probeControl(ctx, c, publicControlDial, nil)
}
func probeControl(ctx context.Context, c Control, dial controlDial, tlsBase *tls.Config) bool {
	name := c.TLSName
	if name == "" {
		name = c.Host
	}
	tlsConfig := &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12}
	if tlsBase != nil {
		tlsConfig = tlsBase.Clone()
		tlsConfig.ServerName = name
	}
	q := new(dns.Msg)
	q.SetQuestion("ya.ru.", dns.TypeA)
	switch c.Protocol {
	case "HTTPS", "DoH":
		tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: tlsConfig, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx, "tcp4", net.JoinHostPort(c.Host, "443"))
		}}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		method, url := http.MethodHead, "https://"+name+"/"
		var body io.Reader
		if c.Protocol == "DoH" {
			method = http.MethodPost
			url += "dns-query"
			wire, e := q.Pack()
			if e != nil {
				return false
			}
			body = bytes.NewReader(wire)
		}
		req, e := http.NewRequestWithContext(ctx, method, url, body)
		if e != nil {
			return false
		}
		if c.Protocol == "DoH" {
			req.Header.Set("Content-Type", "application/dns-message")
			req.Header.Set("Accept", "application/dns-message")
		}
		resp, e := client.Do(req)
		if e != nil {
			return false
		}
		defer resp.Body.Close()
		if c.Protocol == "HTTPS" {
			return resp.StatusCode >= 200 && resp.StatusCode < 500
		}
		media, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if e != nil || media != "application/dns-message" || resp.StatusCode != 200 {
			return false
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, 65536))
		if e != nil || len(b) > 65535 {
			return false
		}
		ans := new(dns.Msg)
		return ans.Unpack(b) == nil && validControlAnswer(q, ans)
	case "DoT":
		conn, e := dial(ctx, "tcp4", net.JoinHostPort(c.Host, "853"))
		if e != nil {
			return false
		}
		defer conn.Close()
		sec := tls.Client(conn, tlsConfig)
		if sec.HandshakeContext(ctx) != nil {
			return false
		}
		return controlDNSExchange(ctx, q, sec, false)
	case "Do53":
		udpCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		conn, e := dial(udpCtx, "udp4", net.JoinHostPort(c.Host, "53"))
		ok := false
		if e == nil {
			ok = controlDNSExchange(udpCtx, q, conn, true)
			conn.Close()
		}
		cancel()
		if ok {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		conn, e = dial(ctx, "tcp4", net.JoinHostPort(c.Host, "53"))
		if e != nil {
			return false
		}
		defer conn.Close()
		return controlDNSExchange(ctx, q, conn, false)
	}
	return false
}
func controlDNSExchange(ctx context.Context, q *dns.Msg, conn net.Conn, udp bool) bool {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	// dns.Conn recognizes net.PacketConn for UDP; real UDPConn implements both.
	c := &dns.Conn{Conn: conn, UDPSize: 4096}
	if udp {
		if _, ok := conn.(net.PacketConn); !ok {
			return false
		}
	}
	if c.WriteMsg(q) != nil {
		return false
	}
	ans, err := c.ReadMsg()
	return err == nil && validControlAnswer(q, ans)
}
func validControlAnswer(q, a *dns.Msg) bool {
	if a == nil || !a.Response || a.Truncated || a.Id != q.Id || a.Opcode != dns.OpcodeQuery || a.Rcode != dns.RcodeSuccess || len(a.Question) != 1 || len(q.Question) != 1 || a.Question[0] != q.Question[0] {
		return false
	}
	// Require a reachable A record for the requested name or its CNAME chain.
	aliases := map[string][]string{}
	for _, rr := range a.Answer {
		if c, ok := rr.(*dns.CNAME); ok && c.Hdr.Class == dns.ClassINET {
			key := strings.ToLower(c.Hdr.Name)
			aliases[key] = append(aliases[key], strings.ToLower(c.Target))
		}
	}
	root := strings.ToLower(q.Question[0].Name)
	names := map[string]bool{root: true}
	queue := []string{root}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, target := range aliases[name] {
			if !names[target] {
				names[target] = true
				queue = append(queue, target)
			}
		}
	}

	for _, rr := range a.Answer {
		if r, ok := rr.(*dns.A); ok && r.Hdr.Class == dns.ClassINET && names[strings.ToLower(r.Hdr.Name)] && publicIPv4(r.A) {
			return true
		}
	}
	return false
}
