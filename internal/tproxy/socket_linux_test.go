//go:build linux

package tproxy

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentUnixPeerAndBoundedRequest(t *testing.T) {
	for _, allow := range []bool{true, false} {
		t.Run(map[bool]string{true: "authorized", false: "unauthorized"}[allow], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "test.sock")
			l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			uid := uint32(os.Getuid())
			if !allow {
				uid++
			}
			calls := make(chan AgentRequest, 2)
			done := make(chan error, 1)
			go func() {
				done <- ServeAgent(ctx, l, uid, func(ctx context.Context, r AgentRequest) AgentResponse {
					calls <- r
					return AgentResponse{OK: true, Available: true}
				})
			}()
			request := func(s string) (AgentResponse, error) {
				c, e := net.Dial("unix", path)
				if e != nil {
					return AgentResponse{}, e
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(4 * time.Second))
				_, e = c.Write([]byte(s))
				if e != nil {
					return AgentResponse{}, e
				}
				var v AgentResponse
				e = json.NewDecoder(c).Decode(&v)
				return v, e
			}
			r, e := request("{\"method\":\"status\"}\n")
			if allow {
				if e != nil || !r.OK {
					t.Fatal(r, e)
				}
				select {
				case x := <-calls:
					if x.Method != "status" {
						t.Fatal(x)
					}
				case <-time.After(time.Second):
					t.Fatal("not called")
				}
				r, e = request("{\"method\":\"disable\",\"command\":\"bad\"}\n")
				if e != nil || r.OK {
					t.Fatal(r, e)
				}
				if _, e = request(strings.Repeat("x", MaxAgentRequest+20) + "\n"); e == nil {
					t.Fatal("oversize accepted")
				}
			} else if e == nil || r.OK {
				t.Fatal("unauthorized accepted", r, e)
			}
			select {
			case x := <-calls:
				t.Fatal("unexpected call", x)
			default:
			}
			cancel()
			select {
			case e := <-done:
				if e != nil {
					t.Fatal(e)
				}
			case <-time.After(time.Second):
				t.Fatal("not stopped")
			}
		})
	}
}
