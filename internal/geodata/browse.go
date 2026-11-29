package geodata

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
)

type Category struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}
type CategoryPage struct {
	Categories []Category `json:"categories,omitempty"`
	Items      []string   `json:"items,omitempty"`
	Total      int        `json:"total"`
}

var browseTag = regexp.MustCompile(`^[A-Za-z0-9_.@!-]{1,96}$`)

func walkFields(b []byte, visit func(protowire.Number, protowire.Type, []byte) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return protowire.ParseError(m)
		}
		v := b[:m]
		if typ == protowire.BytesType {
			v, _ = protowire.ConsumeBytes(v)
		}
		if err := visit(num, typ, v); err != nil {
			return err
		}
		b = b[m:]
	}
	return nil
}

// Browse reads only validated, locally installed database data. Results are bounded.
func Browse(name string, data []byte, tag string, offset, limit int) (CategoryPage, error) {
	out := CategoryPage{}
	if offset < 0 || limit < 1 || limit > 200 || tag != "" && !browseTag.MatchString(tag) {
		return out, errors.New("invalid category page")
	}
	if err := Validate(name, data); err != nil {
		return out, err
	}
	cats := []Category{}
	found := false
	seen := map[string]bool{}
	err := walkFields(data, func(n protowire.Number, t protowire.Type, b []byte) error {
		if n != 1 || t != protowire.BytesType {
			return nil
		}
		code := ""
		count := 0
		if err := walkFields(b, func(n protowire.Number, t protowire.Type, v []byte) error {
			if t == protowire.BytesType {
				if n == 1 {
					code = strings.ToLower(string(v))
				}
				if n == 2 {
					count++
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if !browseTag.MatchString(code) || seen[code] {
			return errors.New("invalid or duplicate category tag")
		}
		seen[code] = true
		if len(seen) > 20000 {
			return errors.New("too many categories")
		}
		if tag == "" {
			cats = append(cats, Category{code, count})
			return nil
		}
		if !strings.EqualFold(tag, code) {
			return nil
		}
		found = true
		out.Total = count
		i := 0
		return walkFields(b, func(n protowire.Number, t protowire.Type, v []byte) error {
			if n != 2 || t != protowire.BytesType {
				return nil
			}
			pos := i
			i++
			if pos < offset || pos-offset >= limit {
				return nil
			}
			item, err := browseItem(name, v)
			if err != nil {
				return err
			}
			out.Items = append(out.Items, item)
			return nil
		})
	})
	if err != nil {
		return CategoryPage{}, err
	}
	if tag != "" && !found {
		return CategoryPage{}, errors.New("category not found")
	}
	if tag == "" {
		sort.Slice(cats, func(i, j int) bool { return cats[i].Tag < cats[j].Tag })
		out.Categories = cats
		out.Total = len(cats)
	}
	return out, nil
}

func browseItem(name string, b []byte) (string, error) {
	var raw []byte
	var typ, prefix uint64
	err := walkFields(b, func(n protowire.Number, t protowire.Type, v []byte) error {
		if name == "geosite.dat" {
			if (n == 1 && t != protowire.VarintType) || (n == 2 && t != protowire.BytesType) {
				return errors.New("invalid domain item field type")
			}
			if n == 1 && t == protowire.VarintType {
				typ, _ = protowire.ConsumeVarint(v)
			}
			if n == 2 && t == protowire.BytesType {
				raw = v
			}
		} else {
			if (n == 1 && t != protowire.BytesType) || (n == 2 && t != protowire.VarintType) {
				return errors.New("invalid CIDR item field type")
			}
			if n == 1 && t == protowire.BytesType {
				raw = v
			}
			if n == 2 && t == protowire.VarintType {
				prefix, _ = protowire.ConsumeVarint(v)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if name == "geosite.dat" {
		kinds := []string{"keyword", "regexp", "domain", "full"}
		if typ >= uint64(len(kinds)) || len(raw) == 0 || len(raw) > 4096 || !utf8.Valid(raw) {
			return "", errors.New("invalid domain item")
		}
		return kinds[typ] + ":" + string(raw), nil
	}
	ip, ok := netip.AddrFromSlice(raw)
	if !ok || prefix > uint64(ip.BitLen()) {
		return "", errors.New("invalid CIDR item")
	}
	return fmt.Sprint(netip.PrefixFrom(ip, int(prefix))), nil
}
