package api

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeoDataCatalogPersistenceAndGuards(t *testing.T) {
	dir := t.TempDir()
	h := NewWithStateDir(apiSupervisor(t), dir)
	path := "/v1/geodata/catalog"
	call := func(body string, want int) {
		t.Helper()
		r := localPut(path, body)
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	good := `{"sources":[{"name":"Example","geosite_url":"https://example.org/geosite.dat"}]}`
	call(good, 200)
	for _, bad := range []string{
		`{"sources":[{"name":"Example","geosite_url":"http://example.org/data"}]}`,
		`{"sources":[{"name":"Example","geosite_url":"https://127.0.0.1/data"}]}`,
		`{"sources":[{"name":"Example","geosite_url":"https://example.org/data?token=secret"}]}`,
		`{"sources":[{"name":"Example","geosite_url":"https://example.org/data","geosite_sha256":"bad"}]}`,
		`{"sources":[{"name":"Example","geosite_url":"https://example.org/data"},{"name":"example","geosite_url":"https://example.org/other"}]}`,
	} {
		call(bad, 400)
	}
	r := localPut(path, good)
	r.Header.Set("Origin", "https://foreign.example")
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	// A fresh server reads saved metadata, without network access or runtime changes.
	h2 := NewWithStateDir(apiSupervisor(t), dir)
	w = httptest.NewRecorder()
	h2.mux.ServeHTTP(w, localGet(path))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "https://example.org/geosite.dat") {
		t.Fatal(w.Code, w.Body.String())
	}
	st, err := os.Stat(filepath.Join(dir, "geo-catalog", "sources.json"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("catalog permissions", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "geodata", "current")); !os.IsNotExist(err) {
		t.Fatal("catalog changed active GeoData")
	}
	call(`{"sources":[]}`, 200)
}
