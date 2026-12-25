//go:build linux

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/tproxy"
)

func TestTProxyDefaultAndOriginGuard(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), t.TempDir())
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localGet("/v1/tproxy"))
	var v tproxyView
	if e := json.Unmarshal(rr.Body.Bytes(), &v); e != nil || rr.Code != 200 || v.Enabled || v.Available || v.Prepared {
		t.Fatal(rr.Code, v, e)
	}
	calls := 0
	h.tproxyCall = func(context.Context, tproxy.AgentRequest) (tproxy.AgentResponse, error) {
		calls++
		return tproxy.AgentResponse{OK: true, Available: true}, nil
	}
	req := localPut("/v1/tproxy", `{"enabled":true,"interface":"eth0","subnet":"192.168.1.0/24"}`)
	req.Header.Set("Origin", "https://evil.example")
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, req)
	if rr.Code != 403 || calls != 0 {
		t.Fatal(rr.Code, calls)
	}
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPut("/v1/tproxy", `{"enabled":true,"command":"bad"}`))
	if rr.Code != 400 || calls != 0 {
		t.Fatal(rr.Code, calls)
	}
	rr = httptest.NewRecorder()
	h.mux.ServeHTTP(rr, localPut("/v1/tproxy", `{"enabled":false}`))
	if rr.Code != 200 || calls != 2 {
		t.Fatal(rr.Code, calls, rr.Body.String())
	}
}
func TestTProxyManagedTransitionPreservesSharedPolicy(t *testing.T) {
	sup := apiSupervisor(t)
	h := NewWithStateDir(sup, filepath.Join(t.TempDir(), "state"))
	ctx := context.Background()
	if e := h.profileStore.Save(profiles.Profile{ID: "foreign", SourceID: "providerA", Enabled: true, Port: 16140, Links: []string{"vless://00000000-0000-4000-8000-000000000001@edge.example:443#edge"}}); e != nil {
		t.Fatal(e)
	}
	routing := compiler.RoutingConfig{Enabled: true, Port: 16141, DefaultAction: "block"}
	if e := h.routingStore.Save(routing); e != nil {
		t.Fatal(e)
	}
	if _, e := h.refreshProfilesCachedLocked(ctx); e != nil {
		t.Fatal(e)
	}
	if e := sup.Start(ctx); e != nil {
		t.Fatal(e)
	}
	before, e := sup.SnapshotConfig()
	if e != nil || preparedTProxy(before) {
		t.Fatal(e)
	}
	var active *tproxy.Config
	rejectPreflight := true
	enables := 0
	disables := 0
	h.tproxyCall = func(_ context.Context, r tproxy.AgentRequest) (tproxy.AgentResponse, error) {
		switch r.Method {
		case "status":
			return tproxy.AgentResponse{OK: true, Available: true, Enabled: active != nil, Config: active}, nil
		case "preflight":
			if rejectPreflight {
				return tproxy.AgentResponse{}, fmt.Errorf("conflicting M-UI TProxy")
			}
		case "enable":
			active = r.Config
			enables++
		case "disable":
			active = nil
			disables++
		default:
			t.Fatal("unexpected method", r.Method)
		}
		return tproxy.AgentResponse{OK: true, Available: true, Enabled: active != nil, Config: active}, nil
	}
	cfg := tproxy.Config{Enabled: true, Interface: "eth0", Subnet: "192.168.1.0/24"}
	if e := h.setTProxyLocked(ctx, cfg); e == nil {
		t.Fatal("preflight conflict accepted")
	}
	if h.transparentProxy || enables != 0 {
		t.Fatal("preflight modified state")
	}
	// Mock the reserved local listener for this API transaction unit test.
	// The native Xray data path is tested separately in an isolated namespace.
	l, e := net.Listen("tcp", "127.0.0.1:17993")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	rejectPreflight = false
	if e := h.setTProxyLocked(ctx, cfg); e != nil {
		t.Fatal(e)
	}
	after, e := sup.SnapshotConfig()
	if e != nil || !preparedTProxy(after) || enables != 1 {
		t.Fatal("managed transparent config not applied", e, enables)
	}
	if _, e := h.refreshProfilesCachedLocked(ctx); e != nil {
		t.Fatal(e)
	}
	rebuilt, e := sup.SnapshotConfig()
	if e != nil || !preparedTProxy(rebuilt) {
		t.Fatal("refresh lost TProxy", e)
	}
	if e := h.setTProxyLocked(ctx, tproxy.Config{}); e != nil {
		t.Fatal(e)
	}
	end, e := sup.SnapshotConfig()
	if e != nil || preparedTProxy(end) || disables != 1 {
		t.Fatal("TProxy not removed", e, disables)
	}
	if c, _, e := h.routingStore.Load(); e != nil || !c.Enabled || c.Port != routing.Port {
		t.Fatal("shared policy changed", e)
	}
}

func TestTProxyDisableRecoversUnknownAgentStatus(t *testing.T) {
	h := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	calls := 0
	h.tproxyCall = func(_ context.Context, r tproxy.AgentRequest) (tproxy.AgentResponse, error) {
		calls++
		if r.Method == "disable" {
			return tproxy.AgentResponse{OK: true, Available: true}, nil
		}
		return tproxy.AgentResponse{}, fmt.Errorf("interrupted transaction")
	}
	if e := h.setTProxyLocked(context.Background(), tproxy.Config{}); e != nil || calls != 1 {
		t.Fatal("recovery request blocked", e, calls)
	}
}
