package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestControlSelection(t *testing.T) {
	c, e := SelectedControls("")
	if e != nil || len(c) != 6 {
		t.Fatal(c, e)
	}
	for _, ids := range []string{"yandex,yandex", "unknown", "yandex,", "http://127.0.0.1"} {
		if _, e = SelectedControls(ids); e == nil {
			t.Fatal(ids)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.1", "169.254.1.1", "192.168.1.1", "::1", "192.0.2.1"} {
		if publicIPv4(net.ParseIP(ip)) {
			t.Fatal(ip)
		}
	}
	if !publicIPv4(net.ParseIP("77.88.8.8")) {
		t.Fatal("public rejected")
	}
}
func TestControlFirstSuccessCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	controls := []Control{{ID: "slow"}, {ID: "fast"}}
	result := CheckControls(ctx, controls, func(ctx context.Context, c Control) bool {
		if c.ID == "slow" {
			close(started)
			<-ctx.Done()
			close(stopped)
			return false
		}
		<-started
		return true
	})
	if result.Selected != 2 || result.Finished != 1 || result.Successful != 1 {
		t.Fatal(result)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("slow check not cancelled")
	}
}
func labAnswer(q *dns.Msg) *dns.Msg {
	r := new(dns.Msg)
	r.SetReply(q)
	r.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("77.88.8.8")}}
	return r
}
func TestControlDNSAnswerValidation(t *testing.T) {
	q := new(dns.Msg)
	q.SetQuestion("ya.ru.", dns.TypeA)
	if !validControlAnswer(q, labAnswer(q)) {
		t.Fatal("valid rejected")
	}
	for _, mutate := range []func(*dns.Msg){
		func(r *dns.Msg) { r.Id++ }, func(r *dns.Msg) { r.Truncated = true }, func(r *dns.Msg) { r.Rcode = dns.RcodeServerFailure }, func(r *dns.Msg) { r.Question[0].Name = "other.ru." }, func(r *dns.Msg) { r.Answer[0].Header().Name = "other.ru." }, func(r *dns.Msg) { r.Answer[0].(*dns.A).A = net.ParseIP("127.0.0.1") },
	} {
		r := labAnswer(q)
		mutate(r)
		if validControlAnswer(q, r) {
			t.Fatal("malformed accepted", r)
		}
	}
}
func TestControlProtocolsLocal(t *testing.T) {
	var bad atomic.Bool
	https := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(403)
			return
		}
		wire, e := io.ReadAll(r.Body)
		q := new(dns.Msg)
		if e != nil || q.Unpack(wire) != nil {
			w.WriteHeader(400)
			return
		}
		a := labAnswer(q)
		if bad.Load() {
			a.Id++
		}
		b, _ := a.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(b)
	}))
	defer https.Close()
	cert := https.Certificate()
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	name := cert.DNSNames[0]
	clientTLS := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	tlsLn, e := tls.Listen("tcp4", "127.0.0.1:0", https.TLS)
	if e != nil {
		t.Fatal(e)
	}
	tcpLn, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	udp, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	handler := dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		a := labAnswer(q)
		if bad.Load() {
			a.Id++
		}
		_ = w.WriteMsg(a)
	})
	var truncate atomic.Bool
	udpHandler := dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		a := labAnswer(q)
		if truncate.Load() {
			a.Truncated = true
		}
		if bad.Load() {
			a.Id++
		}
		_ = w.WriteMsg(a)
	})
	servers := []*dns.Server{{Listener: tlsLn, Handler: handler}, {Listener: tcpLn, Handler: handler}, {PacketConn: udp, Handler: udpHandler}}
	for _, s := range servers {
		ready := make(chan struct{})
		s.NotifyStartedFunc = func() { close(ready) }
		go func() { _ = s.ActivateAndServe() }()
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Fatal("DNS fixture not started")
		}
		defer s.Shutdown()
	}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, _ := net.SplitHostPort(address)
		target := https.Listener.Addr().String()
		switch port {
		case "853":
			target = tlsLn.Addr().String()
		case "53":
			if network == "udp4" {
				target = udp.LocalAddr().String()
			} else {
				target = tcpLn.Addr().String()
			}
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
	probe := func(protocol, hostname string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return probeControl(ctx, Control{Protocol: protocol, Host: "77.88.8.8", TLSName: hostname}, dial, clientTLS)
	}
	for _, p := range []string{"HTTPS", "DoH", "DoT", "Do53"} {
		if !probe(p, name) {
			t.Fatal(p, "valid failed")
		}
	}
	truncate.Store(true)
	if !probe("Do53", name) {
		t.Fatal("UDP truncation TCP fallback failed")
	}
	if probe("HTTPS", "wrong.invalid") || probe("DoT", "wrong.invalid") {
		t.Fatal("wrong TLS hostname accepted")
	}
	bad.Store(true)
	for _, p := range []string{"DoH", "DoT", "Do53"} {
		if probe(p, name) {
			t.Fatal(p, "invalid answer accepted")
		}
	}
	bad.Store(false)
	if !probe("DoH", name) {
		t.Fatal("recovery failed")
	}
}
