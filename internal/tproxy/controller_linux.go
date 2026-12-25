//go:build linux

package tproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const AgentStateDir = "/var/lib/hydraroute-tproxy"

type nativeOps interface {
	Preflight(context.Context, Config) error
	InstallCheckpoint(context.Context, Config, func(KernelSnapshot) error) (KernelSnapshot, error)
	Recover(context.Context, KernelSnapshot) error
	Owned(context.Context) (KernelSnapshot, error)
	Remove(context.Context, KernelSnapshot) error
}
type agentState struct {
	Config   Config         `json:"config"`
	Phase    string         `json:"phase"`
	BootID   string         `json:"boot_id"`
	Snapshot KernelSnapshot `json:"snapshot"`
}
type Controller struct {
	dir    string
	kernel nativeOps
	bootID string
}

func NewController() (*Controller, error) {
	// Systemd creates a dedicated root-owned 0700 state directory.
	info, e := os.Lstat(AgentStateDir)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, fmt.Errorf("unsafe native TProxy state directory")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return nil, fmt.Errorf("native TProxy state must be root-owned")
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		return nil, e
	}
	return &Controller{dir: AgentStateDir, kernel: NewNativeKernel(), bootID: strings.TrimSpace(string(boot))}, nil
}
func (c *Controller) load() (agentState, bool, error) {
	var s agentState
	data, e := os.ReadFile(filepath.Join(c.dir, "state.json"))
	if errors.Is(e, os.ErrNotExist) {
		return s, false, nil
	}
	if e != nil {
		return s, false, e
	}
	if len(data) > MaxAgentRequest || json.Unmarshal(data, &s) != nil {
		return s, false, fmt.Errorf("invalid native TProxy state")
	}
	normalized, e := Normalize(s.Config)
	if e != nil || !s.Config.Enabled || normalized != s.Config || s.BootID == "" || (s.Phase != "active" && s.Phase != "pending" && s.Phase != "removing") {
		return s, false, fmt.Errorf("invalid native TProxy state")
	}
	return s, true, nil
}
func (c *Controller) save(s agentState) error {
	data, e := json.Marshal(s)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(c.dir, ".tproxy-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	if _, e = f.Write(data); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), filepath.Join(c.dir, "state.json")); e != nil {
		return e
	}
	return c.syncDir()
}
func (c *Controller) syncDir() error {
	d, e := os.Open(c.dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (c *Controller) clear() error {
	if e := os.Remove(filepath.Join(c.dir, "state.json")); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return c.syncDir()
}

func (c *Controller) install(ctx context.Context, config Config) (agentState, error) {
	// First preflight is observation only. Persist intent before the first
	// mutation, so a failed/killed kernel command cannot become invisible.
	var s agentState
	if e := c.kernel.Preflight(ctx, config); e != nil {
		return s, e
	}
	s = agentState{Config: config, Phase: "pending", BootID: c.bootID}
	if e := c.save(s); e != nil {
		return s, e
	}
	snap, e := c.kernel.InstallCheckpoint(ctx, config, func(snapshot KernelSnapshot) error {
		s.Snapshot = snapshot
		return c.save(s)
	})
	if e != nil {
		// Recover only durable, verified objects. Reload journal rather than
		// using a checkpoint whose fsync may have failed.
		stored, found, loadErr := c.load()
		if loadErr == nil && found {
			recovery, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if re := c.recover(recovery, stored); re == nil {
				return s, fmt.Errorf("TProxy activation rolled back: %w", e)
			}
		}
		return s, fmt.Errorf("TProxy activation incomplete: %w", e)
	}
	s.Snapshot = snap
	s.Phase = "active"
	if e = c.save(s); e != nil {
		return s, e
	}
	return s, nil
}

// recover uses only fingerprints durably recorded in this boot. On a new
// boot, a reserved occupant cannot be assumed to be ours.
func (c *Controller) recover(ctx context.Context, s agentState) error {
	expected := s.Snapshot
	if s.BootID != c.bootID {
		expected = KernelSnapshot{}
	}
	if e := c.kernel.Recover(ctx, expected); e != nil {
		return e
	}
	return c.clear()
}

// ReconcileBoot restores a previously active setting only after a real boot
// change, and only on a fresh, conflict-free kernel. Unknown partial states
// never cause destructive cleanup or silent reactivation.
func (c *Controller) ReconcileBoot(ctx context.Context) error {
	s, found, e := c.load()
	if e != nil || !found {
		return e
	}
	if s.Phase != "active" {
		return c.recover(ctx, s)
	}
	if s.BootID == c.bootID {
		snap, e := c.kernel.Owned(ctx)
		if e != nil {
			return e
		}
		if snap != s.Snapshot {
			return fmt.Errorf("TProxy ownership changed")
		}
		return nil
	}
	_, e = c.install(ctx, s.Config)
	return e
}
func (c *Controller) Handle(ctx context.Context, req AgentRequest) AgentResponse {
	bad := func(e error) AgentResponse { return AgentResponse{Available: true, Error: e.Error()} }
	s, found, e := c.load()
	if e != nil {
		return bad(e)
	}
	if found {
		if s.Phase != "active" {
			if req.Method == "disable" {
				if e := c.recover(ctx, s); e != nil {
					return bad(e)
				}
				return AgentResponse{OK: true, Available: true}
			}
			return bad(fmt.Errorf("TProxy operation incomplete; disable to attempt verified recovery"))
		}
		if s.BootID != c.bootID {
			return bad(fmt.Errorf("TProxy startup reconciliation required"))
		}
		live, e := c.kernel.Owned(ctx)
		if e != nil {
			return bad(e)
		}
		if live != s.Snapshot {
			return bad(fmt.Errorf("TProxy ownership changed"))
		}
	}
	switch req.Method {
	case "status":
		result := AgentResponse{OK: true, Available: true, Enabled: found}
		if found {
			result.Config = &s.Config
		}
		return result
	case "preflight":
		if req.Config == nil || !req.Config.Enabled {
			return bad(fmt.Errorf("enabled configuration required"))
		}
		if found {
			return bad(fmt.Errorf("disable current TProxy scope before changing it"))
		}
		if e := c.kernel.Preflight(ctx, *req.Config); e != nil {
			return bad(e)
		}
		return AgentResponse{OK: true, Available: true}
	case "enable":
		if req.Config == nil || !req.Config.Enabled {
			return bad(fmt.Errorf("enabled configuration required"))
		}
		if found {
			if s.Config != *req.Config {
				return bad(fmt.Errorf("disable current TProxy scope before changing it"))
			}
			return AgentResponse{OK: true, Available: true, Enabled: true, Config: req.Config}
		}
		if _, e = c.install(ctx, *req.Config); e != nil {
			return bad(e)
		}
		return AgentResponse{OK: true, Available: true, Enabled: true, Config: req.Config}
	case "disable":
		if !found {
			return AgentResponse{OK: true, Available: true}
		}
		s.Phase = "removing"
		if e = c.save(s); e != nil {
			return bad(e)
		}
		if e = c.kernel.Remove(ctx, s.Snapshot); e != nil {
			return bad(e)
		}
		if e = c.clear(); e != nil {
			return bad(e)
		}
		return AgentResponse{OK: true, Available: true}
	default:
		return bad(fmt.Errorf("unsupported request"))
	}
}
