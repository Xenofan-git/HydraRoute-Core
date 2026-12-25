package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hydraroute.local/core/internal/compiler"
)

func TestGeoDeleteExtraProtectsBaseAndReferencedFiles(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, "geo-assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	sup := apiSupervisor(t)
	h := NewWithStateDir(sup, state)
	a := "hr-geoip-Geo-Aggregator-" + strings.Repeat("a", 64) + ".dat"
	b := "hr-geosite-Geo-Aggregator-" + strings.Repeat("b", 64) + ".dat"
	other := "hr-geosite-Other-" + strings.Repeat("c", 64) + ".dat"
	names := []string{a, b, other, "geoip.dat", "geosite.dat"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	req := func(files []string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"files": files})
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, localPost("/v1/geodata/delete-extra", string(body)))
		if w.Code != want {
			t.Fatalf("%d want %d: %s", w.Code, want, w.Body)
		}
	}
	req([]string{"geoip.dat"}, 400)
	req([]string{"../geoip.dat"}, 400)
	req([]string{a, a}, 400)
	req([]string{a, other}, 400)
	cfg := compiler.RoutingConfig{Rules: []compiler.RoutingRule{{ID: "r", Name: "saved disabled rule", Enabled: false, MatchType: "domain", Values: []string{"ext:" + b + ":test"}, Action: "direct"}}}
	if err := h.routingStore.Save(cfg); err != nil {
		t.Fatal(err)
	}
	assets := extraGeoList(dir)
	if h.annotateGeoDeletion(assets) {
		t.Fatal("external reference is not base reference")
	}
	for _, asset := range assets {
		if asset.Name == b && (asset.Deletable || asset.DeleteReason != "Категории используются в правилах") {
			t.Fatalf("used category must be protected: %+v", asset)
		}
		if asset.Name == a && !asset.Deletable {
			t.Fatalf("unused file should be deletable: %+v", asset)
		}
	}
	cfg.Rules[0].Values = append(cfg.Rules[0].Values, "geosite:vk")
	if err := h.routingStore.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if !h.annotateGeoDeletion(nil) {
		t.Fatal("standard source reference must be detected even with no extras")
	}
	req([]string{a, b}, 409)
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatal(n, err)
		}
	}
	if err := h.routingStore.Save(compiler.RoutingConfig{}); err != nil {
		t.Fatal(err)
	}
	prepared, _ := json.Marshal(map[string]any{"routing": map[string]any{"rules": []any{map[string]any{"domain": []string{"ext:" + b + ":test"}}}}})
	if err := sup.Prepare(context.Background(), prepared); err != nil {
		t.Fatal(err)
	}
	req([]string{a, b}, 409)
	if err := sup.Prepare(context.Background(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	req([]string{a, "hr-geosite-Geo-Aggregator-" + strings.Repeat("d", 64) + ".dat"}, 409)
	req([]string{a, b}, 200)
	for _, n := range []string{a, b} {
		if _, err := os.Stat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Fatal(n, err)
		}
	}
	for _, n := range []string{other, "geoip.dat", "geosite.dat"} {
		data, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || string(data) != n {
			t.Fatal(n, err)
		}
	}
}

func TestGeoDeleteExtraRejectsCrossOrigin(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), t.TempDir())
	r := localPost("/v1/geodata/delete-extra", `{"files":["geoip.dat"]}`)
	r.Header.Set("Origin", "https://example.test")
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
