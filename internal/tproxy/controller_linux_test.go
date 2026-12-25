//go:build linux

package tproxy

import (
	"context"
	"fmt"
	"testing"
)

type fakeKernel struct {
	active            bool
	fail              bool
	installs, removes int
	snap              KernelSnapshot
}

func (f *fakeKernel) Preflight(context.Context, Config) error {
	if f.active {
		return fmt.Errorf("already active")
	}
	return nil
}
func (f *fakeKernel) InstallCheckpoint(_ context.Context, _ Config, checkpoint func(KernelSnapshot) error) (KernelSnapshot, error) {
	f.installs++
	if f.fail {
		return KernelSnapshot{}, fmt.Errorf("simulated failed activation")
	}
	f.active = true
	return f.snap, checkpoint(f.snap)
}
func (f *fakeKernel) Recover(_ context.Context, s KernelSnapshot) error {
	if f.fail {
		return fmt.Errorf("ambiguous kernel failure")
	}
	if !f.active {
		return nil
	}
	if s != f.snap {
		return fmt.Errorf("unknown owner")
	}
	f.active = false
	return nil
}
func (f *fakeKernel) Owned(context.Context) (KernelSnapshot, error) {
	if !f.active {
		return KernelSnapshot{}, fmt.Errorf("missing")
	}
	return f.snap, nil
}
func (f *fakeKernel) Remove(_ context.Context, s KernelSnapshot) error {
	if !f.active || s != f.snap {
		return fmt.Errorf("not owned")
	}
	f.removes++
	f.active = false
	return nil
}
func TestAgentLifecycle(t *testing.T) {
	ctx := context.Background()
	f := &fakeKernel{snap: KernelSnapshot{"table", "rule", "route"}}
	c := &Controller{dir: t.TempDir(), kernel: f, bootID: "boot1"}
	if r := c.Handle(ctx, AgentRequest{Method: "status"}); !r.OK || r.Enabled || f.installs != 0 {
		t.Fatal(r)
	}
	cfg := Config{Enabled: true, Interface: "eth0", Subnet: "192.168.1.0/24"}
	enable := AgentRequest{Method: "enable", Config: &cfg}
	if r := c.Handle(ctx, AgentRequest{Method: "preflight", Config: &cfg}); !r.OK || f.installs != 0 {
		t.Fatal("preflight mutated", r)
	}
	if r := c.Handle(ctx, enable); !r.OK || !r.Enabled || f.installs != 1 {
		t.Fatal(r)
	}
	if r := c.Handle(ctx, enable); !r.OK || f.installs != 1 {
		t.Fatal("repeat", r)
	}
	f.snap.NFT = "foreign"
	if r := c.Handle(ctx, AgentRequest{Method: "disable"}); r.OK || f.removes != 0 {
		t.Fatal("foreign removed", r)
	}
	f.snap.NFT = "table"
	if r := c.Handle(ctx, AgentRequest{Method: "disable"}); !r.OK || r.Enabled || f.removes != 1 {
		t.Fatal(r)
	}
	if r := c.Handle(ctx, AgentRequest{Method: "disable"}); !r.OK || f.removes != 1 {
		t.Fatal(r)
	}
	f.fail = true
	if r := c.Handle(ctx, enable); r.OK {
		t.Fatal(r)
	}
	if r := c.Handle(ctx, AgentRequest{Method: "disable"}); r.OK || f.removes != 1 {
		t.Fatal("unknown partial state modified", r)
	}
}

func TestAgentPendingRecovery(t *testing.T) {
	ctx := context.Background()
	f := &fakeKernel{snap: KernelSnapshot{"table", "rule", "route"}, active: true}
	c := &Controller{dir: t.TempDir(), kernel: f, bootID: "boot1"}
	cfg := Config{Enabled: true, Interface: "eth0", Subnet: "192.168.1.0/24"}
	s := agentState{Config: cfg, Phase: "pending", BootID: "boot1", Snapshot: f.snap}
	if e := c.save(s); e != nil {
		t.Fatal(e)
	}
	if r := c.Handle(ctx, AgentRequest{Method: "status"}); r.OK {
		t.Fatal("pending reported active", r)
	}
	if r := c.Handle(ctx, AgentRequest{Method: "disable"}); !r.OK || r.Enabled || f.active {
		t.Fatal("verified recovery failed", r)
	}
	if _, found, e := c.load(); e != nil || found {
		t.Fatal("journal remains", e)
	}
	// A new boot may not reuse old ownership fingerprints.
	f.active = true
	s.BootID = "older"
	if e := c.save(s); e != nil {
		t.Fatal(e)
	}
	if e := c.ReconcileBoot(ctx); e == nil || !f.active {
		t.Fatal("cross-boot object removal", e)
	}
	f.active = false
	if e := c.ReconcileBoot(ctx); e != nil {
		t.Fatal(e)
	}
	if _, found, e := c.load(); e != nil || found {
		t.Fatal("journal remains", e)
	}
}
