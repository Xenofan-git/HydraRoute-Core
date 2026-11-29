package api

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/state"
)

func txnFixtureProfile(id, version string) profiles.Profile {
	return profiles.Profile{ID: id, SourceID: "source", Enabled: true, Port: 16231, SubscriptionURL: "https://example.org/sub", CachedSubscription: "vless://00000000-0000-4000-8000-000000000001@edge.example:443#" + version, LastSubscriptionUpdate: 100}
}
func txnFixtureSelection(id, version string) state.Profile {
	return state.Profile{ID: id, SourceID: "source", PickMode: "manual", Picked: []parser.ServerKey{{Source: "source", Name: version}}}
}

// A separate process exits abruptly at each durable write boundary. No Go
// defers or graceful shutdown run in the child. All data is synthetic.
func TestSubscriptionTransactionCrashChild(t *testing.T) {
	dir := os.Getenv("HR_TXN_TEST_DIR")
	if dir == "" {
		t.Skip("subprocess only")
	}
	phase := os.Getenv("HR_TXN_TEST_PHASE")
	config := filepath.Join(dir, "private", "config.json")
	stateDir := filepath.Join(dir, "state")
	store := profiles.NewStore(filepath.Join(stateDir, "profiles"))
	oldA, oldB := txnFixtureProfile("alpha", "old"), txnFixtureProfile("beta", "old")
	newA, newB := txnFixtureProfile("alpha", "new"), txnFixtureProfile("beta", "new")
	change := &refreshedSelection{previous: txnFixtureSelection("alpha", "old"), next: txnFixtureSelection("alpha", "new")}
	if phase == "partial-journal" {
		f, err := os.CreateTemp(stateDir, ".subscription-txn-")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte("{partial transaction")); err != nil {
			t.Fatal(err)
		}
		if err = f.Sync(); err != nil {
			t.Fatal(err)
		}
		os.Exit(73)
	}
	u, err := prepareSubscriptionUndo(stateDir, config, []profiles.Profile{oldA, oldB}, map[string]*refreshedSelection{"alpha": change})
	if err != nil {
		t.Fatal(err)
	}
	crash := func(at string) {
		if phase == at {
			os.Exit(73)
		}
	}
	crash("journal")
	if err = writeTxnFile(filepath.Join(stateDir, "subscription-handoff.json"), []byte(`{"version":1,"pending":[]}`)); err != nil {
		t.Fatal(err)
	}
	crash("metadata")
	if err = writeTxnFile(config, []byte(`{"generation":"new"}`)); err != nil {
		t.Fatal(err)
	}
	crash("config")
	if err = store.Save(newA); err != nil {
		t.Fatal(err)
	}
	crash("first-profile")
	if err = store.Save(newB); err != nil {
		t.Fatal(err)
	}
	crash("second-profile")
	if err = service.SaveSelection(stateDir, change.next); err != nil {
		t.Fatal(err)
	}
	crash("selection")
	if err = u.commit(stateDir, config); err != nil {
		t.Fatal(err)
	}
	crash("commit")
	t.Fatal("unknown phase")
}

func TestSubscriptionTransactionRecoveryAtEveryWriteBoundary(t *testing.T) {
	for _, phase := range []string{"partial-journal", "journal", "metadata", "config", "first-profile", "second-profile", "selection", "commit"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			stateDir := filepath.Join(dir, "state")
			config := filepath.Join(dir, "private", "config.json")
			store := profiles.NewStore(filepath.Join(stateDir, "profiles"))
			for _, id := range []string{"alpha", "beta"} {
				if err := store.Save(txnFixtureProfile(id, "old")); err != nil {
					t.Fatal(err)
				}
			}
			if err := service.SaveSelection(stateDir, txnFixtureSelection("alpha", "old")); err != nil {
				t.Fatal(err)
			}
			oldConfig := []byte(`{"generation":"old"}`)
			if err := writeTxnFile(config, oldConfig); err != nil {
				t.Fatal(err)
			}
			original := map[string][]byte{}
			for _, id := range []string{"alpha", "beta"} {
				b, e := os.ReadFile(filepath.Join(stateDir, "profiles", id+".profile"))
				if e != nil {
					t.Fatal(e)
				}
				original[id] = b
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestSubscriptionTransactionCrashChild$")
			cmd.Env = append(os.Environ(), "HR_TXN_TEST_DIR="+dir, "HR_TXN_TEST_PHASE="+phase)
			out, err := cmd.CombinedOutput()
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 73 {
				t.Fatalf("unexpected subprocess result: %v %s", err, out)
			}
			recovered, err := RecoverSubscriptionStartup(stateDir, config)
			if err != nil || recovered != (phase != "commit" && phase != "partial-journal") {
				t.Fatal("startup recovery", recovered, err)
			}
			want := "old"
			if phase == "commit" {
				want = "new"
			}
			for _, id := range []string{"alpha", "beta"} {
				p, e := store.Get(id)
				if e != nil || p.CachedSubscription != txnFixtureProfile(id, want).CachedSubscription {
					t.Fatal(id, e)
				}
				if want == "old" {
					b, e := os.ReadFile(filepath.Join(stateDir, "profiles", id+".profile"))
					if e != nil || !bytes.Equal(b, original[id]) {
						t.Fatal("encrypted snapshot not restored exactly", id, e)
					}
				}
			}
			got, e := service.LoadSelection(stateDir, "alpha")
			if e != nil || len(got.Picked) != 1 || got.Picked[0].Name != want {
				t.Fatal("selection generation mismatch", e)
			}
			b, e := os.ReadFile(config)
			if e != nil || !bytes.Contains(b, []byte(want)) {
				t.Fatal("config generation mismatch", e)
			}
			_, e = os.Stat(filepath.Join(stateDir, "subscription-handoff.json"))
			if (want == "old" && !os.IsNotExist(e)) || (want == "new" && e != nil) {
				t.Fatal("metadata generation mismatch", e)
			}
			if again, e := RecoverSubscriptionStartup(stateDir, config); again || e != nil {
				t.Fatal("recovery not idempotent", again, e)
			}
		})
	}
}

func TestSubscriptionTransactionRejectsTamperedOrMisdirectedJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	config := filepath.Join(t.TempDir(), "private", "config.json")
	store := profiles.NewStore(filepath.Join(dir, "profiles"))
	p := txnFixtureProfile("alpha", "old")
	if err := store.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := writeTxnFile(config, []byte(`{"generation":"old"}`)); err != nil {
		t.Fatal(err)
	}
	u, err := prepareSubscriptionUndo(dir, config, []profiles.Profile{p}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverSubscriptionStartup(dir, filepath.Join(filepath.Dir(config), "other.json")); err == nil {
		t.Fatal("wrong config accepted")
	}
	u.Files[0].Data = []byte(`{"tampered":true}`)
	raw, _ := json.Marshal(u)
	if err = writeTxnFile(filepath.Join(dir, subscriptionTxnName), raw); err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverSubscriptionStartup(dir, config); err == nil {
		t.Fatal("corrupt snapshot accepted")
	}
	got, err := os.ReadFile(config)
	if err != nil || string(got) != `{"generation":"old"}` {
		t.Fatal("original modified", err)
	}
}

func TestSubscriptionTransactionFirstRunRestoresMissingConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	config := filepath.Join(t.TempDir(), "private", "config.json")
	store := profiles.NewStore(filepath.Join(dir, "profiles"))
	p := txnFixtureProfile("alpha", "old")
	if err := store.Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareSubscriptionUndo(dir, config, []profiles.Profile{p}, nil); err != nil {
		t.Fatal(err)
	}
	if err := writeTxnFile(config, []byte(`{"generation":"new"}`)); err != nil {
		t.Fatal(err)
	}
	if ok, err := RecoverSubscriptionStartup(dir, config); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatal("new config survived rollback", err)
	}
}

func TestRefreshCommitsWithoutRecoveryJournal(t *testing.T) {
	s := NewWithStateDir(apiSupervisor(t), filepath.Join(t.TempDir(), "state"))
	p := txnFixtureProfile("alpha", "old")
	if err := s.profileStore.Save(p); err != nil {
		t.Fatal(err)
	}
	s.subscriptionFetcher = func(context.Context, string) (string, error) {
		return txnFixtureProfile("alpha", "new").CachedSubscription, nil
	}
	if _, err := s.refreshProfilesLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.stateDir, subscriptionTxnName)); !os.IsNotExist(err) {
		t.Fatal("committed transaction left journal", err)
	}
}
