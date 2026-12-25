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
func (f *fakeKernel) Install(context.Context, Config) (KernelSnapshot, error) {
	f.installs++
	if f.fail {
		return KernelSnapshot{}, fmt.Errorf("simulated failed activation")
	}
	f.active = true
	return f.snap, nil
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
