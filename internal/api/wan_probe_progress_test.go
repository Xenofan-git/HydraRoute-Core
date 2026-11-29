package api

import (
	"os"
	"testing"
	"time"
)

func TestExpectedObservatoryTags(t *testing.T) {
	tags, err := expectedObservatoryTags([]byte(`{"observatory":{"subjectSelector":["node-","node-a"]},"outbounds":[{"tag":"node-a"},{"tag":"node-b"},{"tag":"other"}]}`))
	if err != nil || len(tags) != 2 || !tags["node-a"] || !tags["node-b"] {
		t.Fatal(tags, err)
	}
	for _, tc := range []struct {
		tags []string
		want bool
	}{
		{nil, false}, {[]string{"node-a"}, false}, {[]string{"node-a", "node-a"}, false},
		{[]string{"node-a", "node-b", "node-a"}, false}, {[]string{"node-a", "node-b", "other"}, false}, {[]string{"node-b", "node-a"}, true},
	} {
		if completedExpectedTags(tags, tc.tags) != tc.want {
			t.Fatal(tc)
		}
	}
	if completedExpectedTags(nil, nil) {
		t.Fatal("empty completion")
	}
}

func waitForTrackedWANEvent(t *testing.T, s *Server) {
	t.Helper()
	if os.Getenv("HR_TEST_TRACKED") != "1" {
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range s.events.List(100, 0) {
			if e.Type == "observatory_probe_completed" {
				return
			}
			if e.Type == "observatory_probe_incomplete" || e.Type == "observatory_probe_unverifiable" || e.Type == "observatory_probe_timeout" {
				t.Fatalf("unexpected progress event: %+v", e)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("tracked completion event not received")
}
