package panelupdate

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestReleaseCheck(t *testing.T) {
	for _, tc := range []struct {
		tag, phase string
		status     int
		assets     bool
	}{{"v1.2.3", "available", 200, true}, {"v1.0.0", "current", 200, true}, {"v0.9.9", "current", 200, true}, {"../../bad", "error", 200, true}, {"v1.2.3", "error", 200, false}, {"", "no_release", 404, false}} {
		a := &Agent{status: Status{Installed: "v1.0.0", Phase: "checking"}, client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != releaseAPI {
				t.Fatal(r.URL)
			}
			assets := "[]"
			if tc.assets {
				assets = `[{"name":"` + assetName() + `","size":100},{"name":"SHA256SUMS","size":90}]`
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"tag_name":"` + tc.tag + `","assets":` + assets + `}`))}, nil
		})}}
		a.lookup()
		s := a.snapshot()
		if s.Phase != tc.phase || s.Ready != (tc.phase == "available") {
			t.Fatal(tc, s)
		}
		rr := httptest.NewRecorder()
		a.ServeHTTP(rr, httptest.NewRequest("POST", "/install", strings.NewReader(`{"tag":"v9.9.9"}`)))
		if rr.Code != 409 {
			t.Fatal(rr.Code)
		}
	}
}
func TestChecksums(t *testing.T) {
	h := strings.Repeat("a", 64)
	if v, e := checksum([]byte(h+"  "+assetName()+"\n"), assetName()); e != nil || v != h {
		t.Fatal(v, e)
	}
	for _, bad := range []string{"", h + " other", h + " " + assetName() + "\n" + h + " " + assetName(), "bad " + assetName()} {
		if _, e := checksum([]byte(bad), assetName()); e == nil {
			t.Fatal("accepted invalid checksum")
		}
	}
}
func TestAtomicInstallAndRollback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		d := t.TempDir()
		path := filepath.Join(d, "hrapi")
		candidate := path + ".new"
		if e := os.WriteFile(path, []byte("old"), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(candidate, []byte("new"), 0755); e != nil {
			t.Fatal(e)
		}
		restarts := 0
		restart := func() error { restarts++; return nil }
		ready := func(v string, wasRunning bool) error {
			if !wasRunning {
				t.Fatal("running status lost")
			}
			if fail && v == "v1.1.0" {
				return errors.New("readiness failure")
			}
			return nil
		}
		e := swapBinary(path, candidate, "v1.0.0", "v1.1.0", true, func(string) {}, restart, ready)
		data, _ := os.ReadFile(path)
		backup, _ := os.ReadFile(path + ".update-backup")
		if string(backup) != "old" {
			t.Fatal("backup lost")
		}
		if fail {
			if e == nil || string(data) != "old" || restarts != 2 {
				t.Fatal(e, string(data), restarts)
			}
		} else {
			if e != nil || string(data) != "new" || restarts != 1 {
				t.Fatal(e, string(data), restarts)
			}
		}
		if _, e := os.Stat(path + ".update-pending"); !os.IsNotExist(e) {
			t.Fatal("pending marker not removed", e)
		}
	}
}
func TestInterruptedUpdateRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hrapi")
	for name, value := range map[string]string{path: "new", path + ".update-backup": "old", path + ".update-pending": `{"Old":"v1.0.0","WasRunning":true}`} {
		if e := os.WriteFile(name, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	e := recoverPending(path, func() error { return nil }, func(v string, running bool) error {
		if v != "v1.0.0" || !running {
			t.Fatal(v, running)
		}
		return nil
	})
	data, _ := os.ReadFile(path)
	if e != nil || string(data) != "old" {
		t.Fatal(e, string(data))
	}
}
