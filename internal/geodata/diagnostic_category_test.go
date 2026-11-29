package geodata

import "testing"

func TestDiagnosticCategoryExpansion(t *testing.T) {
	domain := func(kind uint64, value string, attr string) []byte {
		item := append(intfield(1, kind), field(2, []byte(value))...)
		if attr != "" {
			item = append(item, field(3, field(1, []byte(attr)))...)
		}
		return field(2, item)
	}
	entry := field(1, []byte("TEST"))
	entry = append(entry, domain(2, "example.test", "one")...)
	entry = append(entry, domain(3, "a.example.test", "")...)
	entry = append(entry, domain(1, "^sample", "one")...)
	data := field(1, entry)
	all, err := DiagnosticCategory("geosite.dat", data, "test", 3)
	if err != nil || len(all) != 3 || all[0] != "domain:example.test" || all[1] != "full:a.example.test" || all[2] != "regexp:^sample" {
		t.Fatal(all, err)
	}
	attrs, err := DiagnosticCategory("geosite.dat", data, "test@one", 3)
	if err != nil || len(attrs) != 2 || attrs[1] != "regexp:^sample" {
		t.Fatal(attrs, err)
	}
	for _, selector := range []string{"test@!one", "missing", "test@absent"} {
		if out, err := DiagnosticCategory("geosite.dat", data, selector, 3); err == nil || out != nil {
			t.Fatal(selector, out, err)
		}
	}
	if out, err := DiagnosticCategory("geosite.dat", data, "test", 2); err == nil || out != nil {
		t.Fatal(out, err)
	}
	if out, err := DiagnosticCategory("geosite.dat", append(append([]byte{}, data...), data...), "test", 10); err == nil || out != nil {
		t.Fatal(out, err)
	}
	ip := append(field(1, []byte("TEST")), field(2, append(field(1, []byte{192, 0, 2, 0}), intfield(2, 24)...))...)
	ips, err := DiagnosticCategory("geoip.dat", field(1, ip), "test", 10)
	if err != nil || len(ips) != 1 || ips[0] != "192.0.2.0/24" {
		t.Fatal(ips, err)
	}
	for _, selector := range []string{"!test", "test@one"} {
		if _, err := DiagnosticCategory("geoip.dat", field(1, ip), selector, 10); err == nil {
			t.Fatal(selector)
		}
	}
	if out, err := DiagnosticCategory("geoip.dat", field(1, append(ip, intfield(3, 1)...)), "test", 10); err == nil || out != nil {
		t.Fatal(out, err)
	}
}
