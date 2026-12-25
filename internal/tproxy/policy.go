package tproxy

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const markValue uint64 = 0x10000000

func numeric(v any) (uint64, bool) {
	switch x := v.(type) {
	case json.Number:
		n, e := strconv.ParseUint(string(x), 10, 32)
		return n, e == nil
	case string:
		n, e := strconv.ParseUint(x, 0, 32)
		return n, e == nil
	}
	return 0, false
}
func routeJSON(data []byte) ([]map[string]any, error) {
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.UseNumber()
	var records []map[string]any
	if e := d.Decode(&records); e != nil || records == nil {
		return nil, fmt.Errorf("cannot verify policy routes")
	}
	return records, nil
}

// CheckFreshPolicy refuses any existing occupant of our fixed priority,
// routing table or reserved mark bit. Ordinary routing and unrelated marks
// remain untouched. Use complete IPv4 ip -j rule show / route show table all,
// not a filtered dump supplied by the API caller.
func CheckFreshPolicy(rules, routes []byte) error {
	rr, e := routeJSON(rules)
	if e != nil {
		return e
	}
	rt, e := routeJSON(routes)
	if e != nil {
		return e
	}
	for _, r := range rr {
		p, ok := numeric(r["priority"])
		if !ok {
			return fmt.Errorf("invalid rule priority")
		}
		table, _ := numeric(r["table"])
		if p == RulePriority || table == RouteTable {
			return fmt.Errorf("reserved TProxy rule/table occupied")
		}
		if raw, ok := r["fwmark"]; ok {
			v, valid := numeric(raw)
			if !valid {
				return fmt.Errorf("invalid firewall mark")
			}
			mask := uint64(0xffffffff)
			if raw, exists := r["fwmask"]; exists {
				var good bool
				mask, good = numeric(raw)
				if !good {
					return fmt.Errorf("invalid firewall mark mask")
				}
			}
			if v&mask&markValue != 0 {
				return fmt.Errorf("reserved TProxy mark occupied")
			}
		}
	}
	for _, r := range rt {
		table, _ := numeric(r["table"])
		if table == RouteTable {
			return fmt.Errorf("reserved TProxy routing table occupied")
		}
	}
	return nil
}

// CheckUpstreamGateway prevents capturing the modem/router's own traffic on a
// one-arm gateway. Every default route using the ingress LAN must name the
// same explicit on-link upstream gateway.
func CheckUpstreamGateway(c Config, routes []byte) error {
	rr, e := routeJSON(routes)
	if e != nil {
		return e
	}
	for _, r := range rr {
		if r["dst"] != "default" || r["dev"] != c.Interface {
			continue
		}
		g, _ := r["gateway"].(string)
		if c.Gateway == "" || g != c.Gateway {
			return fmt.Errorf("explicit matching upstream router required for shared LAN/WAN")
		}
	}
	return nil
}
