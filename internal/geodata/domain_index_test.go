package geodata

import (
	"fmt"
	"testing"
)

func TestDomainIndexPreservesExactAndSuffix(t *testing.T) {
	domain := func(kind uint64, name string, attrs ...string) []byte {
		item := append(intfield(1, kind), field(2, []byte(name))...)
		for _, a := range attrs {
			item = append(item, field(3, field(1, []byte(a)))...)
		}
		return field(2, item)
	}
	entry := field(1, []byte("EXAMPLE"))
	for _, item := range [][]byte{
		domain(2, "Example.COM", "test"),
		domain(3, "exact.example.net", "test"),
		domain(2, "other.example.org"),
		domain(0, "keyword", "test"),
		domain(1, "^some.*", "test"),
		domain(2, "bad..example", "test"),
	} {
		entry = append(entry, item...)
	}
	data := field(1, entry)
	idx, err := BuildDomainIndex(data, "example@test")
	if err != nil {
		t.Fatal(err)
	}
	if idx.Size() != 2 || idx.Excluded != 3 {
		t.Fatalf("size=%d excluded=%d", idx.Size(), idx.Excluded)
	}
	for _, host := range []string{"example.com", "A.Example.COM.", "exact.example.net"} {
		if !idx.Match(host) {
			t.Errorf("missed %s", host)
		}
	}
	for _, host := range []string{"notexample.com", "a.exact.example.net", "other.example.org", "keyword.example", "bad..example"} {
		if idx.Match(host) {
			t.Errorf("incorrect match %s", host)
		}
	}
	for _, sel := range []string{"missing", "example@", "example@!test", "example@test@test"} {
		if _, err := BuildDomainIndex(data, sel); err == nil {
			t.Errorf("accepted %s", sel)
		}
	}
	if _, err := BuildDomainIndex(append(data, data...), "example"); err == nil {
		t.Fatal("duplicate category accepted")
	}
	if _, err := BuildDomainIndex(append(data, 0xff), "example"); err == nil {
		t.Fatal("corrupt data accepted")
	}
}

func TestDomainIndexBudgetAndDeduplication(t *testing.T) {
	entry := field(1, []byte("LARGE"))
	for j := 0; j <= maxDomainIndexKeys; j++ {
		item := append(intfield(1, 2), field(2, []byte(fmt.Sprintf("h%d.example", j)))...)
		entry = append(entry, field(2, item)...)
	}
	if idx, err := BuildDomainIndex(field(1, entry), "large"); err == nil || idx != nil {
		t.Fatal("over-budget index published")
	}
	item := field(2, append(intfield(1, 2), field(2, []byte("repeat.example"))...))
	entry = append(field(1, []byte("DUP")), append(item, item...)...)
	idx, err := BuildDomainIndex(field(1, entry), "dup")
	if err != nil || idx.Size() != 1 {
		t.Fatalf("duplicate key: %v %v", idx, err)
	}
}
