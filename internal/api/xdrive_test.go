package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"hydraroute.local/core/internal/profiles"
)

func TestXDriveProfileReplacementAndRedactedMetadata(t *testing.T) {
	makeLink := func(service, name string, secrets []string) string {
		xd, _ := json.Marshal(map[string]any{"service": service, "remoteFolder": "fixture", "secrets": secrets})
		q := url.Values{"type": {"xdrive"}, "security": {"tls"}, "encryption": {"mlkem768x25519plus.native.0rtt.XKbaq1BuzJKKKPxZbwgRpn-gYQbnhrYketgezASCL1I"}, "xdrive": {string(xd)}}
		return "vless://00000000-0000-4000-8000-000000000001@127.0.0.1:443?" + q.Encode() + "#" + name
	}
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	p := profiles.Profile{ID: "cloud", SourceID: "src", Enabled: false, Port: 16990, Links: []string{makeLink("google-drive", "old", []string{"test-id", "old-secret", "old-refresh"})}}
	if err := h.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localGet("/v1/profiles"))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"xdrive_editable":true`) || strings.Contains(rr.Body.String(), "old-secret") {
		t.Fatal("incorrect XDrive metadata")
	}
	next := makeLink("yandex-disk", "new", []string{"test-user", "new-secret"})
	b, _ := json.Marshal(map[string]any{"id": "cloud", "xdrive_link": next})
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPut("/v1/profiles", string(b)))
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "new-secret") {
		t.Fatalf("XDrive replacement status %d", rr.Code)
	}
	got, err := h.profileStore.Get("cloud")
	if err != nil || len(got.Links) != 1 || !strings.HasSuffix(got.Links[0], "#old") || !strings.Contains(got.Links[0], "new-secret") {
		t.Fatal("incorrect stored replacement")
	}
}
