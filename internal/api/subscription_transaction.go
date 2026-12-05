package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/state"
)

const subscriptionTxnName = ".subscription-refresh-transaction"
const maxSubscriptionTxnBytes = 96 << 20

// A private undo journal contains the exact prior encrypted profile files,
// credential-free selections and prior private Xray configuration. No
// arbitrary filesystem paths are read from the journal.
type subscriptionUndoFile struct {
	Kind   string   `json:"kind"`
	ID     string   `json:"id,omitempty"`
	Exists bool     `json:"exists"`
	Data   []byte   `json:"data,omitempty"`
	Digest [32]byte `json:"sha256"`
}
type subscriptionUndo struct {
	Version    int                    `json:"version"`
	ConfigPath string                 `json:"config_path"`
	Files      []subscriptionUndoFile `json:"files"`
}

func txnFilePath(dir, config string, f subscriptionUndoFile) (string, error) {
	switch f.Kind {
	case "config":
		if f.ID != "" || !filepath.IsAbs(config) {
			break
		}
		return config, nil
	case "handoff":
		if f.ID != "" {
			break
		}
		return filepath.Join(dir, "subscription-handoff.json"), nil
	case "profile", "selection":
		if state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{{ID: f.ID, SourceID: "transaction", PickMode: "auto"}}}) != nil {
			break
		}
		if f.Kind == "profile" {
			return filepath.Join(dir, "profiles", f.ID+".profile"), nil
		}
		return filepath.Join(dir, f.ID+".json"), nil
	}
	return "", fmt.Errorf("invalid subscription transaction file identity")
}
func privateTxnDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("subscription transaction directory must be private")
	}
	return nil
}
func syncTxnDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func readTxnFile(path string, limit int64) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err = privateTxnDir(filepath.Dir(path)); err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return nil, false, fmt.Errorf("invalid private transaction file")
	}
	data, err := os.ReadFile(path)
	return data, true, err
}
func writeTxnFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := privateTxnDir(dir); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("unsafe transaction destination")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(dir, ".subscription-txn-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return syncTxnDir(dir)
}
func removeTxnFile(path string) error {
	if err := privateTxnDir(filepath.Dir(path)); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("unsafe transaction removal")
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	return syncTxnDir(filepath.Dir(path))
}
func prepareSubscriptionUndo(dir, config string, staged []profiles.Profile, changes map[string]*refreshedSelection) (*subscriptionUndo, error) {
	if err := privateTxnDir(dir); err != nil {
		return nil, err
	}
	journal := filepath.Join(dir, subscriptionTxnName)
	if _, err := os.Lstat(journal); !os.IsNotExist(err) {
		return nil, fmt.Errorf("previous subscription transaction still requires recovery")
	}
	u := &subscriptionUndo{Version: 1, ConfigPath: filepath.Clean(config), Files: []subscriptionUndoFile{{Kind: "config"}, {Kind: "handoff"}}}
	for _, p := range staged {
		u.Files = append(u.Files, subscriptionUndoFile{Kind: "profile", ID: p.ID})
		if changes[p.ID] != nil {
			u.Files = append(u.Files, subscriptionUndoFile{Kind: "selection", ID: p.ID})
		}
	}
	total := 0
	seen := map[string]bool{}
	for i := range u.Files {
		f := &u.Files[i]
		path, err := txnFilePath(dir, config, *f)
		if err != nil {
			return nil, err
		}
		if seen[path] {
			return nil, fmt.Errorf("conflicting subscription transaction file identity")
		}
		seen[path] = true
		data, exists, err := readTxnFile(path, maxSubscriptionTxnBytes)
		if err != nil {
			return nil, err
		}
		if f.Kind == "profile" && !exists {
			return nil, fmt.Errorf("previous profile file missing")
		}
		total += len(data)
		if total > 64<<20 {
			return nil, fmt.Errorf("subscription transaction exceeds size limit")
		}
		f.Data, f.Exists, f.Digest = data, exists, sha256.Sum256(data)
	}
	raw, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSubscriptionTxnBytes {
		return nil, fmt.Errorf("subscription transaction exceeds size limit")
	}
	if err = writeTxnFile(journal, raw); err != nil {
		return nil, err
	}
	return u, nil
}

func loadSubscriptionUndo(dir, config string) (*subscriptionUndo, error) {
	data, exists, err := readTxnFile(filepath.Join(dir, subscriptionTxnName), maxSubscriptionTxnBytes)
	if err != nil || !exists {
		return nil, err
	}
	var u subscriptionUndo
	if json.Unmarshal(data, &u) != nil || u.Version != 1 || u.ConfigPath != filepath.Clean(config) || len(u.Files) < 2 || len(u.Files) > 514 {
		return nil, fmt.Errorf("invalid subscription transaction")
	}
	seen := map[string]bool{}
	for _, f := range u.Files {
		path, err := txnFilePath(dir, config, f)
		if err != nil || seen[path] || sha256.Sum256(f.Data) != f.Digest || (!f.Exists && len(f.Data) != 0) {
			return nil, fmt.Errorf("invalid subscription transaction snapshot")
		}
		seen[path] = true
	}
	if !seen[config] || !seen[filepath.Join(dir, "subscription-handoff.json")] {
		return nil, fmt.Errorf("incomplete subscription transaction")
	}
	return &u, nil
}
func (u *subscriptionUndo) matches(dir, config string) (bool, error) {
	for _, f := range u.Files {
		path, err := txnFilePath(dir, config, f)
		if err != nil {
			return false, err
		}
		data, exists, err := readTxnFile(path, maxSubscriptionTxnBytes)
		if err != nil {
			return false, err
		}
		if exists != f.Exists || !bytes.Equal(data, f.Data) {
			return false, nil
		}
	}
	return true, nil
}
func (u *subscriptionUndo) restore(dir, config string) error {
	for _, f := range u.Files {
		path, err := txnFilePath(dir, config, f)
		if err != nil {
			return err
		}
		if f.Exists {
			err = writeTxnFile(path, f.Data)
		} else {
			err = removeTxnFile(path)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
func (u *subscriptionUndo) commit(dir, config string) error {
	dirs := map[string]bool{}
	for _, f := range u.Files {
		path, err := txnFilePath(dir, config, f)
		if err != nil {
			return err
		}
		dirs[filepath.Dir(path)] = true
	}
	paths := make([]string, 0, len(dirs))
	for d := range dirs {
		paths = append(paths, d)
	}
	sort.Strings(paths)
	for _, d := range paths {
		if err := syncTxnDir(d); err != nil {
			return err
		}
	}
	journal := filepath.Join(dir, subscriptionTxnName)
	if err := os.Remove(journal); err != nil {
		return err
	}
	// All destination directories have been synced. After unlink, either
	// crash outcome is coherent: the undo journal survives or the new
	// generation is committed. Never roll back without a durable journal.
	_ = syncTxnDir(dir)
	return nil
}

// RecoverSubscriptionStartup must run before restoring or starting Xray,
// before any other writers are enabled. Recovery is repeatable if interrupted.
func RecoverSubscriptionStartup(dir, config string) (bool, error) {
	if dir == "" {
		return false, nil
	}
	u, err := loadSubscriptionUndo(dir, config)
	if err != nil {
		return false, err
	}
	if u == nil {
		return false, cleanupSubscriptionTemps(dir, config)
	}
	if err = u.restore(dir, config); err != nil {
		return false, err
	}
	if err = removeTxnFile(filepath.Join(dir, subscriptionTxnName)); err != nil {
		return false, err
	}
	return true, cleanupSubscriptionTemps(dir, config)
}

func (s *Server) rollbackSubscriptionUndo(u *subscriptionUndo, wasRunning bool) error {
	_, config := s.supervisor.Paths()
	same, err := u.matches(s.stateDir, config)
	if err == nil && same && s.supervisor.Status().Running == wasRunning {
		return removeTxnFile(filepath.Join(s.stateDir, subscriptionTxnName))
	}
	// A metadata/cache-only failure must not restart an untouched runtime.
	if s.supervisor.Status().Running == wasRunning {
		for _, f := range u.Files {
			if f.Kind != "config" {
				continue
			}
			current, exists, readErr := readTxnFile(config, maxSubscriptionTxnBytes)
			if readErr == nil && exists == f.Exists && bytes.Equal(current, f.Data) {
				if err := u.restore(s.stateDir, config); err != nil {
					return err
				}
				return removeTxnFile(filepath.Join(s.stateDir, subscriptionTxnName))
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if s.supervisor.Status().Running {
		if err := s.supervisor.Stop(ctx); err != nil {
			return err
		}
	}
	if err := u.restore(s.stateDir, config); err != nil {
		return err
	}
	if err := s.supervisor.Restore(ctx); err != nil {
		return err
	}
	if wasRunning {
		if err := s.supervisor.Start(ctx); err != nil {
			return err
		}
	}
	return removeTxnFile(filepath.Join(s.stateDir, subscriptionTxnName))
}

// Called only before startup writers exist, after successful journal recovery.
// Remove abandoned atomic-write files from this project's private directories;
// never follow links or scan unrelated directories.
func cleanupSubscriptionTemps(dir, config string) error {
	targets := map[string][]string{
		dir:                               {".subscription-txn-", ".handoff-", ".hydraroute-state-"},
		filepath.Join(dir, "profiles"):    {".profile-", ".subscription-txn-"},
		filepath.Join(dir, "observatory"): {".status-"},
		filepath.Dir(config):              {".hrcore-config-", ".subscription-txn-"},
	}
	for folder, prefixes := range targets {
		if err := privateTxnDir(folder); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		d, err := os.Open(folder)
		if err != nil {
			return err
		}
		changed := false
		for {
			entries, readErr := d.ReadDir(128)
			for _, entry := range entries {
				match := false
				for _, prefix := range prefixes {
					if strings.HasPrefix(entry.Name(), prefix) {
						match = true
						break
					}
				}
				if !match {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					d.Close()
					return err
				}
				if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
					continue
				}
				if err := os.Remove(filepath.Join(folder, entry.Name())); err != nil {
					d.Close()
					return err
				}
				changed = true
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				d.Close()
				return readErr
			}
		}
		d.Close()
		if changed {
			if err := syncTxnDir(folder); err != nil {
				return err
			}
		}
	}
	return nil
}
