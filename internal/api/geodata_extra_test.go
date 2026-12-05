package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestExtraGeoDataInstallAndBrowse(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, "geo-assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, v []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), v)
	}
	entry := func(item []byte) []byte { return field(1, append(field(1, []byte("SAME")), field(2, item)...)) }
	ip := entry(append(field(1, []byte{192, 0, 2, 0}), protowire.AppendVarint(protowire.AppendTag(nil, 2, protowire.VarintType), 24)...))
	site := entry(field(2, []byte("example.test")))
	for name, data := range map[string][]byte{"geoip.dat": ip, "geosite.dat": site} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := NewWithStateDir(apiSupervisor(t), state)
	upload := func(name, kind string, data []byte, expect int) extraGeoAsset {
		r := httptest.NewRequest(http.MethodPost, "/v1/geodata/install-extra?name="+name+"&kind="+kind, bytes.NewReader(data))
		r.Host = "127.0.0.1:17890"
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		if w.Code != expect {
			t.Fatalf("upload %d: %s", w.Code, w.Body)
		}
		var a extraGeoAsset
		if expect == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	upload("Wrong", "geoip", site, 422)
	upload("Wrong", "geosite", ip, 422)
	upload("..", "geoip", ip, 400)
	a := upload("RU-Block", "geoip", ip, 200)
	b := upload("RU-Block", "geosite", site, 200)
	if a.Name == b.Name || a.Kind != "geoip" || b.Kind != "geosite" || a.Tags != 1 || b.Tags != 1 {
		t.Fatalf("%+v %+v", a, b)
	}
	if again := upload("RU-Block", "geoip", ip, 200); again.Name != a.Name {
		t.Fatal("not idempotent")
	}
	for _, v := range []extraGeoAsset{a, b} {
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, localGet("/v1/geodata/browse?file="+v.Name+"&tag=same"))
		if w.Code != 200 {
			t.Fatalf("browse %d: %s", w.Code, w.Body)
		}
		var page struct{ Items []string }
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 {
			t.Fatalf("%+v %v", page, err)
		}
		want := "keyword:example.test"
		if v.Kind == "geoip" {
			want = "192.0.2.0/24"
		}
		if page.Items[0] != want {
			t.Fatalf("wrong type: %+v", page)
		}
	}
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, localGet("/v1/geodata/status"))
	var status geoDataStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || !status.Ready || !status.ExtraInstallReady || len(status.ExtraAssets) != 2 {
		t.Fatalf("%+v %v", status, err)
	}
	for _, asset := range status.ExtraAssets {
		if !asset.Available || asset.Error != "" || asset.Tags != 1 {
			t.Fatalf("healthy file unavailable: %+v", asset)
		}
	}
	// Same-size corruption with the original modification time must be detected.
	path := filepath.Join(dir, a.Name)
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), ip...)
	bad[len(bad)-1] ^= 1
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, original.ModTime(), original.ModTime()); err != nil {
		t.Fatal(err)
	}
	readStatus := func() geoDataStatusResponse {
		t.Helper()
		rr := httptest.NewRecorder()
		h.mux.ServeHTTP(rr, localGet("/v1/geodata/status"))
		var st geoDataStatusResponse
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &st) != nil {
			t.Fatalf("status %d: %s", rr.Code, rr.Body)
		}
		return st
	}
	status = readStatus()
	if !status.Ready || len(status.ExtraAssets) != 2 {
		t.Fatalf("base readiness or inventory changed: %+v", status)
	}
	for _, asset := range status.ExtraAssets {
		if asset.Name == a.Name {
			if asset.Available || asset.Error != "database checksum mismatch" || asset.Tags != 0 {
				t.Fatalf("corruption not reported: %+v", asset)
			}
		} else if !asset.Available {
			t.Fatalf("unrelated file disabled: %+v", asset)
		}
	}
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localGet("/v1/geodata/browse?file="+a.Name+"&tag=same"))
	if rr.Code != 422 {
		t.Fatalf("corrupt browse returned %d", rr.Code)
	}
	upload("RU-Block", "geoip", ip, 422)
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, bad) {
		t.Fatal("damaged file silently overwritten")
	}
	if err := os.WriteFile(path, ip, 0600); err != nil {
		t.Fatal(err)
	}
	for _, asset := range readStatus().ExtraAssets {
		if !asset.Available || asset.Error != "" || asset.Tags != 1 {
			t.Fatalf("restored file unavailable: %+v", asset)
		}
	}
	for name, want := range map[string][]byte{"geoip.dat": ip, "geosite.dat": site} {
		got, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil || !bytes.Equal(got, want) {
			t.Fatal("base file changed")
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/geodata/install-extra?name=Bad&kind=geoip", bytes.NewReader(ip))
	r.Host = "127.0.0.1:17890"
	r.RemoteAddr = "192.0.2.1:12345"
	r.Header.Set("Content-Type", "application/octet-stream")
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("nonlocal upload accepted")
	}
}
