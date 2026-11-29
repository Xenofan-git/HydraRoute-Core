package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/geodata"
)

func TestGeoPresetRequestBoundaries(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), t.TempDir())
	for _, tc := range []struct {
		path, body string
		want       int
	}{
		{"/v1/geodata/preset-update", `{"name":"unknown"}`, 400},
		{"/v1/geodata/preset-update", `{"name":"Geo-Aggregator","url":"https://example.test"}`, 400},
		{"/v1/geodata/preset-update", `{"name":"Geo-Aggregator"}`, 409},
	} {
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, localPost(tc.path, tc.body))
		if w.Code != tc.want {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	r := localPost("/v1/geodata/preset-update", `{"name":"Geo-Aggregator"}`)
	r.Header.Set("Origin", "https://example.test")
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, localGet("/v1/geodata/preset-update?id=unknown"))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestGeoPresetAdditionalImmutableAndUnchanged(t *testing.T) {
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
	field := func(n protowire.Number, v []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), v)
	}
	makeSite := func(tag string) geodata.PresetAsset {
		data := field(1, append(field(1, []byte(tag)), field(2, field(2, []byte("example.test")))...))
		sum := sha256.Sum256(data)
		return geodata.PresetAsset{Kind: "geosite", Data: data, SHA256: hex.EncodeToString(sum[:])}
	}
	old, next := makeSite("OLD"), makeSite("NEW")
	first := func(context.Context, string) ([]geodata.PresetAsset, error) { return []geodata.PresetAsset{old}, nil }
	second := func(context.Context, string) ([]geodata.PresetAsset, error) { return []geodata.PresetAsset{next}, nil }
	phase := func(string) {}
	if result, err := h.performGeoPreset(context.Background(), "ru_gov_zapret", phase, first); err != nil || result != "installed" {
		t.Fatalf("%s %v", result, err)
	}
	if result, err := h.performGeoPreset(context.Background(), "ru_gov_zapret", phase, first); err != nil || result != "unchanged" {
		t.Fatalf("%s %v", result, err)
	}
	if result, err := h.performGeoPreset(context.Background(), "ru_gov_zapret", phase, second); err != nil || result != "installed" {
		t.Fatalf("%s %v", result, err)
	}
	if files := extraGeoList(dir); len(files) != 2 {
		t.Fatal("old version lost")
	}
	wrong := next
	wrong.SHA256 = old.SHA256
	if _, err := h.performGeoPreset(context.Background(), "ru_gov_zapret", phase, func(context.Context, string) ([]geodata.PresetAsset, error) { return []geodata.PresetAsset{wrong}, nil }); err == nil {
		t.Fatal("wrong hash accepted")
	}
}
