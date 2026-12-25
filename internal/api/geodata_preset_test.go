package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hydraroute.local/core/internal/compiler"
	hrruntime "hydraroute.local/core/internal/runtime"
	"hydraroute.local/core/internal/xrayapi"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		{"/v1/geodata/preset-update", `{"name":"RU-Block","activate_base":true}`, 400},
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

// A valid handoff is retained across asset-only operations; a broken or
// unfinished subscription transaction remains a hard stop.
func TestGeoPresetPreservesHandoff(t *testing.T) {
	ctx := context.Background()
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
	build := func(key string) []byte {
		data, err := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "pool", Enabled: true, Port: 16231, Strategy: "random", Nodes: []compiler.Node{{Key: key, Outbound: json.RawMessage(`{"protocol":"freedom"}`)}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	now := time.Now()
	tag := compiler.OutboundTag("pool", "old")
	cfg, record, err := prepareSubscriptionHandoff(build("old"), build("new"), "pool", tag, []xrayapi.OutboundStatus{{Tag: tag, Alive: true, LastTryTime: now.Unix(), DelayMS: 1}}, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := sup.Prepare(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := saveHandoffRecords(state, []subscriptionHandoff{*record}); err != nil {
		t.Fatal(err)
	}
	raw := fixturePresetAsset("geosite", "TEST")
	fetch := func(context.Context, string) ([]geodata.PresetAsset, error) { return []geodata.PresetAsset{raw}, nil }
	phase := func(string) {}
	before, err := sup.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	recordsBefore, err := os.ReadFile(filepath.Join(state, "subscription-handoff.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"installed", "unchanged"} {
		if result, e := h.performGeoPreset(ctx, "ru_gov_zapret", phase, fetch); e != nil || result != want {
			t.Fatalf("%s %v", result, e)
		}
	}
	after, err := sup.SnapshotConfig()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("configuration changed", err)
	}
	recordsAfter, err := os.ReadFile(filepath.Join(state, "subscription-handoff.json"))
	if err != nil || !bytes.Equal(recordsBefore, recordsAfter) {
		t.Fatal("handoff metadata changed", err)
	}
	if err := os.WriteFile(filepath.Join(state, subscriptionTxnName), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.performGeoPreset(ctx, "ru_gov_zapret", phase, fetch); err == nil {
		t.Fatal("unfinished transaction accepted")
	}
	if err := os.Remove(filepath.Join(state, subscriptionTxnName)); err != nil {
		t.Fatal(err)
	}
	if err := saveHandoffRecords(state, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.performGeoPreset(ctx, "ru_gov_zapret", phase, fetch); err == nil {
		t.Fatal("orphaned handoff accepted")
	}
}

func fixturePresetAsset(kind, tag string) geodata.PresetAsset {
	field := func(n protowire.Number, v []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), v)
	}
	var item []byte
	if kind == "geoip" {
		item = append(field(1, []byte{192, 0, 2, 0}), protowire.AppendVarint(protowire.AppendTag(nil, 2, protowire.VarintType), 24)...)
	} else {
		item = field(2, []byte("example.test"))
	}
	data := field(1, append(field(1, []byte(tag)), field(2, item)...))
	sum := sha256.Sum256(data)
	return geodata.PresetAsset{Kind: kind, Data: data, SHA256: hex.EncodeToString(sum[:])}
}

func TestGeoPresetLiveHandoffAssetRestart(t *testing.T)   { testGeoPresetLiveAssetRestart(t, false) }
func TestGeoPresetLiveInitialBaseActivation(t *testing.T) { testGeoPresetLiveAssetRestart(t, true) }
func testGeoPresetLiveAssetRestart(t *testing.T, initial bool) {
	binary := os.Getenv("HRCORE_TEST_XRAY")
	if binary == "" {
		t.Skip("isolated real Xray not configured")
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, "geo-assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	oldIP, oldSite := fixturePresetAsset("geoip", "OLD"), fixturePresetAsset("geosite", "OLD")
	for _, a := range []geodata.PresetAsset{oldIP, oldSite} {
		if err := os.WriteFile(filepath.Join(dir, a.Kind+".dat"), a.Data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	marker, _ := json.Marshal(map[string]string{"Name": "Geo-Aggregator", "IP": oldIP.SHA256, "Site": oldSite.SHA256})
	if !initial {
		if err := os.WriteFile(filepath.Join(dir, ".hr-base-source.json"), marker, 0600); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.Remove(filepath.Join(dir, "geoip.dat")); err != nil {
			t.Fatal(err)
		}
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer target.Close()
	listen := func() net.Listener {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	a, b := listen(), listen()
	apiPort, profilePort := a.Addr().(*net.TCPAddr).Port, b.Addr().(*net.TCPAddr).Port
	a.Close()
	b.Close()
	build := func(key string) []byte {
		outbound, _ := json.Marshal(map[string]any{"protocol": "freedom", "settings": map[string]any{"redirect": strings.TrimPrefix(target.URL, "http://")}})
		raw, err := compiler.Compile(compiler.CompileRequest{Profiles: []compiler.Profile{{ID: "pool", Enabled: true, Port: uint16(profilePort), Strategy: "random", Nodes: []compiler.Node{{Key: key, Outbound: outbound}}}}})
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]any
		if err := json.Unmarshal(raw, &config); err != nil {
			t.Fatal(err)
		}
		for _, v := range config["inbounds"].([]any) {
			in := v.(map[string]any)
			if in["tag"] == "hr_api_in" {
				in["port"] = apiPort
			}
		}
		config["observatory"].(map[string]any)["probeUrl"] = target.URL
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	now := time.Now()
	tag := compiler.OutboundTag("pool", "old")
	cfg, record, err := prepareSubscriptionHandoff(build("old"), build("new"), "pool", tag, []xrayapi.OutboundStatus{{Tag: tag, Alive: true, LastTryTime: now.Unix(), DelayMS: 1}}, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := hrruntime.NewSupervisor(binary, filepath.Join(t.TempDir(), "private", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	defer func() { c, d := context.WithTimeout(context.Background(), 5*time.Second); defer d(); _ = sup.Stop(c) }()
	if err := sup.Prepare(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(sup, state)
	defer h.closeWatchlist()
	h.observatoryAddress = fmt.Sprintf("127.0.0.1:%d", apiPort)
	if err := saveHandoffRecords(state, []subscriptionHandoff{*record}); err != nil {
		t.Fatal(err)
	}
	before, err := sup.SnapshotConfig()
	if err != nil {
		t.Fatal(err)
	}
	beforeRecords, err := os.ReadFile(filepath.Join(state, "subscription-handoff.json"))
	if err != nil {
		t.Fatal(err)
	}
	priorPID := sup.Status().PID
	ip, site := fixturePresetAsset("geoip", "NEW"), fixturePresetAsset("geosite", "NEW")
	fetch := func(context.Context, string) ([]geodata.PresetAsset, error) {
		return []geodata.PresetAsset{ip, site}, nil
	}
	result, err := h.performGeoPresetWithMode(ctx, "Geo-Aggregator", initial, func(string) {}, fetch)
	if err != nil || result != "activated" {
		t.Fatalf("activate %s %v", result, err)
	}
	if !sup.Status().Running || sup.Status().PID == priorPID {
		t.Fatal("runtime not restarted")
	}
	after, err := sup.SnapshotConfig()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("prepared Xray config changed")
	}
	afterRecords, err := os.ReadFile(filepath.Join(state, "subscription-handoff.json"))
	if err != nil || !bytes.Equal(beforeRecords, afterRecords) {
		t.Fatal("handoff records changed")
	}
	pending, err := h.activeHandoffs()
	if err != nil || len(pending) != 1 || pending[0].RetainedTag != record.RetainedTag {
		t.Fatal("fallback not retained", err)
	}
	if got, err := geoLocalHash(filepath.Join(dir, "geoip.dat")); err != nil || got != ip.SHA256 {
		t.Fatal("new GeoIP not active", err)
	}
	if got, err := geoLocalHash(filepath.Join(dir, "geosite.dat")); err != nil || got != site.SHA256 {
		t.Fatal("new GeoSite not active", err)
	}
	pid := sup.Status().PID
	if r, e := h.performGeoPreset(ctx, "Geo-Aggregator", func(string) {}, fetch); e != nil || r != "unchanged" || sup.Status().PID != pid {
		t.Fatal("unchanged update restarted runtime", r, e)
	}
}
