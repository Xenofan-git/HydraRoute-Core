package dnsservice

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	mdns "github.com/miekg/dns"
)

func TestProbeDNSUDPAndSOCKSTCP(t *testing.T) {
	handler := mdns.HandlerFunc(func(w mdns.ResponseWriter, q *mdns.Msg) {
		m := new(mdns.Msg)
		m.SetRcode(q, mdns.RcodeNameError)
		_ = w.WriteMsg(m)
	})
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	us := &mdns.Server{PacketConn: udp, Handler: handler}
	go us.ActivateAndServe()
	defer us.Shutdown()
	if r := Probe(context.Background(), "DO53", udp.LocalAddr().String(), ""); !r.OK || r.Transport != "UDP" || r.RCode != "NXDOMAIN" {
		t.Fatalf("UDP: %+v", r)
	}
	// A minimal fixture SOCKS5 endpoint answers DNS over its tunnel; the
	// destination itself has no listener, so direct fallback cannot pass.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	observed := make(chan string, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(4 * time.Second))
		hello := make([]byte, 3)
		if _, e = io.ReadFull(c, hello); e != nil {
			return
		}
		if _, e = c.Write([]byte{5, 0}); e != nil {
			return
		}
		head := make([]byte, 4)
		if _, e = io.ReadFull(c, head); e != nil || head[3] != 3 {
			return
		}
		n := make([]byte, 1)
		if _, e = io.ReadFull(c, n); e != nil {
			return
		}
		dest := make([]byte, int(n[0])+2)
		if _, e = io.ReadFull(c, dest); e != nil {
			return
		}
		observed <- string(dest[:len(dest)-2])
		if _, e = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 53}); e != nil {
			return
		}
		size := make([]byte, 2)
		if _, e = io.ReadFull(c, size); e != nil {
			return
		}
		raw := make([]byte, binary.BigEndian.Uint16(size))
		if _, e = io.ReadFull(c, raw); e != nil {
			return
		}
		q := new(mdns.Msg)
		if q.Unpack(raw) != nil {
			return
		}
		m := new(mdns.Msg)
		m.SetRcode(q, mdns.RcodeNameError)
		b, _ := m.Pack()
		binary.BigEndian.PutUint16(size, uint16(len(b)))
		_, _ = c.Write(append(size, b...))
	}()
	r := Probe(context.Background(), "DO53", "unreachable.invalid:53", listener.Addr().String())
	if !r.OK || r.Transport != "TCP" {
		t.Fatalf("SOCKS: %+v", r)
	}
	select {
	case name := <-observed:
		if name != "unreachable.invalid" {
			t.Fatal(name)
		}
	case <-time.After(time.Second):
		t.Fatal("no SOCKS request")
	}
	_ = listener.Close()
	if r = Probe(context.Background(), "DO53", udp.LocalAddr().String(), listener.Addr().String()); r.OK {
		t.Fatal("unexpected direct fallback")
	}
}
func TestProbeRejectsInvalidProtocolAndPlainHTTP(t *testing.T) {
	for _, v := range [][2]string{{"other", "127.0.0.1"}, {"DOH", "http://127.0.0.1/dns-query"}, {"DOT", "tls://bad/path"}} {
		if r := Probe(context.Background(), v[0], v[1], ""); r.OK || strings.TrimSpace(r.Error) == "" {
			t.Fatal(r)
		}
	}
}

func TestProbeEncryptedDNS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/dns-message" {
			w.WriteHeader(400)
			return
		}
		raw, e := io.ReadAll(r.Body)
		q := new(mdns.Msg)
		if e != nil || q.Unpack(raw) != nil {
			w.WriteHeader(400)
			return
		}
		m := new(mdns.Msg)
		m.SetRcode(q, mdns.RcodeNameError)
		b, _ := m.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(b)
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	if r := probeWithRoots(context.Background(), "DOH", server.URL+"/dns-query", "", roots); !r.OK || r.Transport != "HTTPS" {
		t.Fatalf("DoH: %+v", r)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tl := tls.NewListener(l, &tls.Config{Certificates: server.TLS.Certificates, MinVersion: tls.VersionTLS12})
	ds := &mdns.Server{Listener: tl, Handler: mdns.HandlerFunc(func(w mdns.ResponseWriter, q *mdns.Msg) {
		m := new(mdns.Msg)
		m.SetRcode(q, mdns.RcodeSuccess)
		_ = w.WriteMsg(m)
	})}
	go ds.ActivateAndServe()
	defer ds.Shutdown()
	if r := probeWithRoots(context.Background(), "DOT", "tls://"+l.Addr().String(), "", roots); !r.OK || r.Transport != "TLS" {
		t.Fatalf("DoT: %+v", r)
	}
}

func TestProbeDoHNegotiatesHTTP2(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			w.WriteHeader(505)
			return
		}
		raw, e := io.ReadAll(r.Body)
		q := new(mdns.Msg)
		if e != nil || q.Unpack(raw) != nil {
			w.WriteHeader(400)
			return
		}
		m := new(mdns.Msg)
		m.SetRcode(q, mdns.RcodeNameError)
		b, _ := m.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(b)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	r := probeWithRoots(context.Background(), "DOH", server.URL+"/dns-query", "", roots)
	if !r.OK || r.HTTPVersion != "HTTP/2.0" {
		t.Fatalf("HTTP/2: %+v", r)
	}
}
