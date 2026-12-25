package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hydraroute.local/core/internal/profiles"
)

func TestGeoDownloadChannelPersistenceAndFailClosed(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, "geo-assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	h := NewWithStateDir(apiSupervisor(t), state)
	path := "/v1/geodata/download-channel"
	call := func(req *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("status %d want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	var c geoDownloadChannel
	if err := json.Unmarshal(call(localGet(path), 200).Body.Bytes(), &c); err != nil || c.Mode != "direct" {
		t.Fatalf("default %v %v", c, err)
	}
	for _, body := range []string{`{"mode":"socks5","profile_id":"missing"}`, `{"mode":"direct","profile_id":"FOREIGN"}`, `{"mode":"socks5","profile_id":"../bad"}`, `{"mode":"socks5","address":"127.0.0.1:1085"}`} {
		call(localPut(path, body), 400)
	}
	pr := profiles.Profile{ID: "FOREIGN", SourceID: "fixture", Enabled: true, Listen: "127.0.0.1", Port: 19876, Links: []string{"fixture"}}
	if err := h.profileStore.Save(pr); err != nil {
		t.Fatal(err)
	}
	req := localPut(path, `{"mode":"socks5","profile_id":"FOREIGN"}`)
	req.Header.Set("Origin", "https://evil.example")
	call(req, 403)
	call(localPut(path, `{"mode":"socks5","profile_id":"FOREIGN"}`), 200)
	f := filepath.Join(state, "geo-catalog", "download-channel.json")
	st, err := os.Stat(f)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("settings not private %v %v", st, err)
	}
	h2 := NewWithStateDir(apiSupervisor(t), state)
	if err := json.Unmarshal(call(localGet(path), 200).Body.Bytes(), &c); err != nil || c.Mode != "socks5" || c.ProfileID != "FOREIGN" {
		t.Fatalf("saved %v %v", c, err)
	}
	if got, e := h2.geoDownloadSOCKS(nil); e == nil || got != "" {
		t.Fatalf("stopped Xray must fail closed: %q %v", got, e)
	}
	call(localPost("/v1/geodata/preset-update", `{"name":"Geo-Aggregator"}`), 409)
	call(localPost("/v1/geodata/install-extra", `{"Name":"fixture","Kind":"geosite","URL":"https://1.1.1.1/test","SHA256":"`+strings.Repeat("0", 64)+`"}`), 409)
	if got, e := h.geoDownloadSOCKS(&geoDownloadChannel{Mode: "direct"}); e == nil || got != "" {
		t.Fatalf("stale expected mode must fail: %q %v", got, e)
	}
	ctx := context.Background()
	if err := h.supervisor.Prepare(ctx, []byte(`{"inbounds":[{"tag":"hr_in_FOREIGN","protocol":"socks","listen":"127.0.0.1","port":19876}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.supervisor.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got, e := h.geoDownloadSOCKS(&geoDownloadChannel{Mode: "socks5", ProfileID: "FOREIGN"}); e != nil || got != "127.0.0.1:19876" {
		t.Fatalf("prepared SOCKS %q %v", got, e)
	}
	pr.Port = 19877
	if err := h.profileStore.Save(pr); err != nil {
		t.Fatal(err)
	}
	if got, e := h.geoDownloadSOCKS(nil); e == nil || got != "" {
		t.Fatalf("stale prepared port: %q %v", got, e)
	}
	if err := h.profileStore.Delete("FOREIGN"); err != nil {
		t.Fatal(err)
	}
	if got, e := h.geoDownloadSOCKS(nil); e == nil || got != "" {
		t.Fatalf("deleted profile: %q %v", got, e)
	}
	call(localPut(path, `{"mode":"direct"}`), 200)
	if got, e := h.geoDownloadSOCKS(nil); e != nil || got != "" {
		t.Fatalf("direct %q %v", got, e)
	}
	if err := os.Chmod(f, 0644); err != nil {
		t.Fatal(err)
	}
	if got, e := h.geoDownloadSOCKS(nil); e == nil || got != "" {
		t.Fatalf("unsafe file silently direct: %q %v", got, e)
	}
}
