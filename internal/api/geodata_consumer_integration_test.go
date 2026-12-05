package api

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/geodata"
	hrruntime "hydraroute.local/core/internal/runtime"
)

// Synthetic assets and an isolated process, no production services or downloads.
func TestGeoDataConsumerGenerationLifecycle(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	root := filepath.Join(state, "geodata")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XRAY_LOCATION_ASSET", filepath.Join(root, "current"))
	field := func(n protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
	}
	number := func(n protowire.Number, v uint64) []byte {
		return protowire.AppendVarint(protowire.AppendTag(nil, n, protowire.VarintType), v)
	}
	site := func(host string) []byte {
		return field(1, append(field(1, []byte("TEST")), field(2, append(number(1, 2), field(2, []byte(host))...))...))
	}
	ip := field(1, append(field(1, []byte("PRIVATE")), field(2, append(field(1, []byte{127, 0, 0, 0}), number(2, 8)...))...))
	sup := apiSupervisor(t)
	if binary := os.Getenv("HRCORE_TEST_XRAY"); binary != "" {
		var err error
		sup, err = hrruntime.NewSupervisor(binary, filepath.Join(dir, "native", "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			_ = sup.Stop(ctx)
		})
	}
	// Configure no listeners or external probes.
	binary, config := sup.Paths()
	raw := []byte(`{"log":{"loglevel":"warning"},"inbounds":[],"outbounds":[{"protocol":"freedom","tag":"direct"}],"routing":{"rules":[{"type":"field","domain":["geosite:test"],"outboundTag":"direct"},{"type":"field","ip":["geoip:private"],"outboundTag":"direct"}]}}`)
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, raw, 0600); err != nil {
		t.Fatal(err)
	}
	check := geodata.XrayCheck{Binary: binary, Config: config}.Check
	store := &geodata.GenerationStore{Root: root}
	first, err := store.Publish(ip, site("old.example"), check)
	if err != nil {
		t.Fatal(err)
	}
	if err = sup.Prepare(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err = sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := NewWithStateDir(sup, state)
	defer h.closeWatchlist()
	c := h.dns.Config()
	c.RuleDNS = map[string][]string{"rule": {c.Servers[0].Name}}
	if err = h.dns.Save(c); err != nil {
		t.Fatal(err)
	}
	cfg := compiler.RoutingConfig{Enabled: true, Port: 16322, DefaultAction: "block", Rules: []compiler.RoutingRule{{ID: "rule", Name: "Rule", Enabled: true, MatchType: "domain", Values: []string{"geosite:test"}, Action: "direct"}}}
	if err = h.routingStore.Save(cfg); err != nil {
		t.Fatal(err)
	}
	assert := func(host, absent string) {
		t.Helper()
		if h.dns.Status()["routing_geo_categories"] != 1 {
			t.Fatalf("DNS index: %v", h.dns.Status())
		}
		conn, err := net.DialTimeout("unix", filepath.Join(state, "watchlist.sock"), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		if _, err = conn.Write([]byte("DUMP\n")); err != nil {
			t.Fatal(err)
		}
		_ = conn.(*net.UnixConn).CloseWrite()
		data, err := io.ReadAll(conn)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), host) || strings.Contains(string(data), absent) {
			t.Fatalf("stale Watchlist: %s", data)
		}
	}
	h.reloadGeoDataConsumers()
	assert("old.example", "new.example")
	healthy := func(ctx context.Context) error {
		if !sup.Status().Running {
			return errors.New("isolated process stopped")
		}
		return ctx.Err()
	}
	next, err := store.Activate(context.Background(), ip, site("new.example"), check, geodata.SupervisorAdapter{Supervisor: sup}, healthy)
	h.reloadGeoDataConsumers()
	if err != nil || next == first {
		t.Fatal(next, err)
	}
	assert("new.example", "old.example")
	calls := 0
	_, err = store.Activate(context.Background(), ip, site("rejected.example"), check, geodata.SupervisorAdapter{Supervisor: sup}, func(ctx context.Context) error {
		calls++
		if calls == 1 {
			return errors.New("injected health failure")
		}
		return healthy(ctx)
	})
	h.reloadGeoDataConsumers()
	if err == nil || calls != 2 {
		t.Fatal("expected rollback", err, calls)
	}
	if current, err := store.Current(); err != nil || current != next {
		t.Fatal(current, err)
	}
	assert("new.example", "rejected.example")
	if err = os.WriteFile(filepath.Join(root, ".current-next"), []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	h.reloadGeoDataConsumers()
	if h.dns.Status()["routing_geo_categories"] != 0 || h.watchlist != nil {
		t.Fatal("unready store published")
	}
	t.Log("PASS committed generation, rollback, DNS index refresh, Watchlist replacement and pending-pointer rejection")
}
