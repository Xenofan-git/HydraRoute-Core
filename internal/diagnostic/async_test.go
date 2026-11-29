package diagnostic

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticAsyncBoundedAndDrain(t *testing.T) {
	j := New(filepath.Join(t.TempDir(), "diagnostics"))
	j.StartAsync()
	j.diskMu.Lock()
	locked := true
	defer func() {
		if locked {
			j.diskMu.Unlock()
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = j.Close(ctx)
	}()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		value := map[string]string{"value": "original"}
		j.Append("immutable", value)
		value["value"] = "mutated"
		for i := 1; i < QueueLimit+20; i++ {
			j.Append("event", map[string]string{"id": fmt.Sprint(i)})
		}
		_ = j.Status()
		_ = j.SampleDue(time.Now())
	}()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("monitoring blocked behind storage lock")
	}
	st := j.Status()
	if !st.Async || st.Pending != QueueLimit || st.Dropped != 20 || st.WriteErrors != 0 {
		t.Fatal(st)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	err := j.Close(ctx)
	cancel()
	if err == nil {
		t.Fatal("close did not respect blocked storage")
	}
	j.Append("closed", nil)
	if j.Status().Dropped != 21 {
		t.Fatal(j.Status())
	}
	j.diskMu.Unlock()
	locked = false
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err = j.Close(ctx); err != nil {
		t.Fatal(err)
	}
	st = j.Status()
	if st.Async || st.Pending != 0 || st.Dropped != 21 || st.WriteErrors != 0 {
		t.Fatal(st)
	}
	rows, err := j.Recent(200)
	if err != nil || len(rows) != 200 || !strings.Contains(string(rows[0].Data), `"id":"255"`) {
		t.Fatal(len(rows), err)
	}
	// A separate small queue test checks the immutable payload after drain.
	k := New(filepath.Join(t.TempDir(), "copy"))
	k.StartAsync()
	m := map[string]string{"value": "original"}
	k.Append("immutable", m)
	m["value"] = "mutated"
	if err = k.Close(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err = k.Recent(1)
	if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].Data), "original") {
		t.Fatal(rows, err)
	}
}

func TestDiagnosticAsyncFailureBackoff(t *testing.T) {
	j := New(filepath.Join(t.TempDir(), "diagnostics"))
	if err := j.ensureDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(j.dir, 0755); err != nil {
		t.Fatal(err)
	}
	j.StartAsync()
	j.diskMu.Lock()
	for i := 0; i < 10; i++ {
		j.Append("event", map[string]int{"i": i})
	}
	j.diskMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := j.Close(ctx); err != nil {
		t.Fatal(err)
	}
	st := j.Status()
	if st.Pending != 0 || st.WriteErrors != 1 || st.Dropped != 10 || st.LastError == "" {
		t.Fatal(st)
	}
}
