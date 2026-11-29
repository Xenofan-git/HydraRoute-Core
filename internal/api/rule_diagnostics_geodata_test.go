package api

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/compiler"
)

func TestDiagnosticGeoExpansionsLocalAssets(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	item := append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 2), field(2, []byte("example.test"))...)
	data := field(1, append(field(1, []byte("TEST")), field(2, item)...))
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), data, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	cfg := compiler.RoutingConfig{Enabled: true, Rules: []compiler.RoutingRule{
		{ID: "a", Name: "a", Enabled: true, MatchType: "domain", Values: []string{"geosite:test"}, Action: "direct"},
		{ID: "b", Name: "b", Enabled: true, MatchType: "domain", Values: []string{"full:a.example.test"}, Action: "block"},
		{ID: "c", Name: "c", Enabled: true, MatchType: "ip", Values: []string{"geoip:missing"}, Action: "block"},
	}}
	got := compiler.AnalyzeRoutingRulesWithGeo(cfg, h.diagnosticGeoExpansions(cfg))
	if got.GeoExpanded != 1 || len(got.GeoUnresolved) != 1 || got.GeoUnresolved[0] != "geoip:missing" || len(got.Findings) != 1 {
		t.Fatal(got)
	}
	if err := os.Rename(filepath.Join(dir, "geosite.dat"), filepath.Join(dir, "other.dat")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "other.dat"), filepath.Join(dir, "geosite.dat")); err != nil {
		t.Fatal(err)
	}
	got = compiler.AnalyzeRoutingRulesWithGeo(cfg, h.diagnosticGeoExpansions(cfg))
	if got.GeoExpanded != 0 || len(got.GeoUnresolved) != 2 || len(got.Findings) != 0 {
		t.Fatal(got)
	}
}

func TestDiagnosticExternalGeoReferences(t *testing.T) {
	for _, v := range []string{"ext:../outside.dat:tag", "ext:/outside.dat:tag", "ext:a/b.dat:tag", "ext:.hidden.dat:tag", "ext:file.txt:tag", "ext:geoip.dat:tag", "ext:file.dat:", "ext:file.dat:tag:extra"} {
		if _, ok := diagnosticGeoReference(v); ok {
			t.Fatal("unsafe or unsupported reference", v)
		}
	}
	sel, ok := diagnosticGeoReference("ext:user-list.dat:test@one")
	if !ok || sel.file != "user-list.dat" || sel.kind != "geosite.dat" || sel.selector != "test@one" {
		t.Fatal(sel, ok)
	}
}
func TestDiagnosticExternalGeoExpansions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	entry := func(domain string) []byte {
		item := append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 2), field(2, []byte(domain))...)
		item = append(item, field(3, field(1, []byte("one")))...)
		return field(1, append(field(1, []byte("TEST")), field(2, item)...))
	}
	for file, domain := range map[string]string{"geosite.dat": "example.test", "custom-a.dat": "a.example.test", "custom-b.dat": "unrelated.test"} {
		if err := os.WriteFile(filepath.Join(dir, file), entry(domain), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "custom-a.dat"), filepath.Join(dir, "custom-c.dat")); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	cfg := compiler.RoutingConfig{Enabled: true}
	for i, v := range []string{"geosite:test", "ext:custom-a.dat:test@one", "ext:custom-b.dat:test", "ext:custom-c.dat:test", "ext:custom-d.dat:test"} {
		cfg.Rules = append(cfg.Rules, compiler.RoutingRule{ID: fmt.Sprint(i), Name: v, Enabled: true, MatchType: "domain", Values: []string{v}, Action: "direct"})
	}
	report := compiler.AnalyzeRoutingRulesWithGeo(cfg, h.diagnosticGeoExpansions(cfg))
	if report.GeoExpanded != 3 || len(report.GeoUnresolved) != 2 || len(report.Findings) != 1 || report.Findings[0].EarlierPosition != 1 || report.Findings[0].LaterPosition != 2 {
		t.Fatal(report)
	}
	// A fifth custom filename is outside the per-request limit.
	if err := os.WriteFile(filepath.Join(dir, "custom-e.dat"), entry("a.example.test"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Rules = append(cfg.Rules, compiler.RoutingRule{ID: "5", Name: "fifth", Enabled: true, MatchType: "domain", Values: []string{"ext:custom-e.dat:test"}, Action: "block"})
	got := h.diagnosticGeoExpansions(cfg)
	if len(got) != 3 || got["ext:custom-e.dat:test"] != nil {
		t.Fatal(got)
	}
	if readDiagnosticAsset(dir, "custom-a.dat", 1) != nil || readDiagnosticAsset(dir, "../custom-a.dat", 1<<20) != nil {
		t.Fatal("invalid file read")
	}
}

func TestDiagnosticGeoTwentyFiveCategories(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	var data []byte
	var vals []string
	for i := 0; i < 25; i++ {
		tag := fmt.Sprintf("tag%d", i)
		item := append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 2), field(2, []byte(fmt.Sprintf("host%d.example", i)))...)
		data = append(data, field(1, append(field(1, []byte(tag)), field(2, item)...))...)
		vals = append(vals, "geosite:"+tag)
	}
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), data, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	defer h.closeWatchlist()
	cfg := compiler.RoutingConfig{Enabled: true, Rules: []compiler.RoutingRule{{ID: "a", Enabled: true, MatchType: "domain", Values: append(vals, "geosite:missing"), Action: "direct"}}}
	expanded, reasons := h.diagnosticGeoExpansionsDetailed(cfg)
	report := compiler.AnalyzeRoutingRulesWithGeo(cfg, expanded)
	if report.GeoExpanded != 25 || len(report.GeoUnresolved) != 1 || reasons["geosite:missing"] != "missing_or_empty" {
		t.Fatal(report, reasons)
	}
}
