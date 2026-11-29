package geodata

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestValidateTypedItemSemantics(t *testing.T) {
	site := field(2, []byte("example.test"))
	ip := field(1, []byte{192, 0, 2, 0})
	for _, tc := range []struct {
		label, name string
		item        []byte
		valid       bool
	}{
		{"default domain type", "geosite.dat", site, true},
		{"explicit domain type", "geosite.dat", append(intfield(1, 2), site...), true},
		{"invalid enum", "geosite.dat", append(intfield(1, 4), site...), false},
		{"wrong domain type wire", "geosite.dat", append(field(1, []byte{2}), site...), false},
		{"wrong domain value wire", "geosite.dat", append(slices.Clone(site), intfield(2, 1)...), false},
		{"invalid UTF8", "geosite.dat", field(2, []byte{0xff}), false},
		{"missing domain", "geosite.dat", intfield(1, 2), false},
		{"default CIDR prefix", "geoip.dat", ip, true},
		{"explicit IPv4 prefix", "geoip.dat", append(slices.Clone(ip), intfield(2, 24)...), true},
		{"explicit IPv6 prefix", "geoip.dat", append(field(1, make([]byte, 16)), intfield(2, 128)...), true},
		{"invalid prefix", "geoip.dat", append(slices.Clone(ip), intfield(2, 33)...), false},
		{"wrong CIDR prefix wire", "geoip.dat", append(slices.Clone(ip), field(2, []byte{24})...), false},
		{"wrong CIDR address wire", "geoip.dat", append(slices.Clone(ip), intfield(1, 1)...), false},
		{"invalid address length", "geoip.dat", field(1, []byte{192, 0, 2}), false},
		{"site as IP", "geoip.dat", site, false},
		{"IP as site", "geosite.dat", ip, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			data := field(1, append(field(1, []byte("TEST")), field(2, tc.item)...))
			if err := ValidateTyped(tc.name, data); (err == nil) != tc.valid {
				t.Fatalf("valid=%v, err=%v", tc.valid, err)
			}
		})
	}
}

func TestValidateTypedChecksAllItems(t *testing.T) {
	entry := field(1, []byte("TEST"))
	good := field(2, []byte("example.test"))
	for i := 0; i < 205; i++ {
		entry = append(entry, field(2, good)...)
	}
	entry = append(entry, field(2, append(field(1, []byte{2}), good...))...)
	data := field(1, entry)
	if _, err := Browse("geosite.dat", data, "test", 0, 200); err != nil {
		t.Fatalf("first page: %v", err)
	}
	if err := ValidateTyped("geosite.dat", data); err == nil {
		t.Fatal("invalid item after first page accepted")
	}
}

func TestValidateTypedInstalledFixture(t *testing.T) {
	dir := os.Getenv("HRCORE_TEST_XRAY_ASSETS")
	if dir == "" {
		t.Skip("set HRCORE_TEST_XRAY_ASSETS for local asset fixture")
	}
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		t.Run(name, func(t *testing.T) {
			data, err := readCandidate(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateTyped(name, data); err != nil {
				t.Fatal(err)
			}
		})
	}
}
