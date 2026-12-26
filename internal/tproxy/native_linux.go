//go:build linux

package tproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const maxKernelOutput = 8 << 20

type cappedBuffer struct{ bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxKernelOutput {
		return 0, fmt.Errorf("kernel output exceeds limit")
	}
	return b.Buffer.Write(p)
}

type kernelRunner func(context.Context, string, []string, string) ([]byte, error)

func kernelCommand(parent context.Context, name string, args []string, input string) ([]byte, error) {
	// Fixed executable names; the packaged service uses a root-owned PATH.
	// No shell or caller-provided executable/argument list is exposed.
	if name != "nft" && name != "ip" {
		return nil, fmt.Errorf("invalid kernel utility")
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewBufferString(input)
	var stdout, stderr cappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 512 {
			detail = detail[:512]
		}
		return nil, fmt.Errorf("%s kernel operation failed: %s", name, detail)
	}
	return stdout.Bytes(), nil
}

type KernelSnapshot struct {
	NFT   string `json:"nft"`
	Rule  string `json:"rule"`
	Route string `json:"route"`
}
type NativeKernel struct{ run kernelRunner }

func NewNativeKernel() *NativeKernel { return &NativeKernel{run: kernelCommand} }
func (k *NativeKernel) snapshots(ctx context.Context) ([]byte, []byte, []byte, error) {
	nft, e := k.run(ctx, "nft", []string{"-j", "list", "ruleset"}, "")
	if e != nil {
		return nil, nil, nil, e
	}
	rules, e := k.run(ctx, "ip", []string{"-j", "-4", "rule", "show"}, "")
	if e != nil {
		return nil, nil, nil, e
	}
	routes, e := k.run(ctx, "ip", []string{"-j", "-4", "route", "show", "table", "all"}, "")
	if e != nil {
		return nil, nil, nil, e
	}
	return nft, rules, routes, nil
}

func (k *NativeKernel) Preflight(ctx context.Context, c Config) error {
	if !c.Enabled {
		return fmt.Errorf("TProxy is disabled")
	}
	iface, e := net.InterfaceByName(c.Interface)
	if e != nil {
		return fmt.Errorf("LAN interface unavailable")
	}
	addrs, e := iface.Addrs()
	if e != nil {
		return fmt.Errorf("LAN addresses unavailable")
	}
	if _, e = LANAddress(c, *iface, addrs); e != nil {
		return e
	}
	nft, rules, routes, e := k.snapshots(ctx)
	if e != nil {
		return e
	}
	if e = CheckFreshNFT(nft); e != nil {
		return e
	}
	if e = CheckFreshPolicy(rules, routes); e != nil {
		return e
	}
	if e = CheckUpstreamGateway(c, routes); e != nil {
		return e
	}
	// On a shared LAN/WAN, redirects could teach clients to bypass this
	// gateway. Require the administrator's existing sysctl configuration;
	// do not silently alter global networking state.
	if c.Gateway != "" {
		for _, device := range []string{"all", c.Interface} {
			v, err := os.ReadFile("/proc/sys/net/ipv4/conf/" + device + "/send_redirects")
			if err != nil || strings.TrimSpace(string(v)) != "0" {
				return fmt.Errorf("shared LAN/WAN requires IPv4 send_redirects=0 on all and ingress interface")
			}
		}
	}
	plan, e := Rules(c, false)
	if e != nil {
		return e
	}
	_, e = k.run(ctx, "nft", []string{"-c", "-f", "-"}, plan)
	return e
}
func (k *NativeKernel) apply(ctx context.Context, name string, args ...string) error {
	_, err := k.run(ctx, name, args, "")
	return err
}
func ruleArgs(op string) []string {
	return []string{"-4", "rule", op, "priority", strconv.Itoa(RulePriority), "fwmark", Mark + "/" + Mark, "table", strconv.Itoa(RouteTable)}
}
func routeArgs(op string) []string {
	return []string{"-4", "route", op, "local", "0.0.0.0/0", "dev", "lo", "table", strconv.Itoa(RouteTable)}
}

func digestRecord(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func stripVolatileNFT(v any) any {
	switch x := v.(type) {
	case []any:
		for i, e := range x {
			x[i] = stripVolatileNFT(e)
		}
	case map[string]any:
		delete(x, "handle")
		if counter, ok := x["counter"].(map[string]any); ok {
			delete(counter, "packets")
			delete(counter, "bytes")
		}
		for k, e := range x {
			x[k] = stripVolatileNFT(e)
		}
	}
	return v
}
func ownedNFTDigest(data []byte) (string, error) {
	var doc struct {
		NFT []map[string]any `json:"nftables"`
	}
	if e := json.Unmarshal(data, &doc); e != nil || doc.NFT == nil {
		return "", fmt.Errorf("cannot verify owned TProxy table")
	}
	found := false
	entries := []any{}
	for _, entry := range doc.NFT {
		if _, ok := entry["metainfo"]; ok {
			continue
		}
		for typ, v := range entry {
			obj, ok := v.(map[string]any)
			if !ok {
				return "", fmt.Errorf("invalid table entry")
			}
			if typ == "table" {
				if obj["family"] != "inet" || obj["name"] != Table || obj["comment"] != Owner || found {
					return "", fmt.Errorf("unexpected TProxy table owner")
				}
				found = true
			} else if obj["family"] != "inet" || obj["table"] != Table {
				return "", fmt.Errorf("unexpected TProxy table entry")
			}
		}
		entries = append(entries, stripVolatileNFT(entry))
	}
	if !found {
		return "", fmt.Errorf("owned TProxy table missing")
	}
	return digestRecord(entries), nil
}
func partialRuleRouteDigest(rules, routes []byte) (string, string, error) {
	rr, e := routeJSON(rules)
	if e != nil {
		return "", "", e
	}
	rt, e := routeJSON(routes)
	if e != nil {
		return "", "", e
	}
	var rule, route map[string]any
	for _, r := range rr {
		p, _ := numeric(r["priority"])
		t, _ := numeric(r["table"])
		if p == RulePriority || t == RouteTable {
			m, _ := numeric(r["fwmark"])
			mask, _ := numeric(r["fwmask"])
			if rule != nil || p != RulePriority || t != RouteTable || m != markValue || mask != markValue {
				return "", "", fmt.Errorf("unexpected reserved policy rule")
			}
			rule = r
		}
	}
	for _, r := range rt {
		t, _ := numeric(r["table"])
		if t == RouteTable {
			if route != nil || r["type"] != "local" || r["dst"] != "default" || r["dev"] != "lo" {
				return "", "", fmt.Errorf("unexpected reserved table route")
			}
			route = r
		}
	}
	var rd, td string
	if rule != nil {
		rd = digestRecord(rule)
	}
	if route != nil {
		td = digestRecord(route)
	}
	return rd, td, nil
}
func ruleRouteDigest(rules, routes []byte) (string, string, error) {
	r, t, e := partialRuleRouteDigest(rules, routes)
	if e == nil && (r == "" || t == "") {
		e = fmt.Errorf("reserved policy objects missing")
	}
	return r, t, e
}

// Partial ownership is needed for interrupted transactions; missing entries
// are representable, but a malformed or foreign reserved occupant is an error.
func partialNFTDigest(data []byte) (string, error) {
	var doc struct {
		NFT []map[string]any `json:"nftables"`
	}
	if e := json.Unmarshal(data, &doc); e != nil || doc.NFT == nil {
		return "", fmt.Errorf("invalid nft snapshot")
	}
	var entries []map[string]any
	for _, entry := range doc.NFT {
		for typ, v := range entry {
			if typ == "metainfo" {
				continue
			}
			obj, ok := v.(map[string]any)
			if !ok {
				return "", fmt.Errorf("invalid nft entry")
			}
			if (typ == "table" && obj["name"] == Table) || obj["table"] == Table {
				entries = append(entries, entry)
			}
		}
	}
	if len(entries) == 0 {
		return "", nil
	}
	b, e := json.Marshal(map[string]any{"nftables": entries})
	if e != nil {
		return "", e
	}
	return ownedNFTDigest(b)
}
func (k *NativeKernel) Partial(ctx context.Context) (KernelSnapshot, error) {
	var s KernelSnapshot
	n, r, t, e := k.snapshots(ctx)
	if e != nil {
		return s, e
	}
	s.NFT, e = partialNFTDigest(n)
	if e != nil {
		return s, e
	}
	s.Rule, s.Route, e = partialRuleRouteDigest(r, t)
	return s, e
}

func (k *NativeKernel) Owned(ctx context.Context) (KernelSnapshot, error) {
	var s KernelSnapshot
	data, e := k.run(ctx, "nft", []string{"-j", "list", "table", "inet", Table}, "")
	if e != nil {
		return s, e
	}
	s.NFT, e = ownedNFTDigest(data)
	if e != nil {
		return s, e
	}
	rules, e := k.run(ctx, "ip", []string{"-j", "-4", "rule", "show"}, "")
	if e != nil {
		return s, e
	}
	routes, e := k.run(ctx, "ip", []string{"-j", "-4", "route", "show", "table", "all"}, "")
	if e != nil {
		return s, e
	}
	s.Rule, s.Route, e = ruleRouteDigest(rules, routes)
	return s, e
}

// Install is called under the agent's exclusive lock. Persist each
// successfully created and verified object before proceeding. A process death
// between mutation and checkpoint leaves an unknown object, not authorization
// to remove it. This is intentionally conservative about foreign rules.
func (k *NativeKernel) Install(ctx context.Context, c Config) (KernelSnapshot, error) {
	return k.InstallCheckpoint(ctx, c, func(KernelSnapshot) error { return nil })
}
func (k *NativeKernel) InstallCheckpoint(ctx context.Context, c Config, checkpoint func(KernelSnapshot) error) (KernelSnapshot, error) {
	var saved KernelSnapshot
	unlock, err := lockHostInterception()
	if err != nil {
		return saved, err
	}
	defer unlock()
	if e := k.Preflight(ctx, c); e != nil {
		return saved, e
	}
	if e := k.apply(ctx, "ip", routeArgs("add")...); e != nil {
		return saved, e
	}
	next, e := k.Partial(ctx)
	if e != nil || next.Route == "" || next.Rule != "" || next.NFT != "" {
		return saved, fmt.Errorf("cannot verify installed route: %v", e)
	}
	saved = next
	if e = checkpoint(saved); e != nil {
		return saved, e
	}
	if e = k.apply(ctx, "ip", ruleArgs("add")...); e != nil {
		return saved, e
	}
	next, e = k.Partial(ctx)
	if e != nil || next.Route != saved.Route || next.Rule == "" || next.NFT != "" {
		return saved, fmt.Errorf("cannot verify installed rule: %v", e)
	}
	saved = next
	if e = checkpoint(saved); e != nil {
		return saved, e
	}
	plan, e := Rules(c, false)
	if e != nil {
		return saved, e
	}
	if _, e = k.run(ctx, "nft", []string{"-f", "-"}, plan); e != nil {
		return saved, e
	}
	next, e = k.Partial(ctx)
	if e != nil || next.Rule != saved.Rule || next.Route != saved.Route || next.NFT == "" {
		return saved, fmt.Errorf("cannot verify installed table: %v", e)
	}
	saved = next
	if e = checkpoint(saved); e != nil {
		return saved, e
	}
	return saved, nil
}

func subsetOwned(actual, expected KernelSnapshot) bool {
	return (actual.NFT == "" || actual.NFT == expected.NFT) &&
		(actual.Rule == "" || actual.Rule == expected.Rule) &&
		(actual.Route == "" || actual.Route == expected.Route)
}

// Recover permits already-absent objects after a verified partial removal,
// never unexpected or uncheckpointed occupants. Reobserve between stages so a
// foreign new rule cannot be removed using stale knowledge.
func (k *NativeKernel) Recover(ctx context.Context, expected KernelSnapshot) error {
	unlock, err := lockHostInterception()
	if err != nil {
		return err
	}
	defer unlock()
	for _, stage := range []string{"nft", "rule", "route"} {
		actual, e := k.Partial(ctx)
		if e != nil {
			return e
		}
		if !subsetOwned(actual, expected) {
			return fmt.Errorf("TProxy ownership changed or uncheckpointed; refusing recovery")
		}
		switch stage {
		case "nft":
			if actual.NFT != "" {
				if e = k.apply(ctx, "nft", "delete", "table", "inet", Table); e != nil {
					return e
				}
			}
		case "rule":
			if actual.NFT != "" {
				return fmt.Errorf("interception still present")
			}
			if actual.Rule != "" {
				if e = k.apply(ctx, "ip", ruleArgs("del")...); e != nil {
					return e
				}
			}
		case "route":
			if actual.NFT != "" || actual.Rule != "" {
				return fmt.Errorf("interception or policy rule still present")
			}
			if actual.Route != "" {
				if e = k.apply(ctx, "ip", routeArgs("del")...); e != nil {
					return e
				}
			}
		}
	}
	actual, e := k.Partial(ctx)
	if e != nil {
		return e
	}
	if actual != (KernelSnapshot{}) {
		return fmt.Errorf("reserved TProxy objects remain")
	}
	return nil
}

func (k *NativeKernel) Remove(ctx context.Context, expected KernelSnapshot) error {
	actual, e := k.Owned(ctx)
	if e != nil {
		return e
	}
	if actual != expected || expected.NFT == "" {
		return fmt.Errorf("TProxy ownership changed; refusing to remove")
	}
	return k.Recover(ctx, expected)
}
