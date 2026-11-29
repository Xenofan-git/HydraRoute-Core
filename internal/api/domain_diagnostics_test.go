package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDomainDiagnosticsTarget(t *testing.T) {
	for _, v := range []string{"example.com", "EXAMPLE.com.", "127.0.0.1", "2001:db8::1"} {
		if _, _, ok := diagnosticTarget(v); !ok {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"https://example.com", "example.com:443", "bad..example", "a b.example", "-x.example", "localhost", "fe80::1%eth0"} {
		if _, _, ok := diagnosticTarget(v); ok {
			t.Fatal(v)
		}
	}
	h := New(apiSupervisor(t))
	r := localPost("/v1/diagnostics/domain", `{"target":"127.0.0.1"}`)
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ip_type":"loopback"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	r = localPost("/v1/diagnostics/domain", `{"target":"https://example.com"}`)
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	r = localPost("/v1/diagnostics/domain", `{"target":"example.com"}`)
	r.Header.Set("Origin", "https://foreign.example")
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
