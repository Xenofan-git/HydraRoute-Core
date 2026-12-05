package dnsservice

import (
	mdns "github.com/miekg/dns"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestStatisticsLifecycleAndBoundedHistory(t *testing.T) {
	m := New(filepath.Join(t.TempDir(), "dns.json"))
	c := m.Config()
	c.Port = freeDNSPort(t)
	c.Hosts = []Host{{Domain: "local.test", Address: "192.0.2.10"}}
	c.BlockingEnabled = true
	c.Rules = []Rule{{Domain: "blocked.test", Action: "block"}}
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	ask := func(name string) {
		q := new(mdns.Msg)
		q.SetQuestion(name+".", mdns.TypeA)
		cl := &mdns.Client{Timeout: time.Second}
		if _, _, e := cl.Exchange(q, net.JoinHostPort(c.Listen, strconv.Itoa(c.Port))); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(want uint64) {
		t.Helper()
		for i := 0; i < 100; i++ {
			if m.Statistics().Stats.Total == want {
				return
			}
			time.Sleep(time.Millisecond * 5)
		}
		t.Fatalf("stats: %+v", m.Statistics())
	}
	ask("local.test")
	wait(0)
	c.StatisticsEnabled = true
	c.StatisticsLogEnabled = true
	c.StatisticsLimit = 2
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	ask("local.test")
	ask("blocked.test")
	ask("local.test")
	wait(3)
	s := m.Statistics()
	if s.Stats.Success != 2 || s.Stats.Blocked != 1 || len(s.Queries) != 2 || s.Queries[0].Domain != "local.test" || s.Queries[1].Domain != "blocked.test" {
		t.Fatalf("%+v", s)
	}
	if len(s.TopBlocked) != 1 || s.TopBlocked[0].Count != 1 {
		t.Fatal(s.TopBlocked)
	}
	old, _ := m.statistics.begin()
	m.ResetStatistics()
	q := new(mdns.Msg)
	q.SetQuestion("old.test.", mdns.TypeA)
	r := new(mdns.Msg)
	r.SetReply(q)
	m.statistics.record(old, q, r, false, nil, time.Millisecond)
	wait(0)
	if len(m.Statistics().Queries) != 0 {
		t.Fatal("history survived reset")
	}
	ask("local.test")
	wait(1)
	c.StatisticsEnabled = false
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	ask("local.test")
	wait(1)
	c.StatisticsLogEnabled = false
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	if len(m.Statistics().Queries) != 0 {
		t.Fatal("disabled log retained history")
	}
	if !m.Status()["running"].(bool) {
		t.Fatal("listener stopped")
	}
	n := New(m.path)
	if n.Statistics().Enabled || n.Statistics().LogEnabled || n.Statistics().Limit != 2 || n.Statistics().Stats.Total != 0 {
		t.Fatal("settings not persisted or history unexpectedly persisted")
	}
}
