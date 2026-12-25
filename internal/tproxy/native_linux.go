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
func ruleRouteDigest(rules, routes []byte) (string, string, error) {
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
	if rule == nil || route == nil {
		return "", "", fmt.Errorf("reserved policy objects missing")
	}
	return digestRecord(rule), digestRecord(route), nil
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

// Install is called only under the agent's exclusive lock, after persisting a
// pending operation. Rule and route first, interception last (atomic nft batch).
// On ambiguous kernel errors, never clear a potentially active guard; leave the
// recorded pending operation for recovery rather than guessing ownership.
func (k *NativeKernel) Install(ctx context.Context, c Config) (KernelSnapshot, error) {
	var s KernelSnapshot
	if e := k.Preflight(ctx, c); e != nil {
		return s, e
	}
	if e := k.apply(ctx, "ip", routeArgs("add")...); e != nil {
		return s, e
	}
	if e := k.apply(ctx, "ip", ruleArgs("add")...); e != nil {
		return s, e
	}
	plan, e := Rules(c, false)
	if e != nil {
		return s, e
	}
	if _, e = k.run(ctx, "nft", []string{"-f", "-"}, plan); e != nil {
		return s, e
	}
	return k.Owned(ctx)
}

// Remove only the exact table, rule and route proven by the recorded snapshot.
// Remove interception before policy routing; never flush a table or rule list.
func (k *NativeKernel) Remove(ctx context.Context, expected KernelSnapshot) error {
	actual, e := k.Owned(ctx)
	if e != nil {
		return e
	}
	if actual != expected || expected.NFT == "" {
		return fmt.Errorf("TProxy ownership changed; refusing to remove")
	}
	if e = k.apply(ctx, "nft", "delete", "table", "inet", Table); e != nil {
		return e
	}
	if e = k.apply(ctx, "ip", ruleArgs("del")...); e != nil {
		return e
	}
	return k.apply(ctx, "ip", routeArgs("del")...)
}
