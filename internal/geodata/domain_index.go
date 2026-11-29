package geodata

import (
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

// DomainIndex is an immutable exact/suffix projection of a selected GeoSite
// category. Unsupported patterns are counted, never treated as suffixes.
type DomainIndex struct {
	exact    map[string]struct{}
	suffix   map[string]struct{}
	Excluded int
}

const maxDomainIndexKeys = 100000
const maxDomainIndexKeyBytes = 16 << 20

var errDomainIndexBudget = errors.New("domain index budget exceeded")

func normalizeDomainKey(value string) (string, bool) {
	v := strings.ToLower(strings.TrimSuffix(value, "."))
	if len(v) == 0 || len(v) > 253 {
		return "", false
	}
	for _, label := range strings.Split(v, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return "", false
			}
		}
	}
	return v, true
}

// Match reports whether a host matches an indexed explicit domain or suffix.
// A negative match does not establish nonmembership when Excluded is nonzero.
func (i *DomainIndex) Match(host string) bool {
	if i == nil {
		return false
	}
	key, ok := normalizeDomainKey(host)
	if !ok {
		return false
	}
	if _, ok := i.exact[key]; ok {
		return true
	}
	for {
		if _, ok := i.suffix[key]; ok {
			return true
		}
		_, tail, ok := strings.Cut(key, ".")
		if !ok {
			return false
		}
		key = tail
	}
}
func (i *DomainIndex) Size() int {
	if i == nil {
		return 0
	}
	return len(i.exact) + len(i.suffix)
}

// BuildDomainIndex reads a bounded validated GeoSite byte slice. It never
// opens files, performs network requests or modifies resolver configuration.
// A missing category, ambiguous duplicate, or unsupported attribute selector
// is an error rather than an apparently empty category.
func BuildDomainIndex(data []byte, selector string) (*DomainIndex, error) {
	if err := Validate("geosite.dat", data); err != nil {
		return nil, err
	}
	return buildDomainIndex(data, selector)
}

// BuildDomainIndexes validates the asset once for a bounded batch of selectors.
// The caller provides a total key budget and receives separate missing and
// budget-limited counts; unsupported domain patterns remain explicit.
func BuildDomainIndexes(data []byte, selectors []string, maxCategories, maxKeys int) (map[string]*DomainIndex, int, int, int) {
	indexes := map[string]*DomainIndex{}
	missing, limited, excluded, keys := 0, 0, 0, 0
	if len(selectors) == 0 {
		return indexes, 0, 0, 0
	}
	if Validate("geosite.dat", data) != nil {
		return indexes, len(selectors), 0, 0
	}
	for i, selector := range selectors {
		if i >= maxCategories || keys >= maxKeys {
			limited++
			continue
		}
		idx, err := buildDomainIndex(data, selector)
		if errors.Is(err, errDomainIndexBudget) {
			limited++
			continue
		}
		if err != nil {
			missing++
			continue
		}
		if idx.Size() > maxKeys-keys {
			limited++
			continue
		}
		indexes[selector] = idx
		keys += idx.Size()
		excluded += idx.Excluded
	}
	return indexes, missing, limited, excluded
}
func buildDomainIndex(data []byte, selector string) (*DomainIndex, error) {

	if !browseTag.MatchString(selector) {
		return nil, errors.New("invalid category selector")
	}
	parts := strings.Split(selector, "@")
	if parts[0] == "" {
		return nil, errors.New("empty category")
	}
	required := map[string]bool{}
	for _, attr := range parts[1:] {
		// Only positive presence selectors are implemented.
		if attr == "" || strings.HasPrefix(attr, "!") || required[attr] {
			return nil, errors.New("unsupported or duplicate attribute selector")
		}
		required[attr] = true
	}
	index := &DomainIndex{exact: map[string]struct{}{}, suffix: map[string]struct{}{}}
	found := false
	keyBytes := 0
	err := walkFields(data, func(n protowire.Number, t protowire.Type, entry []byte) error {
		if n != 1 || t != protowire.BytesType {
			return nil
		}
		var code string
		if err := walkFields(entry, func(n protowire.Number, t protowire.Type, v []byte) error {
			if n == 1 && t == protowire.BytesType {
				code = string(v)
			}
			return nil
		}); err != nil {
			return err
		}
		if !strings.EqualFold(code, parts[0]) {
			return nil
		}
		if found {
			return errors.New("duplicate category")
		}
		found = true
		return walkFields(entry, func(n protowire.Number, t protowire.Type, item []byte) error {
			if n != 2 || t != protowire.BytesType {
				return nil
			}
			var kind uint64
			var value string
			attrs := map[string]bool{}
			if err := walkFields(item, func(n protowire.Number, t protowire.Type, v []byte) error {
				switch {
				case n == 1 && t == protowire.VarintType:
					kind, _ = protowire.ConsumeVarint(v)
				case n == 2 && t == protowire.BytesType:
					value = string(v)
				case n == 3 && t == protowire.BytesType:
					if len(required) == 0 {
						return nil
					}
					if err := walkFields(v, func(n protowire.Number, t protowire.Type, b []byte) error {
						if n == 1 && t == protowire.BytesType {
							attrs[string(b)] = true
						}
						return nil
					}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return err
			}
			for attr := range required {
				if !attrs[attr] {
					return nil
				}
			}
			key, ok := normalizeDomainKey(value)
			if (kind != 2 && kind != 3) || !ok {
				index.Excluded++
				return nil
			}
			target := index.suffix
			if kind == 3 {
				target = index.exact
			}
			if _, ok := target[key]; ok {
				return nil
			}
			if index.Size() >= maxDomainIndexKeys || keyBytes+len(key) > maxDomainIndexKeyBytes {
				return errDomainIndexBudget
			}
			target[key] = struct{}{}
			keyBytes += len(key)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("category not found")
	}
	return index, nil
}
