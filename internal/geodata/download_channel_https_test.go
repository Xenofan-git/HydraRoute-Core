package geodata

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// All data stays in the test fixture: SOCKS sees a literal public IP, then
// relays to a trusted test HTTPS server whose certificate matches that IP.
func TestGeoDownloadVerifiedHTTPSThroughSelectedSOCKS(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("1.1.1.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	payload := []byte("synthetic verified geodata fixture")
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "1.1.1.1" {
			http.Error(w, "wrong SNI authority", 400)
			return
		}
		_, _ = w.Write(payload)
	}))
	origin.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	origin.StartTLS()
	defer origin.Close()
	socks, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socks.Close()
	seen := make(chan string, 2)
	go func() {
		for i := 0; i < 2; i++ {
			c, err := socks.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(8 * time.Second))
				b := make([]byte, 3)
				if _, err := io.ReadFull(c, b); err != nil || b[0] != 5 {
					return
				}
				if _, err = c.Write([]byte{5, 0}); err != nil {
					return
				}
				b = make([]byte, 10)
				if _, err = io.ReadFull(c, b); err != nil || b[3] != 1 {
					return
				}
				seen <- net.IP(b[4:8]).String()
				upstream, err := net.DialTimeout("tcp", origin.Listener.Addr().String(), time.Second)
				if err != nil {
					return
				}
				defer upstream.Close()
				_ = upstream.SetDeadline(time.Now().Add(8 * time.Second))
				if _, err = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
					return
				}
				done := make(chan struct{})
				go func() {
					_, _ = io.Copy(upstream, c)
					if x, ok := upstream.(*net.TCPConn); ok {
						_ = x.CloseWrite()
					}
					close(done)
				}()
				_, _ = io.Copy(c, upstream)
				_ = c.Close()
				<-done
			}()
		}
	}()
	client, err := publicGeoClient(func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, socks.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	sum := sha256.Sum256(payload)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	got, err := fetchVerifiedSource(ctx, Source{URL: "https://1.1.1.1/geodata.dat", SHA256: hex.EncodeToString(sum[:])}, client)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("HTTPS via SOCKS: %q %v", got, err)
	}
	if _, err = fetchVerifiedSource(ctx, Source{URL: "https://1.1.1.1/geodata.dat", SHA256: hex.EncodeToString(make([]byte, 32))}, client); err == nil {
		t.Fatal("mismatched hash accepted through SOCKS")
	}
	for i := 0; i < 2; i++ {
		select {
		case addr := <-seen:
			if addr != "1.1.1.1" {
				t.Fatal(addr)
			}
		case <-ctx.Done():
			t.Fatal("missing SOCKS CONNECT")
		}
	}
}
