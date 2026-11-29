package health

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"unicode"
)

// Catalog stores a canonical JSON array in a comparable value, so settings
// snapshots retain value semantics during concurrent health checks.
// The zero value denotes the built-in catalog; an explicit [] is distinct.
type Catalog string

const MaxControls = 16
const MaxSettingsBytes = 32768

var controlIDPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,40}$")
var hostLabelPattern = regexp.MustCompile("^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")

func (c Catalog) MarshalJSON() ([]byte, error) {
	if c == "" {
		return []byte("null"), nil
	}
	return []byte(c), nil
}

func (c *Catalog) UnmarshalJSON(data []byte) error {
	if len(data) > MaxSettingsBytes || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("invalid control catalog")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var entries []Control
	if err := d.Decode(&entries); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("invalid control catalog")
	}
	value, err := NewCatalog(entries)
	if err != nil {
		return err
	}
	*c = value
	return nil
}

func NewCatalog(entries []Control) (Catalog, error) {
	if err := validateCatalog(entries); err != nil {
		return "", err
	}
	if entries == nil {
		entries = []Control{}
	}
	b, err := json.Marshal(entries)
	return Catalog(b), err
}
func (c Catalog) Entries() ([]Control, error) {
	if c == "" {
		return Controls(), nil
	}
	var entries []Control
	if err := json.Unmarshal([]byte(c), &entries); err != nil {
		return nil, err
	}
	if err := validateCatalog(entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func validControlHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return publicIPv4(ip) && !strings.Contains(host, ":")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !hostLabelPattern.MatchString(label) {
			return false
		}
	}
	// Reject numeric-only final labels and single-label/local-only names.
	last := strings.ToLower(labels[len(labels)-1])
	if last == "local" || last == "localhost" || last == "internal" || last == "invalid" || last == "test" {
		return false
	}
	return strings.IndexFunc(last, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }) >= 0
}

func validateCatalog(entries []Control) error {
	if len(entries) > MaxControls {
		return fmt.Errorf("at most %d WAN control resources are allowed", MaxControls)
	}
	ids := map[string]bool{}
	for _, c := range entries {
		if !controlIDPattern.MatchString(c.ID) || ids[c.ID] {
			return fmt.Errorf("invalid or duplicate control ID")
		}
		ids[c.ID] = true
		if strings.TrimSpace(c.Name) == "" || len(c.Name) > 160 || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 {
			return fmt.Errorf("invalid control name")
		}
		if !validControlHost(c.Host) {
			return fmt.Errorf("control host must be a public IPv4 address or domain")
		}
		switch c.Protocol {
		case "HTTPS", "DoH", "DoT", "Do53":
		default:
			return fmt.Errorf("unsupported control protocol")
		}
		if c.TLSName != "" && (c.Protocol == "Do53" || !validControlHost(c.TLSName)) {
			return fmt.Errorf("invalid control TLS domain")
		}
	}
	return nil
}

func (s Settings) EffectiveControlIDs() string {
	if s.ControlCatalog == "" && s.ControlIDs == "" {
		return DefaultControlIDs
	}
	return s.ControlIDs
}

func (s Settings) SelectedControls() ([]Control, error) {
	entries, err := s.ControlCatalog.Entries()
	if err != nil {
		return nil, err
	}
	ids := s.EffectiveControlIDs()
	if ids == "" {
		if s.Enabled && s.WANEnabled {
			return nil, fmt.Errorf("select at least one WAN control resource")
		}
		return []Control{}, nil
	}
	return selectControls(entries, ids)
}
