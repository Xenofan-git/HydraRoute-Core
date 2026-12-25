package tproxy

import (
	"strings"
	"testing"
)

func TestAgentRequest(t *testing.T) {
	for _, s := range []string{`{"method":"status"}`, `{"method":"disable"}`, `{"method":"enable","config":{"enabled":true,"interface":"eth0","subnet":"192.168.1.0/24","gateway":"192.168.1.1"}}`} {
		if _, e := DecodeAgentRequest([]byte(s)); e != nil {
			t.Fatal(s, e)
		}
	}
	for _, s := range []string{`{"method":"shell","command":"sh"}`, `{"method":"enable"}`, `{"method":"enable","config":{"enabled":false}}`, `{"method":"enable","config":{"enabled":true,"interface":"tailscale0","subnet":"192.168.1.0/24"}}`, `{"method":"status","config":{}}`, `{"method":"disable","path":"/etc/passwd"}`, `{"method":"status"}{}`, `{"method":"status","method":"disable"}`, `{"Method":"status"}`, `{"method":"enable","config":{"enabled":true,"interface":"eth0","subnet":"192.168.1.0/24","port":9999}}`, strings.Repeat(" ", MaxAgentRequest+1)} {
		if _, e := DecodeAgentRequest([]byte(s)); e == nil {
			t.Fatal("unsafe request accepted", s)
		}
	}
}
