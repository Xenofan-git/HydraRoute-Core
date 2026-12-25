package geodata

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// A local SOCKS5 fixture records the exact numeric CONNECT target and rejects
// it. The public destination is never dialed directly, even on proxy failure.
func TestGeoDownloadSOCKSPinsPublicTargetAndFailsClosed(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	result := make(chan string, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			result <- err.Error()
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(4 * time.Second))
		a := make([]byte, 3)
		if _, err = io.ReadFull(c, a); err != nil || a[0] != 5 {
			result <- "bad greeting"
			return
		}
		if _, err = c.Write([]byte{5, 0}); err != nil {
			result <- err.Error()
			return
		}
		b := make([]byte, 10)
		if _, err = io.ReadFull(c, b); err != nil || b[0] != 5 || b[1] != 1 || b[3] != 1 {
			result <- "not pinned IPv4 CONNECT"
			return
		}
		result <- net.IP(b[4:8]).String()
		_, _ = c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
	}()
	client, err := publicGeoClient(nil, listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := client.Transport.(*http.Transport)
	if conn, err := tr.DialContext(ctx, "tcp", "1.1.1.1:443"); err == nil {
		conn.Close()
		t.Fatal("proxy failure unexpectedly dialed destination")
	}
	select {
	case got := <-result:
		if got != "1.1.1.1" {
			t.Fatalf("unexpected SOCKS target %s", got)
		}
	case <-ctx.Done():
		t.Fatal("SOCKS listener was not used")
	}
	for _, addr := range []string{"127.0.0.1:443", "100.64.1.1:443", "10.1.2.3:443", "192.0.2.1:443", "[::1]:443"} {
		if c, e := tr.DialContext(ctx, "tcp", addr); e == nil {
			c.Close()
			t.Fatalf("private target accepted: %s", addr)
		}
	}
	for _, addr := range []string{"1.1.1.1:1080", "localhost:1080", "127.0.0.1:22"} {
		if _, err := publicGeoClient(nil, addr); err == nil {
			t.Fatalf("unsafe SOCKS address accepted: %s", addr)
		}
	}
}
