package geodata

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

// DiagnosticCategory expands an entire supported category or returns an error.
// Never return an incomplete set as though it were the whole category.
func DiagnosticCategory(name string, data []byte, selector string, limit int) ([]string, error) {
	if !browseTag.MatchString(selector) || limit < 1 || limit > 100000 {
		return nil, fmt.Errorf("invalid diagnostic selector or limit")
	}
	parts := strings.Split(selector, "@")
	if parts[0] == "" || strings.Contains(parts[0], "!") {
		return nil, fmt.Errorf("unsupported category selector")
	}
	if name == "geoip.dat" && len(parts) > 1 {
		return nil, fmt.Errorf("unsupported IP attributes")
	}
	required := map[string]bool{}
	for _, v := range parts[1:] {
		if v == "" || strings.HasPrefix(v, "!") || required[v] {
			return nil, fmt.Errorf("unsupported attribute selector")
		}
		required[v] = true
	}
	if err := Validate(name, data); err != nil {
		return nil, err
	}
	found := false
	out := []string{}
	seen := map[string]bool{}
	err := walkFields(data, func(n protowire.Number, t protowire.Type, entry []byte) error {
		if n != 1 || t != protowire.BytesType {
			return nil
		}
		code := ""
		reverse := false
		if err := walkFields(entry, func(n protowire.Number, t protowire.Type, v []byte) error {
			if n == 1 && t == protowire.BytesType {
				code = string(v)
			}
			if name == "geoip.dat" && n == 3 && t == protowire.VarintType {
				v, _ := protowire.ConsumeVarint(v)
				reverse = v != 0
			}
			return nil
		}); err != nil {
			return err
		}
		if !strings.EqualFold(code, parts[0]) {
			return nil
		}
		if found || reverse {
			return fmt.Errorf("duplicate or reversed category")
		}
		found = true
		return walkFields(entry, func(n protowire.Number, t protowire.Type, item []byte) error {
			if n != 2 || t != protowire.BytesType {
				return nil
			}
			if len(required) > 0 {
				attrs := map[string]bool{}
				if err := walkFields(item, func(n protowire.Number, t protowire.Type, v []byte) error {
					if n != 3 || t != protowire.BytesType {
						return nil
					}
					return walkFields(v, func(n protowire.Number, t protowire.Type, b []byte) error {
						if n == 1 && t == protowire.BytesType {
							attrs[string(b)] = true
						}
						return nil
					})
				}); err != nil {
					return err
				}
				for k := range required {
					if !attrs[k] {
						return nil
					}
				}
			}
			value, err := browseItem(name, item)
			if err != nil {
				return err
			}
			if seen[value] {
				return nil
			}
			if len(out) >= limit {
				return fmt.Errorf("category expansion limit exceeded")
			}
			seen[value] = true
			out = append(out, value)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if !found || len(out) == 0 {
		return nil, fmt.Errorf("category not found or empty")
	}
	return out, nil
}
