package api

import (
	"encoding/json"
	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/geodata"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestGeoDataBrowseReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, v []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), v)
	}
	data := field(1, append(field(1, []byte("EXAMPLE")), field(2, field(2, []byte("example.com")))...))
	path := filepath.Join(dir, "geosite.dat")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(apiSupervisor(t), t.TempDir())
	for _, c := range []struct {
		query string
		code  int
	}{{"file=geosite.dat", 200}, {"file=geosite.dat&tag=example", 200}, {"file=../geosite.dat", 400}, {"file=geosite.dat&offset=-1", 400}, {"file=geosite.dat&tag=missing", 422}, {"file=geoip.dat", 404}} {
		rr := httptest.NewRecorder()
		h.mux.ServeHTTP(rr, localGet("/v1/geodata/browse?"+c.query))
		if rr.Code != c.code {
			t.Fatalf("%s: %d %s", c.query, rr.Code, rr.Body)
		}
		if c.code == 200 {
			var page geodata.CategoryPage
			if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil || page.Total != 1 {
				t.Fatalf("%+v %v", page, err)
			}
		}
	}
	rr := httptest.NewRecorder()
	r := localGet("/v1/geodata/browse?file=geosite.dat")
	r.RemoteAddr = "192.0.2.1:1234"
	h.mux.ServeHTTP(rr, r)
	if rr.Code != 403 {
		t.Fatal("nonlocal request accepted")
	}
	if err := os.Symlink(path, filepath.Join(dir, "geoip.dat")); err != nil {
		t.Fatal(err)
	}
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localGet("/v1/geodata/browse?file=geoip.dat"))
	if rr.Code != 404 {
		t.Fatal("symlink accepted")
	}
}
