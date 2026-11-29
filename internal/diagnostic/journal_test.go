package diagnostic

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDiagnosticRotationAndReload(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "diagnostics")
	j := New(dir)
	j.limit = 512
	for i := 0; i < 100; i++ {
		j.Append("test", map[string]any{"n": i, "pad": strings.Repeat("x", 100)})
	}
	for i := 0; i < Files; i++ {
		info, err := os.Stat(j.path(i))
		if err != nil || info.Size() > 512 || info.Mode().Perm() != 0600 {
			t.Fatal(i, info, err)
		}
	}
	if _, err := os.Stat(j.path(Files)); !os.IsNotExist(err) {
		t.Fatal("unexpected fifth file")
	}
	r, err := j.Recent(200)
	if err != nil || len(r) < 2 || !strings.Contains(string(r[0].Data), `"n":99`) {
		t.Fatal(r, err)
	}
	if err = j.SetExtended(true); err != nil {
		t.Fatal(err)
	}
	reload := New(dir)
	reload.limit = 512
	if !reload.Status().Extended || reload.Status().ExtendedUntil.Sub(time.Now()) < 23*time.Hour {
		t.Fatal(reload.Status())
	}
	if !reload.SampleDue(time.Now()) || reload.SampleDue(time.Now()) {
		t.Fatal("sample throttle")
	}
	if err = reload.SetExtended(false); err != nil || New(dir).Status().Extended {
		t.Fatal(err)
	}
}
func TestDiagnosticWriteFailureAndUnsafePath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "diagnostics")
	j := New(dir)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "protected")
	if err := os.WriteFile(outside, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, j.path(0)); err != nil {
		t.Fatal(err)
	}
	j.Append("test", map[string]int{"a": 1})
	j.Append("test", map[string]int{"a": 2})
	st := j.Status()
	if st.WriteErrors != 1 || st.Dropped != 2 || st.LastError == "" {
		t.Fatal(st)
	}
	b, err := os.ReadFile(outside)
	if err != nil || string(b) != "untouched" {
		t.Fatal(string(b), err)
	}
	if err = os.Remove(j.path(0)); err != nil {
		t.Fatal(err)
	}
	j.retryAt = time.Time{}
	j.Append("test", map[string]int{"a": 3})
	if j.Status().LastError != "" {
		t.Fatal(j.Status())
	}
}
func TestDiagnosticConcurrentAppendAndPartialLine(t *testing.T) {
	j := New(filepath.Join(t.TempDir(), "diagnostics"))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				j.Append("event", map[string]string{"id": fmt.Sprintf("%d-%d", i, k)})
			}
		}(i)
	}
	wg.Wait()
	r, e := j.Recent(200)
	if e != nil || len(r) != 160 {
		t.Fatal(len(r), e)
	}
	f, e := os.OpenFile(j.path(0), os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.WriteString("{partial")
	f.Close()
	j.Append("after", map[string]int{"ok": 1})
	r, e = j.Recent(200)
	if e != nil || len(r) != 161 || r[0].Kind != "after" {
		t.Fatal(len(r), e)
	}
}
func TestDiagnosticExpiry(t *testing.T) {
	j := New(filepath.Join(t.TempDir(), "diagnostics"))
	j.until = time.Now().Add(-time.Second)
	if j.Status().Extended {
		t.Fatal("expired still enabled")
	}
	now := time.Now()
	if !j.SampleDue(now) || j.SampleDue(now.Add(30*time.Second)) || !j.SampleDue(now.Add(time.Minute)) {
		t.Fatal("normal sampling")
	}
}
