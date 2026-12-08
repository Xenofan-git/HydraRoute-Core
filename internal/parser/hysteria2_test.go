package parser

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHysteria2ShareLinks(t *testing.T) {
	links := []string{"hysteria2://secret@edge.example:443?sni=front.example&alpn=h3&insecure=1#same", "hy2://secret@edge.example:443#same"}
	got, err := ParseLinks("quattro", links)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Key.Nth != 1 {
		t.Fatalf("wrong identities: %#v", got)
	}
	var out map[string]any
	if err := json.Unmarshal(got[0].Outbound, &out); err != nil {
		t.Fatal(err)
	}
	if out["protocol"] != "hysteria" {
		t.Fatalf("wrong protocol: %v", out["protocol"])
	}
	stream := out["streamSettings"].(map[string]any)
	if stream["hysteriaSettings"].(map[string]any)["auth"] != "secret" {
		t.Fatal("auth lost")
	}
	if _, exists := stream["tlsSettings"].(map[string]any)["allowInsecure"]; exists {
		t.Fatal("removed Xray allowInsecure field emitted")
	}
	if strings.Contains(got[0].ReferenceURI, "#same") {
		t.Fatal("fragment leaked")
	}
}
func TestHysteria2RejectsUnsupportedAndInvalid(t *testing.T) {
	for _, s := range []string{"hysteria2://@edge.example:443", "hysteria2://secret@edge.example:0", "hysteria2://secret@edge.example:443?insecure=maybe", "hysteria2://secret@edge.example:443?obfs=salamander"} {
		if _, err := ParseLinks("test", []string{s}); err == nil {
			t.Fatal("accepted invalid link")
		}
	}
}

func TestHysteria2Salamander(t *testing.T) {
	for _, scheme := range []string{"hysteria2", "hy2"} {
		t.Run(scheme, func(t *testing.T) {
			raw := scheme + "://auth-secret@edge.example:443?sni=front.example&alpn=h3&insecure=1&obfs=salamander&obfs-password=mask%2B%26%25%20secret#node"
			got, err := ParseLinks("test", []string{raw})
			if err != nil {
				t.Fatal(err)
			}
			out := decodeOutbound(t, got[0].Outbound)
			stream := out["streamSettings"].(map[string]any)
			mask := stream["finalmask"].(map[string]any)["udp"].([]any)
			m := mask[0].(map[string]any)
			if len(mask) != 1 || m["type"] != "salamander" || m["settings"].(map[string]any)["password"] != "mask+&% secret" {
				t.Fatal("Salamander mask or password lost")
			}
			if stream["hysteriaSettings"].(map[string]any)["auth"] != "auth-secret" {
				t.Fatal("Hysteria authentication changed")
			}
			tls := stream["tlsSettings"].(map[string]any)
			if tls["serverName"] != "front.example" || tls["alpn"].([]any)[0] != "h3" {
				t.Fatal("TLS parameters changed")
			}
			if _, ok := tls["allowInsecure"]; ok {
				t.Fatal("TLS verification disabled")
			}
		})
	}
}

func TestHysteria2ObfuscationRejectsInvalidOptions(t *testing.T) {
	for _, query := range []string{
		"obfs=salamander", "obfs=salamander&obfs-password=",
		"obfs-password=mask-secret", "obfs=&obfs-password=mask-secret",
		"obfs=unknown&obfs-password=mask-secret", "obfs=gecko", "obfs=gecko&obfs-password=",
		"obfs=salamander&obfs=salamander&obfs-password=mask-secret",
		"obfs=salamander&OBFS=salamander&obfs-password=mask-secret",
		"obfs=salamander&obfs-password=mask-secret&obfs-password=other",
		"obfs=salamander&obfs-password=mask-secret&OBFS-PASSWORD=other",
		"obfs=salamander&obfs-password=%ZZ",
		"obfs=salamander&obfs-password=mask-secret&unknown=1",
	} {
		_, err := ParseLinks("test", []string{"hysteria2://auth-secret@edge.example:443?" + query})
		if err == nil {
			t.Fatal("accepted invalid Salamander options")
		}
		if strings.Contains(err.Error(), "mask-secret") || strings.Contains(err.Error(), "auth-secret") {
			t.Fatal("credential leaked in error")
		}
	}
}

func TestHysteria2WithoutSalamanderUnchanged(t *testing.T) {
	got, err := ParseLinks("test", []string{"hy2://auth@edge.example:443?alpn=h3"})
	if err != nil {
		t.Fatal(err)
	}
	out := decodeOutbound(t, got[0].Outbound)
	if _, ok := out["streamSettings"].(map[string]any)["finalmask"]; ok {
		t.Fatal("mask added to ordinary Hysteria2")
	}
}

func TestHysteria2Gecko(t *testing.T) {
	for _, scheme := range []string{"hysteria2", "hy2"} {
		raw := scheme + "://auth-secret@edge.example:443?sni=front.example&alpn=h3&insecure=1&obfs=gecko&obfs-password=mask%2B%26%25%20secret#node"
		got, err := ParseLinks("test", []string{raw})
		if err != nil {
			t.Fatal(err)
		}
		out := decodeOutbound(t, got[0].Outbound)
		stream := out["streamSettings"].(map[string]any)
		masks := stream["finalmask"].(map[string]any)["udp"].([]any)
		if len(masks) != 1 {
			t.Fatal("wrong number of UDP masks")
		}
		m := masks[0].(map[string]any)
		settings := m["settings"].(map[string]any)
		if m["type"] != "salamander" || settings["packetSize"] != "512-1200" || settings["password"] != "mask+&% secret" {
			t.Fatal("incorrect Gecko mapping")
		}
		if stream["hysteriaSettings"].(map[string]any)["auth"] != "auth-secret" {
			t.Fatal("authentication changed")
		}
		if _, ok := stream["tlsSettings"].(map[string]any)["allowInsecure"]; ok {
			t.Fatal("TLS verification disabled")
		}
	}
}
