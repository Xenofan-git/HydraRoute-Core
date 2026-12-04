package parser

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hydraroute.local/core/internal/compiler"
)

const xdEnc = "mlkem768x25519plus.native.0rtt.XKbaq1BuzJKKKPxZbwgRpn-gYQbnhrYketgezASCL1I"

func xdLink(service string, secrets []string) string {
	raw, _ := json.Marshal(map[string]any{"service": service, "remoteFolder": "fixture-folder", "secrets": secrets})
	q := url.Values{"type": {"xdrive"}, "security": {"tls"}, "encryption": {xdEnc}, "xdrive": {string(raw)}}
	return "vless://" + uuid1 + "@127.0.0.1:443?" + q.Encode() + "#fixture"
}
func TestXDriveCloudCompile(t *testing.T) {
	for _, c := range []struct {
		provider, want string
		secrets        []string
	}{
		{"google-drive", "google-drive", []string{"fixture-id", "fixture-secret", "fixture-refresh"}},
		{"yandex-disk", "template", []string{"fixture-user", "fixture-pass"}},
	} {
		t.Run(c.provider, func(t *testing.T) {
			nodes, err := ParseSubscription("test", xdLink(c.provider, c.secrets))
			if err != nil {
				t.Fatal(err)
			}
			raw := nodes[0].Outbound
			out := decodeOutbound(t, raw)
			ss := out["streamSettings"].(map[string]any)
			xd := ss["xdriveSettings"].(map[string]any)
			if xd["service"] != c.want || ss["network"] != "xdrive" {
				t.Fatal("incorrect cloud transport")
			}
			if ss["tlsSettings"].(map[string]any)["serverName"] != nil {
				t.Fatal("cloud TLS identity overridden")
			}
			if c.provider == "yandex-disk" && !strings.Contains(string(raw), "https://webdav.yandex.ru/") {
				t.Fatal("missing fixed WebDAV template")
			}
			cfg, err := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "cloud", Enabled: true, Port: 16990, MuxEnabled: true, DPIBypass: compiler.DPIBypass{TLSFragmentation: true}, Nodes: []compiler.Node{{Key: nodes[0].CompilerKey(), Outbound: raw}}}}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(cfg), `"multiplex"`) || strings.Contains(string(cfg), `"mux"`) || strings.Contains(string(cfg), `"finalmask"`) {
				t.Fatal("native multiplex or transport isolation incorrect")
			}
			if bin := os.Getenv("HR_XRAY_TEST_BINARY"); bin != "" {
				file := filepath.Join(t.TempDir(), "config.json")
				if err := os.WriteFile(file, cfg, 0600); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(bin, "run", "-test", "-config", file)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("Xray config validation: %v: %s", err, output)
				}
			}
		})
	}
}
func TestXDriveRejectInvalid(t *testing.T) {
	for _, link := range []string{
		xdLink("local", []string{"dummy"}),
		xdLink("template", []string{"dummy"}),
		xdLink("google-drive", []string{"fixture-secret"}),
		strings.Replace(xdLink("yandex-disk", []string{"user", "fixture-pass"}), xdEnc, "none", 1),
		strings.Replace(xdLink("yandex-disk", []string{"user", "fixture-pass"}), "#fixture", "&flow=xtls-rprx-vision#fixture", 1),
		strings.Replace(xdLink("yandex-disk", []string{"user", "fixture-pass"}), "#fixture", "&allowInsecure=true#fixture", 1),
		strings.Replace(xdLink("google-drive", []string{"id", "secret", "refresh"}), "#fixture", "&sni=other.example#fixture", 1),
	} {
		_, err := ParseSubscription("test", link)
		if err == nil {
			t.Fatal("accepted invalid XDrive settings")
		}
		if strings.Contains(err.Error(), "fixture-pass") || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatal("credential leaked in error")
		}
	}
}

func TestReplaceXDriveLinkPreservesIdentity(t *testing.T) {
	old := xdLink("google-drive", []string{"old-id", "old-secret", "old-refresh"})
	next := strings.Replace(xdLink("yandex-disk", []string{"new-user", "new-pass"}), "#fixture", "#new", 1)
	got, err := ReplaceXDriveLink(old, next)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "#fixture") || strings.Contains(got, "old-secret") {
		t.Fatal("replacement failed to preserve identity")
	}
	if _, err := ReplaceXDriveLink("vless://"+uuid1+"@127.0.0.1:443", next); err == nil {
		t.Fatal("non-XDrive source accepted")
	}
}
