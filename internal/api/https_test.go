package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hydraroute.local/core/internal/panelauth"
	"hydraroute.local/core/internal/ui"
)

func testCertificate(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err = os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0600); err != nil {
		t.Fatal(err)
	}
	return cp, kp
}

func TestNativeHTTPSAuthorityAndAuthentication(t *testing.T) {
	cp, kp := testCertificate(t)
	for _, v := range [][2]string{{"0.0.0.0:8443", "localhost:8443"}, {"127.0.0.1:8443", "example.org:8443"}, {"127.0.0.1:8443", "localhost:443"}, {"127.0.0.1:8443", "localhost:8443/x"}} {
		if _, err := NewHTTPSConfig(v[0], v[1], cp, kp); err == nil {
			t.Fatalf("invalid HTTPS option accepted: %v", v)
		}
	}
	dir := t.TempDir()
	if err := panelauth.Provision(dir, "tester", strings.NewReader("native-test-pass-1024")); err != nil {
		t.Fatal(err)
	}
	manager, err := panelauth.New(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validLocalReadRequest(r) {
			w.WriteHeader(403)
			return
		}
		w.Write([]byte("private"))
	})
	s := httptest.NewUnstartedServer(nil)
	defer s.Close()
	authority := s.Listener.Addr().String()
	cfg, err := NewHTTPSConfig(authority, authority, cp, kp)
	if err != nil {
		t.Fatal(err)
	}
	s.Config.Handler = cfg.handler(manager.Wrap(next, ui.Handler(), validLocalReadRequest))
	s.TLS = cfg.tlsConfig
	s.StartTLS()
	client := s.Client()
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	call := func(method, path, host, origin, body string, c *http.Cookie, code int) *http.Response {
		t.Helper()
		r, err := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if c != nil {
			r.AddCookie(c)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != code {
			t.Fatalf("%s %s got %d want %d", method, path, resp.StatusCode, code)
		}
		return resp
	}
	call("GET", "/", "bad.example", "", "", nil, 403)
	call("GET", "/", "", "", "", nil, 302)
	call("GET", "/login", "", "", "", nil, 200)
	call("GET", "/healthz", "", "", "", nil, 401)
	call("GET", "/v1/runtime", "", "", "", nil, 401)
	body := `{"username":"tester","password":"native-test-pass-1024"}`
	call("POST", "/auth/login", "", "http://"+authority, body, nil, 403)
	resp := call("POST", "/auth/login", "", s.URL, body, nil, 200)
	cookies := resp.Cookies()
	if len(cookies) != 1 || !cookies[0].Secure {
		t.Fatal("native HTTPS cookie not Secure")
	}
	call("GET", "/v1/runtime", "", "", "", cookies[0], 200)
	call("GET", "/healthz", "", "", "", cookies[0], 200)
	call("POST", "/auth/logout", "", s.URL, "{}", cookies[0], 200)
	call("GET", "/v1/runtime", "", "", "", cookies[0], 401)
	// A request merely carrying TLS state is not trusted by the local API.
	r := httptest.NewRequest("GET", "https://example.org/v1/runtime", nil)
	r.TLS = &tls.ConnectionState{}
	if validLocalReadRequest(r) {
		t.Fatal("unmarked TLS request accepted")
	}
}
