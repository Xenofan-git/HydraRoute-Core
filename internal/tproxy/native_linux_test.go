//go:build linux

package tproxy

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
)

func TestNativeOwnershipFingerprint(t *testing.T) {
	a := []byte(`{"nftables":[{"metainfo":{"version":"1"}},{"table":{"family":"inet","name":"hrcore_tproxy_v1","comment":"HydraRoute Core TProxy v1","handle":1}},{"rule":{"family":"inet","table":"hrcore_tproxy_v1","chain":"test","handle":2,"expr":[{"counter":{"packets":1,"bytes":100}},{"accept":null}]}}]}`)
	b := []byte(strings.ReplaceAll(strings.ReplaceAll(string(a), `"packets":1,"bytes":100`, `"packets":999,"bytes":10000`), `"handle":2`, `"handle":50`))
	da, e := ownedNFTDigest(a)
	if e != nil {
		t.Fatal(e)
	}
	db, e := ownedNFTDigest(b)
	if e != nil || da != db {
		t.Fatal("counter/handle change changed ownership", da, db, e)
	}
	changed := []byte(strings.ReplaceAll(string(b), `"accept":null`, `"drop":null`))
	dc, e := ownedNFTDigest(changed)
	if e != nil || dc == da {
		t.Fatal("semantic change missed", e)
	}
	bad := []byte(strings.ReplaceAll(string(a), Owner, "foreign"))
	if _, e = ownedNFTDigest(bad); e == nil {
		t.Fatal("foreign owner accepted")
	}
}
func TestNativeKernelIsolated(t *testing.T) {
	if os.Getenv("HR_TPROXY_ISOLATED_NETNS") != "1" {
		t.Skip("requires disposable network namespace")
	}
	// Caller creates a brand-new network namespace with no physical interfaces.
	// Extra guard: never run against a host with any Ethernet/other real interface.
	ifaces, e := net.Interfaces()
	if e != nil {
		t.Fatal(e)
	}
	for _, i := range ifaces {
		if i.Name != "lo" {
			t.Fatalf("test needs empty netns, found %s", i.Name)
		}
	}
	ctx := context.Background()
	k := NewNativeKernel()
	for _, args := range [][]string{{"link", "set", "lo", "up"}, {"link", "add", "hrtest0", "type", "dummy"}, {"addr", "add", "192.168.55.1/24", "dev", "hrtest0"}, {"link", "set", "hrtest0", "up"}} {
		if e := k.apply(ctx, "ip", args...); e != nil {
			t.Fatal(args, e)
		}
	}
	c := Config{Enabled: true, Interface: "hrtest0", Subnet: "192.168.55.0/24"}
	onearm := c
	onearm.Gateway = "192.168.55.254"
	if err := os.WriteFile("/proc/sys/net/ipv4/conf/hrtest0/send_redirects", []byte("1"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := k.Preflight(ctx, onearm); err == nil || !strings.Contains(err.Error(), "send_redirects") {
		t.Fatal("unsafe redirects not rejected", err)
	}
	for _, device := range []string{"all", "hrtest0"} {
		if err := os.WriteFile("/proc/sys/net/ipv4/conf/"+device+"/send_redirects", []byte("0"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.Preflight(ctx, onearm); err != nil {
		t.Fatal("safe one-arm preflight rejected", err)
	}
	if e := k.apply(ctx, "nft", "add", "table", "inet", "mui_fusion_tproxy_v1"); e != nil {
		t.Fatal(e)
	}
	if e := k.Preflight(ctx, c); e == nil {
		t.Fatal("conflicting M-UI table accepted")
	}
	if e := k.apply(ctx, "nft", "delete", "table", "inet", "mui_fusion_tproxy_v1"); e != nil {
		t.Fatal(e)
	}
	s, e := k.Install(ctx, c)
	if e != nil {
		t.Fatal("native install", e)
	}
	if s.NFT == "" || s.Rule == "" || s.Route == "" {
		t.Fatal("missing fingerprint", s)
	}
	if e := k.Preflight(ctx, c); e == nil {
		t.Fatal("duplicate allowed")
	}
	bad := s
	bad.NFT = "not-owned"
	if e := k.Remove(ctx, bad); e == nil {
		t.Fatal("unowned removal allowed")
	}
	if live, e := k.Owned(ctx); e != nil || live != s {
		t.Fatal("unexpected change", live, e)
	}
	if e := k.Remove(ctx, s); e != nil {
		t.Fatal("native removal", e)
	}
	if e := k.Preflight(ctx, c); e != nil {
		t.Fatal("not clean after removal", e)
	}
	// Interrupt between the route and rule. Only the durably recorded route
	// may be removed; a foreign reserved object must block recovery.
	var recorded KernelSnapshot
	injected := &NativeKernel{run: func(ctx context.Context, name string, args []string, input string) ([]byte, error) {
		if name == "ip" && strings.Join(args, " ") == strings.Join(ruleArgs("add"), " ") {
			return nil, fmt.Errorf("injected rule failure")
		}
		return kernelCommand(ctx, name, args, input)
	}}
	if _, e := injected.InstallCheckpoint(ctx, c, func(s KernelSnapshot) error { recorded = s; return nil }); e == nil {
		t.Fatal("injected fault ignored")
	}
	if recorded.Route == "" || recorded.Rule != "" || recorded.NFT != "" {
		t.Fatal("wrong checkpoint", recorded)
	}
	// Uncheckpointed reserved route must not be removed.
	if e := k.Recover(ctx, KernelSnapshot{}); e == nil {
		t.Fatal("uncheckpointed route removed")
	}
	if live, e := k.Partial(ctx); e != nil || live != recorded {
		t.Fatal("unknown ownership changed", live, e)
	}
	if e := k.Recover(ctx, recorded); e != nil {
		t.Fatal("verified rollback", e)
	}
	if e := k.Preflight(ctx, c); e != nil {
		t.Fatal("rollback left objects", e)
	}
	// Simulate a process death after deleting the nft table while disabling.
	s, e = k.Install(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	if e = k.apply(ctx, "nft", "delete", "table", "inet", Table); e != nil {
		t.Fatal(e)
	}
	if e = k.Recover(ctx, s); e != nil {
		t.Fatal("partial disable", e)
	}
	if e = k.Preflight(ctx, c); e != nil {
		t.Fatal("partial disable left objects", e)
	}

}
