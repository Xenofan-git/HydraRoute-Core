package parser

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseSubscriptionPlainMixedLinks(t *testing.T) {
	body := "\n# generated list\n" + "vless://" + uuid1 + "@edge.example:443#VLESS\r\n" + "socks5://user:pass@proxy.example:1080#SOCKS\n"
	servers, err := ParseSubscription("sub-A", body)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 2 || servers[0].Key.Source != "sub-A" || decodeOutbound(t, servers[1].Outbound)["protocol"] != "socks" {
		t.Fatalf("servers=%#v", servers)
	}
}

func TestParseSubscriptionBase64MixedLinks(t *testing.T) {
	body := "vless://" + uuid1 + "@edge.example:443#VLESS\n" + "https://user:pass@proxy.example:443#HTTPS\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	servers, err := ParseSubscription("sub-B", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 2 || decodeOutbound(t, servers[1].Outbound)["protocol"] != "http" {
		t.Fatalf("servers=%#v", servers)
	}
}

func TestParseSubscriptionBase64WhitespaceAndErrors(t *testing.T) {
	body := "vless://" + uuid1 + "@edge.example:443#VLESS\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	wrapped := strings.Join([]string{encoded[:12], encoded[12:]}, "\n")
	if _, err := ParseSubscription("sub", wrapped); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"", "not-base64!", "a line without scheme", "###"} {
		if _, err := ParseSubscription("sub", input); err == nil {
			t.Errorf("expected error for %q", input)
		}
	}
	if _, err := ParseSubscription("", body); err == nil {
		t.Fatal("expected empty source error")
	}
}

func TestProviderSubscriptionKeepsSupportedLinks(t *testing.T) {
	a := "vless://" + uuid1 + "@edge.example:443#same"
	b := "socks5://proxy.example:1080#same"
	bad := "hysteria2://test@edge.example:443?unknown_option=1#unsupported"
	body := a + "\n" + bad + "\n" + b
	nodes, skipped, err := ParseProviderSubscription("source", body)
	if err != nil || len(nodes) != 2 || skipped != 1 || nodes[0].Key.Nth != 0 || nodes[1].Key.Nth != 1 {
		t.Fatal(len(nodes), skipped, err)
	}
	if _, err := ParseSubscription("source", body); err == nil {
		t.Fatal("manual input accepted invalid entry")
	}
	if _, _, err := ParseProviderSubscription("source", bad); err == nil {
		t.Fatal("all invalid source accepted")
	}
	if _, _, err := ParseProviderSubscription("source", a+"\nnot a link"); err == nil {
		t.Fatal("malformed response accepted")
	}
}

func TestProviderSubscriptionObfuscationMixed(t *testing.T) {
	body := "vless://" + uuid1 + "@edge.example:443#same\n" +
		"hysteria2://auth@edge.example:443?obfs=salamander&obfs-password=mask#same\n" +
		"hy2://auth@edge.example:443?obfs=salamander#invalid\n" +
		"hy2://auth@edge.example:443?obfs=gecko&obfs-password=mask#same\n" +
		"hy2://auth@edge.example:443#plain"
	for _, source := range []string{body, base64.StdEncoding.EncodeToString([]byte(body))} {
		nodes, skipped, err := ParseProviderSubscription("source", source)
		if err != nil || len(nodes) != 4 || skipped != 1 || nodes[0].Key.Nth != 0 || nodes[1].Key.Nth != 1 || nodes[2].Key.Nth != 2 {
			t.Fatalf("mixed subscription: nodes=%d skipped=%d err=%v", len(nodes), skipped, err)
		}
	}
}
