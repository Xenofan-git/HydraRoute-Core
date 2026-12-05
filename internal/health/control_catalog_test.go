package health

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEditableCatalogValidationAndSelection(t *testing.T) {
	entries := []Control{{ID: "custom-a", Name: "DNS", Protocol: "DoH", Host: "77.88.8.8", TLSName: "common.dot.dns.yandex.net"}, {ID: "custom-b", Name: "Site", Protocol: "HTTPS", Host: "example.org"}}
	cat, err := NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.ControlCatalog = cat
	settings.ControlIDs = "custom-b,custom-a"
	if err = settings.Validate(); err != nil {
		t.Fatal(err)
	}
	selected, err := settings.SelectedControls()
	if err != nil || len(selected) != 2 || selected[0].Host != "example.org" || selected[1].TLSName != entries[0].TLSName {
		t.Fatal(selected, err)
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	var restored Settings
	if err = json.Unmarshal(raw, &restored); err != nil || restored != settings {
		t.Fatal(restored, err)
	}
	if !strings.Contains(string(raw), `"control_catalog":[{`) {
		t.Fatal(string(raw))
	}
	entries[0].Host = "1.1.1.1"
	if again, _ := cat.Entries(); again[0].Host != "77.88.8.8" {
		t.Fatal("mutable catalog")
	}
	for _, host := range []string{"127.0.0.1", "192.168.1.1", "169.254.169.254", "100.64.1.1", "::1", "https://example.org", "example.org:443", "example.org/path", "localhost", "host.LOCAL", "127.1", "0x7f.0.0.1", "224.0.0.1", "240.0.0.1"} {
		bad := entries[0]
		bad.Host = host
		if _, err = NewCatalog([]Control{bad}); err == nil {
			t.Fatal("accepted", host)
		}
	}
	bad := entries[0]
	bad.Protocol = "TCP"
	if _, err = NewCatalog([]Control{bad}); err == nil {
		t.Fatal("accepted unsupported protocol")
	}
	if _, err = NewCatalog([]Control{entries[0], entries[0]}); err == nil {
		t.Fatal("accepted duplicate ID")
	}
	if _, err = NewCatalog(make([]Control, MaxControls+1)); err == nil {
		t.Fatal("accepted excess controls")
	}
	settings.ControlIDs = "missing"
	if settings.Validate() == nil {
		t.Fatal("accepted unknown selection")
	}
	settings.ControlIDs = ""
	if settings.Validate() == nil {
		t.Fatal("accepted empty enabled WAN selection")
	}
	settings.Enabled = false
	settings.WANEnabled = false
	settings.AdaptiveEnabled = false
	settings.ControlCatalog, _ = NewCatalog(nil)
	if err = settings.Validate(); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.SelectedControls(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	raw, _ = json.Marshal(settings)
	if !strings.Contains(string(raw), `"control_catalog":[]`) {
		t.Fatal(string(raw))
	}
}
