package geodata

import (
	"google.golang.org/protobuf/encoding/protowire"
	"testing"
)

func intfield(n protowire.Number, v uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, n, protowire.VarintType), v)
}
func TestBrowseCategoryPages(t *testing.T) {
	entry := field(1, []byte("EXAMPLE"))
	for i := 0; i < 205; i++ {
		entry = append(entry, field(2, append(intfield(1, 2), field(2, []byte("example.com"))...))...)
	}
	data := field(1, entry)
	cat, err := Browse("geosite.dat", data, "", 0, 200)
	if err != nil || cat.Total != 1 || cat.Categories[0].Tag != "example" || cat.Categories[0].Count != 205 {
		t.Fatalf("%+v %v", cat, err)
	}
	page, err := Browse("geosite.dat", data, "example", 200, 200)
	if err != nil || page.Total != 205 || len(page.Items) != 5 || page.Items[0] != "domain:example.com" {
		t.Fatalf("%+v %v", page, err)
	}
	if _, err := Browse("geosite.dat", data, "missing", 0, 200); err == nil {
		t.Fatal("missing tag accepted")
	}
	if _, err := Browse("geosite.dat", append(data, 0xff), "", 0, 200); err == nil {
		t.Fatal("corrupt wire accepted")
	}
	if _, err := Browse("geosite.dat", append(data, data...), "", 0, 200); err == nil {
		t.Fatal("duplicate tag accepted")
	}
	ip := field(1, append(field(1, []byte("TEST")), field(2, append(field(1, []byte{192, 0, 2, 0}), intfield(2, 24)...))...))
	page, err = Browse("geoip.dat", ip, "test", 0, 200)
	if err != nil || len(page.Items) != 1 || page.Items[0] != "192.0.2.0/24" {
		t.Fatalf("%+v %v", page, err)
	}
}
