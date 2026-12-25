package tproxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

const MaxAgentRequest = 4096

type AgentRequest struct {
	Method string  `json:"method"`
	Config *Config `json:"config,omitempty"`
}
type AgentResponse struct {
	OK        bool    `json:"ok"`
	Enabled   bool    `json:"enabled"`
	Config    *Config `json:"config,omitempty"`
	Available bool    `json:"available"`
	Error     string  `json:"error,omitempty"`
}

// DecodeAgentRequest is the only parser used by the local privileged helper.
// It accepts a bounded, single structured operation, never shell commands,
// file locations, marks, ports, routing table IDs or caller-selected UIDs.
// The server separately authenticates the peer and validates live network state.
func DecodeAgentRequest(data []byte) (AgentRequest, error) {
	var req AgentRequest
	if len(data) == 0 || len(data) > MaxAgentRequest {
		return req, fmt.Errorf("invalid agent request size")
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return req, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		return req, fmt.Errorf("invalid agent request")
	}
	if d.Decode(new(any)) != io.EOF {
		return req, fmt.Errorf("trailing agent data")
	}
	switch req.Method {
	case "status", "disable":
		if req.Config != nil {
			return req, fmt.Errorf("unexpected config")
		}
	case "preflight", "enable":
		if req.Config == nil || !req.Config.Enabled {
			return req, fmt.Errorf("enabled configuration required")
		}
		c, e := Normalize(*req.Config)
		if e != nil {
			return req, e
		}
		req.Config = &c
	default:
		return req, fmt.Errorf("unsupported agent method")
	}
	return req, nil
}

// encoding/json normally accepts duplicate keys (last value wins), including
// case-folded struct keys. Reject ambiguity at this privilege boundary.
func rejectDuplicateKeys(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	var read func(int) error
	read = func(depth int) error {
		if depth > 8 {
			return fmt.Errorf("agent JSON nesting too deep")
		}
		t, e := d.Token()
		if e != nil {
			return e
		}
		if x, ok := t.(json.Delim); ok {
			switch x {
			case '{':
				seen := map[string]bool{}
				for d.More() {
					tok, e := d.Token()
					if e != nil {
						return e
					}
					k, ok := tok.(string)
					if !ok {
						return fmt.Errorf("invalid key")
					}
					// All protocol fields are canonical lowercase.
					for _, r := range k {
						if r >= 'A' && r <= 'Z' {
							return fmt.Errorf("noncanonical agent field")
						}
					}
					if seen[k] {
						return fmt.Errorf("duplicate agent field")
					}
					seen[k] = true
					if e := read(depth + 1); e != nil {
						return e
					}
				}
			case '[':
				for d.More() {
					if e := read(depth + 1); e != nil {
						return e
					}
				}
			default:
				return fmt.Errorf("invalid JSON delimiter")
			}
			_, e = d.Token()
			return e
		}
		return nil
	}
	return read(0)
}
