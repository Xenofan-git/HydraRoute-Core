package api

import (
	"context"
	"net/netip"
	"testing"
)

func TestDiagnosticPublic(t *testing.T) {
	for _, v := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "::1", "::ffff:127.0.0.1", "2001:db8::1", "192.0.2.1", "64:ff9b::7f00:1"} {
		ip := netip.MustParseAddr(v)
		if diagnosticPublic(ip) {
			t.Fatal(v)
		}
		r := checkHTTPS(context.Background(), "example.org", []netip.Addr{ip})
		if r.TCP.Status != "non_public" || r.TLS.Status != "skipped" {
			t.Fatal(r)
		}
	}
	if !diagnosticPublic(netip.MustParseAddr("93.184.215.14")) {
		t.Fatal("public rejected")
	}
	if !diagnosticPublic(netip.MustParseAddr("2606:4700::1")) {
		t.Fatal("public v6 rejected")
	}
	r := checkHTTPS(context.Background(), "example.org", []netip.Addr{netip.MustParseAddr("93.184.215.14"), netip.MustParseAddr("127.0.0.1")})
	if r.TCP.Status != "non_public" {
		t.Fatal("mixed answers must not connect")
	}
}
