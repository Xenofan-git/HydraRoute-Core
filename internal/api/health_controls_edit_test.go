package api

import (
	"context"
	"encoding/json"
	"hydraroute.local/core/internal/health"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEditableHealthControlsPersistAndProbe(t *testing.T) {
	dir := t.TempDir()
	s := NewWithStateDir(apiSupervisor(t), dir)
	save := func(server *Server, cfg health.Settings) {
		t.Helper()
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		server.mux.ServeHTTP(w, localPut("/v1/health/settings", string(b)))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	cfg := s.healthMonitor.Settings()
	entries := health.Controls()
	// Delete a built-in, edit a built-in with the same ID, and add a new entry.
	entries = entries[1:]
	entries[0].Name = "Edited DNS"
	entries[0].Host = "1.1.1.1"
	entries[0].TLSName = "cloudflare-dns.com"
	entries = append(entries, health.Control{ID: "custom-site", Name: "Added", Protocol: "HTTPS", Host: "example.org"})
	cfg.ControlCatalog, _ = health.NewCatalog(entries)
	cfg.ControlIDs = entries[0].ID + ",custom-site"
	save(s, cfg)
	reload := NewWithStateDir(apiSupervisor(t), dir)
	stored := reload.healthMonitor.Settings()
	if stored != cfg {
		t.Fatal("settings changed on reload")
	}
	w := httptest.NewRecorder()
	reload.mux.ServeHTTP(w, localGet("/v1/health/settings"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"control_catalog":[`) || strings.Contains(w.Body.String(), `"id":"yandex-doh"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	// The real WAN control selector receives the edited/custom endpoints.
	checked := make(chan health.Control, 2)
	reload.wanControlProbe = func(_ context.Context, c health.Control) bool { checked <- c; return false }
	reload.runWANCheck(context.Background(), stored)
	got := map[string]health.Control{}
	for i := 0; i < 2; i++ {
		select {
		case c := <-checked:
			got[c.ID] = c
		default:
			t.Fatal("missing selected check")
		}
	}
	if got[entries[0].ID].Host != "1.1.1.1" || got["custom-site"].Host != "example.org" {
		t.Fatal(got)
	}
	// Older clients without a catalog field must not recreate deleted resources.
	legacy := stored
	legacy.ControlCatalog = ""
	legacy.IntervalSeconds = 31
	save(reload, legacy)
	if reload.healthMonitor.Settings().ControlCatalog != stored.ControlCatalog {
		t.Fatal("legacy save reset catalog")
	}
	// All resources can be removed only when direct WAN monitoring is disabled.
	cfg = reload.healthMonitor.Settings()
	cfg.Enabled = false
	cfg.WANEnabled = false
	cfg.AdaptiveEnabled = false
	cfg.ControlIDs = ""
	cfg.ControlCatalog, _ = health.NewCatalog(nil)
	save(reload, cfg)
	empty := NewWithStateDir(apiSupervisor(t), dir)
	list, err := empty.healthMonitor.Settings().ControlCatalog.Entries()
	if err != nil || len(list) != 0 || empty.healthMonitor.Settings().Enabled {
		t.Fatal(list, err)
	}
}
