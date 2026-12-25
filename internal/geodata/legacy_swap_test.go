package geodata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func legacyFixture(t *testing.T) (string, string, []byte, []byte) {
	t.Helper()
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, "geo-assets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ip, site := presetFixture("geoip", "OLD"), presetFixture("geosite", "OLD")
	for name, data := range map[string][]byte{"geoip.dat": ip, "geosite.dat": site, "additional.dat": presetFixture("geosite", "EXTRA")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, b := sha256.Sum256(ip), sha256.Sum256(site)
	marker, _ := json.Marshal(baseSource{Name: "Geo-Aggregator", IP: hex.EncodeToString(a[:]), Site: hex.EncodeToString(b[:])})
	if err := os.WriteFile(filepath.Join(dir, legacySourceFile), marker, 0600); err != nil {
		t.Fatal(err)
	}
	return state, dir, ip, site
}
func TestLegacyAtomicPairAndRollback(t *testing.T) {
	for _, mode := range []string{"success", "preflight", "start", "health"} {
		t.Run(mode, func(t *testing.T) {
			state, dir, oldIP, _ := legacyFixture(t)
			ip, site := presetFixture("geoip", "NEW"), presetFixture("geosite", "NEW")
			f := &fakeRuntime{running: true, configured: true}
			if mode == "start" {
				f.failStartAt = 1
			}
			check := func(path string) error {
				if mode == "preflight" {
					return errors.New("invalid config")
				}
				if _, e := os.Stat(filepath.Join(path, "additional.dat")); e != nil {
					return e
				}
				return nil
			}
			healthCalls := 0
			health := func(context.Context) error {
				healthCalls++
				if mode == "health" && healthCalls == 1 {
					return errors.New("unhealthy")
				}
				return nil
			}
			err := ActivateLegacyPair(context.Background(), state, ip, site, check, f, health)
			current, _ := os.ReadFile(filepath.Join(dir, "geoip.dat"))
			if mode == "success" {
				if err != nil || string(current) != string(ip) || BaseSource(dir) != "Geo-Aggregator" {
					t.Fatalf("activation: %v", err)
				}
			} else {
				if err == nil || string(current) != string(oldIP) || !f.running {
					t.Fatalf("rollback: %v runtime %+v", err, f)
				}
				if mode == "preflight" && f.stops != 0 {
					t.Fatal("preflight stopped live runtime")
				}
			}
			if err := CheckLegacyReady(state); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "additional.dat")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestLegacyRecoveryBeforeAndAfterExchange(t *testing.T) {
	for _, swap := range []bool{false, true} {
		t.Run(map[bool]string{false: "before", true: "after"}[swap], func(t *testing.T) {
			state, dir, oldIP, _ := legacyFixture(t)
			stage, err := StagePair(state, presetFixture("geoip", "NEW"), presetFixture("geosite", "NEW"))
			if err != nil {
				t.Fatal(err)
			}
			oldID, _ := legacyID(dir)
			newID, _ := legacyID(stage)
			tx := legacyTxn{Stage: filepath.Base(stage), Previous: oldID, Candidate: newID}
			if err := writeLegacyTxn(state, tx); err != nil {
				t.Fatal(err)
			}
			if CheckLegacyReady(state) == nil {
				t.Fatal("pending transaction not detected")
			}
			if swap {
				if err := exchangeLegacy(state, stage); err != nil {
					t.Fatal(err)
				}
			}
			if err := recoverLegacy(state, &tx, func(string) error { return nil }); err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(filepath.Join(dir, "geoip.dat"))
			if string(got) != string(oldIP) {
				t.Fatal("old database not restored")
			}
			if err := clearLegacyTxn(state); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Opt-in real-provider and real-Xray acceptance. The live installation is
// read only; all changes and child processes use a private temporary state.
func TestLiveXrayLegacyPresetActivation(t *testing.T) {
	binary, assets := os.Getenv("HRCORE_TEST_XRAY"), os.Getenv("HRCORE_TEST_XRAY_ASSETS")
	if binary == "" || assets == "" || os.Getenv("HRCORE_TEST_GEO_PRESET") != "Geo-Aggregator" {
		t.Skip("requires real Xray and provider opt-in")
	}
	state := t.TempDir()
	dir := filepath.Join(state, "geo-assets")
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	oldIP, err := os.ReadFile(filepath.Join(assets, "geoip.dat"))
	if err != nil {
		t.Fatal(err)
	}
	oldSite, err := os.ReadFile(filepath.Join(assets, "geosite.dat"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"geoip.dat": oldIP, "geosite.dat": oldSite, "additional.dat": oldSite} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, b := sha256.Sum256(oldIP), sha256.Sum256(oldSite)
	marker, _ := json.Marshal(baseSource{Name: "Geo-Aggregator", IP: hex.EncodeToString(a[:]), Site: hex.EncodeToString(b[:])})
	if err := os.WriteFile(filepath.Join(dir, legacySourceFile), marker, 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(state, "config.json")
	cfg := `{"log":{"loglevel":"warning"},"inbounds":[],"outbounds":[{"protocol":"freedom","tag":"direct"}],"routing":{"rules":[{"type":"field","domain":["geosite:google","ext:additional.dat:google"],"outboundTag":"direct"},{"type":"field","ip":["geoip:private"],"outboundTag":"direct"}]}}`
	if err := os.WriteFile(config, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	check := (XrayCheck{Binary: binary, Config: config, Timeout: 20 * time.Second}).Check
	if err := check(dir); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	result, err := FetchPreset(ctx, "Geo-Aggregator")
	if err != nil {
		t.Fatal(err)
	}
	var ip, site []byte
	for _, a := range result {
		if a.Kind == "geoip" {
			ip = a.Data
		} else {
			site = a.Data
		}
	}
	r := &isolatedXrayRuntime{binary: binary, config: config, assets: dir}
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r.IsRunning() {
			_ = r.Stop(context.Background())
		}
	}()
	healthy := func(context.Context) error {
		if !r.IsRunning() {
			return errors.New("Xray stopped")
		}
		return nil
	}
	if err := ActivateLegacyPair(ctx, state, ip, site, check, r, healthy); err != nil {
		t.Fatal(err)
	}
	if BaseSource(dir) != "Geo-Aggregator" {
		t.Fatal("base identity lost")
	}
	extra, err := os.ReadFile(filepath.Join(dir, "additional.dat"))
	if err != nil || string(extra) != string(oldSite) {
		t.Fatal("additional database lost")
	}
	attempts := 0
	err = ActivateLegacyPair(ctx, state, oldIP, oldSite, check, r, func(c context.Context) error {
		attempts++
		if attempts == 1 {
			return errors.New("simulated health failure")
		}
		return healthy(c)
	})
	if err == nil || attempts != 2 {
		t.Fatalf("rollback %v attempts=%d", err, attempts)
	}
	active, err := os.ReadFile(filepath.Join(dir, "geoip.dat"))
	if err != nil || sha256.Sum256(active) != sha256.Sum256(ip) {
		t.Fatal("previous active pair not restored")
	}
	if err := CheckLegacyReady(state); err != nil {
		t.Fatal(err)
	}
	t.Log("real provider pair applied; additional asset retained; previous pair restored after simulated health failure")
}

func TestExplicitLegacyBasePreservesIncompleteRollback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		state, dir, _, oldSite := legacyFixture(t)
		if err := os.Remove(filepath.Join(dir, "geoip.dat")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, legacySourceFile)); err != nil {
			t.Fatal(err)
		}
		ip, site := presetFixture("geoip", "NEW"), presetFixture("geosite", "NEW")
		f := &fakeRuntime{running: true, configured: true}
		check := func(path string) error {
			for _, name := range []string{"geoip.dat", "geosite.dat", "additional.dat"} {
				if _, err := os.Stat(filepath.Join(path, name)); err != nil {
					return err
				}
			}
			return nil
		}
		checkExisting := func(path string) error {
			_, err := os.Stat(filepath.Join(path, "geosite.dat"))
			return err
		}
		calls := 0
		health := func(context.Context) error {
			calls++
			if fail && calls == 1 {
				return errors.New("unhealthy")
			}
			return nil
		}
		if err := ActivateLegacyPair(context.Background(), state, ip, site, check, f, health); err == nil || f.stops != 0 {
			t.Fatal("implicit replacement accepted")
		}
		err := ActivateLegacyPairExplicit(context.Background(), state, ip, site, check, checkExisting, f, health)
		got, _ := os.ReadFile(filepath.Join(dir, "geosite.dat"))
		if fail {
			if err == nil || string(got) != string(oldSite) || !f.running {
				t.Fatalf("incomplete rollback failed: %v", err)
			}
			if _, e := os.Stat(filepath.Join(dir, "geoip.dat")); !os.IsNotExist(e) {
				t.Fatal("old missing GeoIP not preserved", e)
			}
		} else {
			if err != nil || string(got) != string(site) || BaseSource(dir) != "Geo-Aggregator" {
				t.Fatalf("initial activation failed: %v", err)
			}
		}
		if err := CheckLegacyReady(state); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "additional.dat")); err != nil {
			t.Fatal("additional asset lost")
		}
	}
}

func TestExplicitLegacyStartupRecoveryWithMissingPreviousGeoIP(t *testing.T) {
	state, dir, _, oldSite := legacyFixture(t)
	if err := os.Remove(filepath.Join(dir, "geoip.dat")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, legacySourceFile)); err != nil {
		t.Fatal(err)
	}
	stage, err := StagePair(state, presetFixture("geoip", "NEW"), presetFixture("geosite", "NEW"))
	if err != nil {
		t.Fatal(err)
	}
	oldID, _ := legacyID(dir)
	newID, _ := legacyID(stage)
	if err := writeLegacyTxn(state, legacyTxn{Stage: filepath.Base(stage), Previous: oldID, Candidate: newID, ExplicitBase: true}); err != nil {
		t.Fatal(err)
	}
	if err := exchangeLegacy(state, stage); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(state, "fake-xray")
	config := filepath.Join(state, "config.json")
	// The old config requires GeoSite only; no fabricated GeoIP is needed.
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ -s \"$XRAY_LOCATION_ASSET/geosite.dat\" ] && [ ! -e \"$XRAY_LOCATION_ASSET/geoip.dat\" ]\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverLegacyStartup(state, dir, binary, config)
	if err != nil || !recovered {
		t.Fatalf("recovery failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "geosite.dat"))
	if err != nil || string(got) != string(oldSite) {
		t.Fatal("old GeoSite not restored")
	}
	if _, err := os.Stat(filepath.Join(dir, "geoip.dat")); !os.IsNotExist(err) {
		t.Fatal("old incomplete state not restored")
	}
	if err := CheckLegacyReady(state); err != nil {
		t.Fatal(err)
	}
}
