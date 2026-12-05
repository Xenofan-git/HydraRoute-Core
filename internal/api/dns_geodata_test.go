package api

import (
	"fmt"
	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/compiler"
	"os"
	"path/filepath"
	"testing"
)

func TestDNSGeoDataLocalAssetRefresh(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	data := field(1, append(field(1, []byte("TEST")), field(2, append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 2), field(2, []byte("example.org"))...))...))
	path := filepath.Join(dir, "geosite.dat")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	c := h.dns.Config()
	c.RuleDNS = map[string][]string{"test": {c.Servers[0].Name}}
	if err := h.dns.Save(c); err != nil {
		t.Fatal(err)
	}
	cfg := compiler.RoutingConfig{Enabled: true, Rules: []compiler.RoutingRule{{ID: "test", Enabled: true, MatchType: "domain", Values: []string{"geosite:test"}}}}
	if err := h.routingStore.Save(cfg); err != nil {
		t.Fatal(err)
	}
	h.reloadDNSRouting()
	if h.dns.Status()["routing_geo_categories"] != 1 {
		t.Fatalf("%v", h.dns.Status())
	}
	if err := os.Rename(path, filepath.Join(dir, "old.dat")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("old.dat", path); err != nil {
		t.Fatal(err)
	}
	h.reloadDNSRouting()
	status := h.dns.Status()
	if status["routing_geo_categories"] != 0 || status["routing_geo_missing"] != 1 {
		t.Fatalf("stale or symlinked index: %v", status)
	}
}

func TestDNSGeoDataIndexesWithoutRuleAssignments(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	var data []byte
	var selectors []string
	for i := 0; i < 25; i++ {
		tag := fmt.Sprintf("test-%d", i)
		item := append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 2), field(2, []byte(fmt.Sprintf("host%d.example", i)))...)
		data = append(data, field(1, append(field(1, []byte(tag)), field(2, item)...))...)
		selectors = append(selectors, "geosite:"+tag)
	}
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), data, 0600); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	defer h.closeWatchlist()
	if len(h.dns.Config().RuleDNS) != 0 {
		t.Fatal("unexpected fixture assignments")
	}
	cfg := compiler.RoutingConfig{Enabled: true, Rules: []compiler.RoutingRule{{ID: "test", Enabled: true, MatchType: "domain", Values: selectors}}}
	if err := h.routingStore.Save(cfg); err != nil {
		t.Fatal(err)
	}
	h.reloadDNSRouting()
	status := h.dns.Status()
	if status["routing_geo_categories"] != 25 || status["routing_geo_missing"] != 0 || status["routing_geo_limited"] != 0 {
		t.Fatal(status)
	}
	cfg.Rules[0].Values = selectors[:2]
	if err := h.routingStore.Save(cfg); err != nil {
		t.Fatal(err)
	}
	h.reloadGeoDataConsumers()
	if h.dns.Status()["routing_geo_categories"] != 2 {
		t.Fatal(h.dns.Status())
	}
}
