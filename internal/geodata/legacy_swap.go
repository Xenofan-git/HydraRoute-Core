package geodata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const legacyTxnFile = ".geo-preset-transaction.json"
const legacySourceFile = ".hr-base-source.json"
const legacyStagePrefix = ".geodata-stage-"

type legacyIdentity struct {
	Dev uint64
	Ino uint64
}
type legacyTxn struct {
	Stage               string
	Previous, Candidate legacyIdentity
	ExplicitBase        bool
}
type baseSource struct {
	Name string
	IP   string
	Site string
}

func legacyID(path string) (legacyIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return legacyIdentity{}, errors.New("unsafe asset directory")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return legacyIdentity{}, errors.New("asset identity unavailable")
	}
	return legacyIdentity{uint64(st.Dev), uint64(st.Ino)}, nil
}

func legacyFileDigest(path string) (string, error) {
	data, err := readCandidate(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// BaseSource identifies only an explicitly recorded pair whose content still
// matches. No arbitrary marker path is accepted.
func BaseSource(dir string) string {
	a, e1 := legacyFileDigest(filepath.Join(dir, "geoip.dat"))
	b, e2 := legacyFileDigest(filepath.Join(dir, "geosite.dat"))
	if e1 != nil || e2 != nil {
		return ""
	}
	return BaseSourceForDigests(dir, a, b)
}
func BaseSourceForDigests(dir, ip, site string) string {
	if ip == "ce90dc02a81528109c99d769e1f8fe3071ded6b02a574f31e62d8f4eee312563" && site == "9ee94acb06e2f795831fb1589c0dc7af9242b0fb8d9196afd981b915b1097ed3" {
		return "Geo-Aggregator"
	}
	p := filepath.Join(dir, legacySourceFile)
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 4096 {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var m baseSource
	if json.Unmarshal(b, &m) != nil || m.Name != "Geo-Aggregator" || !validHexDigest(m.IP, 32) || !validHexDigest(m.Site, 32) || ip != m.IP || site != m.Site {
		return ""
	}
	return m.Name
}

func IsAggregatorBase(dir string) bool { return BaseSource(dir) == "Geo-Aggregator" }

func readLegacyTxn(state string) (*legacyTxn, error) {
	p := filepath.Join(state, legacyTxnFile)
	st, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 4096 {
		return nil, errors.New("unsafe legacy update journal")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var tx legacyTxn
	if json.Unmarshal(b, &tx) != nil || filepath.Base(tx.Stage) != tx.Stage || !strings.HasPrefix(tx.Stage, legacyStagePrefix) || tx.Previous == tx.Candidate || tx.Previous.Ino == 0 || tx.Candidate.Ino == 0 {
		return nil, errors.New("invalid legacy update journal")
	}
	return &tx, nil
}

func writeLegacyTxn(state string, tx legacyTxn) error {
	b, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(state, ".geo-txn-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	// Link is exclusive: never replace an existing recovery record.
	if err = os.Link(f.Name(), filepath.Join(state, legacyTxnFile)); err != nil {
		return err
	}
	return syncDir(state)
}

func clearLegacyTxn(state string) error {
	if err := os.Remove(filepath.Join(state, legacyTxnFile)); err != nil {
		return err
	}
	return syncDir(state)
}

func CheckLegacyReady(state string) error {
	tx, err := readLegacyTxn(state)
	if err != nil {
		return err
	}
	if tx != nil {
		return errors.New("unfinished GeoData asset update requires recovery")
	}
	return nil
}

func exchangeLegacy(state, stage string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, filepath.Join(state, "geo-assets"), unix.AT_FDCWD, stage, unix.RENAME_EXCHANGE); err != nil {
		return fmt.Errorf("atomic asset directory exchange: %w", err)
	}
	return syncDir(state)
}

// recoverLegacy validates the directory identities, not merely their names.
// A crash before the exchange leaves the old active directory in place; a
// crash after exchange rolls the whole directory back atomically.
func recoverLegacy(state string, tx *legacyTxn, check func(string) error) error {
	active := filepath.Join(state, "geo-assets")
	stage := filepath.Join(state, tx.Stage)
	a, e := legacyID(active)
	b, e2 := legacyID(stage)
	if e != nil || e2 != nil {
		return errors.New("asset recovery directory unavailable")
	}
	switch {
	case a == tx.Previous && b == tx.Candidate:
		if err := check(active); err != nil {
			return err
		}
	case a == tx.Candidate && b == tx.Previous:
		if err := check(stage); err != nil {
			return err
		}
		if err := exchangeLegacy(state, stage); err != nil {
			return err
		}
	default:
		return errors.New("asset recovery identity mismatch")
	}
	return nil
}

func RecoverLegacyStartup(state, assetPath, binary, config string) (bool, error) {
	if state == "" {
		return false, nil
	}
	tx, err := readLegacyTxn(state)
	if err != nil || tx == nil {
		return false, err
	}
	if assetPath != filepath.Join(state, "geo-assets") {
		return false, errors.New("legacy update asset path changed")
	}
	validator := XrayCheck{Binary: binary, Config: config}
	check := validator.Check
	if tx.ExplicitBase {
		check = validator.CheckExisting
	}
	if err = recoverLegacy(state, tx, check); err != nil {
		return false, err
	}
	if err = clearLegacyTxn(state); err != nil {
		return false, err
	}
	return true, nil
}

// ActivateLegacyPair stages a complete replacement directory on the same
// filesystem, including existing additional assets. The original remains
// available for rollback and is retained after success. No file is overwritten
// in place. Only the exact private state/geo-assets layout is supported.
func ActivateLegacyPair(ctx context.Context, state string, ip, site []byte, check func(string) error, runtime Runtime, healthy func(context.Context) error) error {
	return activateLegacyPair(ctx, state, ip, site, check, check, runtime, healthy, false)
}

// ActivateLegacyPairExplicit is the explicitly confirmed initial assignment
// of a verified Geo-Aggregator pair as Xray's base. A previously incomplete
// or manually installed pair can be replaced only if its existing Xray
// configuration validates before the switch and remains recoverable.
func ActivateLegacyPairExplicit(ctx context.Context, state string, ip, site []byte, check, checkExisting func(string) error, runtime Runtime, healthy func(context.Context) error) error {
	return activateLegacyPair(ctx, state, ip, site, check, checkExisting, runtime, healthy, true)
}

func activateLegacyPair(ctx context.Context, state string, ip, site []byte, check, checkExisting func(string) error, runtime Runtime, healthy func(context.Context) error, explicit bool) error {
	if check == nil || checkExisting == nil || runtime == nil || healthy == nil || !runtime.IsRunning() || !runtime.IsConfigured() {
		return errors.New("running configured Xray required")
	}
	if !filepath.IsAbs(state) {
		return errors.New("absolute state directory required")
	}
	if _, err := legacyID(state); err != nil {
		return err
	}
	if err := CheckLegacyReady(state); err != nil {
		return err
	}
	if err := CheckStartupReady(filepath.Join(state, "geodata")); err != nil {
		return err
	}
	active := filepath.Join(state, "geo-assets")
	previous, err := legacyID(active)
	if err != nil {
		return err
	}
	if !explicit && !IsAggregatorBase(active) {
		return errors.New("active base source not verified as Geo-Aggregator")
	}
	if explicit {
		if err := checkExisting(active); err != nil {
			return fmt.Errorf("previous Xray configuration cannot be safely restored: %w", err)
		}
	}
	if err := ValidateTyped("geoip.dat", ip); err != nil {
		return err
	}
	if err := ValidateTyped("geosite.dat", site); err != nil {
		return err
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(state, &fs); err != nil {
		return err
	}
	if uint64(fs.Bavail)*uint64(fs.Bsize) < uint64(len(ip)+len(site)+(64<<20)) {
		return errors.New("insufficient disk space for GeoData update and rollback")
	}
	stage, err := StagePair(state, ip, site)
	if err != nil {
		return err
	}
	journaled := false
	defer func() {
		if !journaled {
			os.RemoveAll(stage)
		}
	}()
	// Preserve additional immutable regular files and their names; reject any
	// unexpected entries rather than dropping a potentially used dependency.
	entries, err := os.ReadDir(active)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "geoip.dat" || name == "geosite.dat" || name == legacySourceFile {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
			return errors.New("unsafe existing additional asset")
		}
		if err := os.Link(filepath.Join(active, name), filepath.Join(stage, name)); err != nil {
			return err
		}
	}
	marker := baseSource{Name: "Geo-Aggregator"}
	a := sha256.Sum256(ip)
	b := sha256.Sum256(site)
	marker.IP = hex.EncodeToString(a[:])
	marker.Site = hex.EncodeToString(b[:])
	raw, _ := json.Marshal(marker)
	f, err := os.OpenFile(filepath.Join(stage, legacySourceFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if n, e := f.Write(raw); e != nil || n != len(raw) {
		f.Close()
		return io.ErrShortWrite
	}
	err = f.Sync()
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if err := syncDir(stage); err != nil {
		return err
	}
	if err := check(stage); err != nil {
		return fmt.Errorf("candidate Xray validation failed: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	candidate, err := legacyID(stage)
	if err != nil {
		return err
	}
	tx := legacyTxn{Stage: filepath.Base(stage), Previous: previous, Candidate: candidate, ExplicitBase: explicit}
	if err := writeLegacyTxn(state, tx); err != nil {
		// A durable link may exist even when the directory sync returned an error.
		journaled = true
		return err
	}
	journaled = true
	stop := func() error {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return runtime.Stop(c)
	}
	start := func() error {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if e := runtime.Start(c); e != nil {
			return e
		}
		h, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		return healthy(h)
	}
	if err := stop(); err != nil {
		return fmt.Errorf("Xray stop failed; recovery journal retained: %w", err)
	}
	failure := exchangeLegacy(state, stage)
	if failure == nil {
		failure = start()
	}
	if failure == nil {
		return clearLegacyTxn(state)
	}
	if err := stop(); err != nil {
		return errors.Join(failure, err)
	}
	if err := recoverLegacy(state, &tx, checkExisting); err != nil {
		return errors.Join(failure, err)
	}
	if err := start(); err != nil {
		return errors.Join(failure, err)
	}
	if err := clearLegacyTxn(state); err != nil {
		return errors.Join(failure, err)
	}
	return fmt.Errorf("new assets rejected; previous databases restored: %w", failure)
}
