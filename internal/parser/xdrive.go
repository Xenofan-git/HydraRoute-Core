package parser

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// HRCore-specific share-link extension. Only fixed cloud providers are allowed;
// no subscription-controlled local paths, WebDAV endpoints or request templates.
type xdriveInput struct {
	Service           string   `json:"service"`
	RemoteFolder      string   `json:"remoteFolder"`
	Secrets           []string `json:"secrets"`
	SegmentBytes      uint32   `json:"segmentBytes,omitempty"`
	FlushIntervalMs   uint32   `json:"flushIntervalMs,omitempty"`
	PollIntervalMs    uint32   `json:"pollIntervalMs,omitempty"`
	MaxPollIntervalMs uint32   `json:"maxPollIntervalMs,omitempty"`
	SessionTTLSeconds uint32   `json:"sessionTtlSeconds,omitempty"`
	Concurrency       uint32   `json:"concurrency,omitempty"`
}

var xdriveFolder = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$`)

func parseXDrive(q url.Values) (map[string]any, error) {
	fail := func(msg string) (map[string]any, error) { return nil, fmt.Errorf("XDrive: %s", msg) }
	for _, k := range []string{"xdrive", "extra", "type", "security", "encryption", "flow", "allowInsecure", "sni", "fp", "alpn", "testpre"} {
		if len(q[k]) > 1 {
			return fail("duplicate parameter")
		}
	}
	if q.Get("encryption") == "" || q.Get("encryption") == "none" || q.Get("flow") != "" || q.Get("testpre") != "" {
		return fail("VLESS encryption is required; flow and testpre are unsupported")
	}
	if sec := q.Get("security"); sec != "" && sec != "tls" && sec != "none" {
		return fail("only HTTPS cloud transport is supported")
	}
	if v := q.Get("allowInsecure"); v != "" && v != "false" && v != "0" {
		return fail("TLS verification cannot be disabled")
	}
	if q.Get("sni") != "" {
		return fail("custom SNI is unsupported; cloud host determines TLS identity")
	}
	raw := q.Get("xdrive")
	if q.Get("extra") != "" {
		if raw != "" {
			return fail("use only one JSON parameter")
		}
		raw = q.Get("extra")
	}
	if raw == "" || len(raw) > 32768 {
		return fail("cloud settings JSON is required")
	}
	var c xdriveInput
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil {
		return fail("invalid or unsupported settings JSON")
	}
	var more any
	if d.Decode(&more) != io.EOF {
		return fail("invalid settings JSON")
	}
	if !xdriveFolder.MatchString(c.RemoteFolder) || c.RemoteFolder == "." || c.RemoteFolder == ".." {
		return fail("invalid remoteFolder (use a single folder name or Drive folder ID)")
	}
	if c.Concurrency > 64 || c.SegmentBytes > 8*1024*1024 || c.FlushIntervalMs > 60000 || c.PollIntervalMs > 60000 || c.MaxPollIntervalMs > 60000 || c.SessionTTLSeconds > 86400 {
		return fail("transport parameter exceeds supported limit")
	}
	if c.Service == "Google Drive" {
		c.Service = "google-drive"
	}
	for _, s := range c.Secrets {
		if strings.TrimSpace(s) == "" || len(s) > 8192 || strings.ContainsAny(s, "\r\n\x00") {
			return fail("invalid cloud credential")
		}
	}
	out := map[string]any{"remoteFolder": c.RemoteFolder, "service": c.Service, "secrets": c.Secrets}
	switch c.Service {
	case "google-drive":
		if len(c.Secrets) != 3 {
			return fail("Google Drive requires Client ID, Client Secret and Refresh Token")
		}
	case "yandex-disk":
		if len(c.Secrets) != 2 {
			return fail("Yandex Disk requires login and application password")
		}
		const base = "https://webdav.yandex.ru"
		out["service"] = "template"
		// Fixed WebDAV template from Xray 4e91203 yandex_live_test.go.
		out["template"] = map[string]any{
			"flatten": true,
			"auth":    map[string]any{"type": "basic", "username": "{secret0}", "password": "{secret1}"},
			"put":     map[string]any{"method": "PUT", "url": base + "/{folder}/{name}"},
			"get":     map[string]any{"method": "GET", "url": base + "/{folder}/{name}"},
			"delete":  map[string]any{"method": "DELETE", "url": base + "/{folder}/{name}"},
			"list":    map[string]any{"method": "PROPFIND", "url": base + "/{folder}/", "headers": map[string]string{"Depth": "1"}, "namesRegex": `<d:href>[^<]*/([^/<]+)</d:href>`},
			"retry":   map[string]any{"status": []int{429, 500, 502, 503}},
		}
		if c.SegmentBytes == 0 {
			c.SegmentBytes = 262144
		}
		if c.FlushIntervalMs == 0 {
			c.FlushIntervalMs = 100
		}
		if c.PollIntervalMs == 0 {
			c.PollIntervalMs = 300
		}
		if c.MaxPollIntervalMs == 0 {
			c.MaxPollIntervalMs = 1500
		}
		if c.SessionTTLSeconds == 0 {
			c.SessionTTLSeconds = 120
		}
		if c.Concurrency == 0 {
			c.Concurrency = 8
		}
	default:
		return fail("unsupported cloud service")
	}
	for k, v := range map[string]uint32{"segmentBytes": c.SegmentBytes, "flushIntervalMs": c.FlushIntervalMs, "pollIntervalMs": c.PollIntervalMs, "maxPollIntervalMs": c.MaxPollIntervalMs, "sessionTtlSeconds": c.SessionTTLSeconds, "concurrency": c.Concurrency} {
		if v != 0 {
			out[k] = v
		}
	}
	return out, nil
}

// ReplaceXDriveLink retains the old node identity while replacing all cloud
// parameters. Only a single manually managed XDrive node may use this path.
func ReplaceXDriveLink(oldLink, newLink string) (string, error) {
	parse := func(raw string) (parsedVLESS, error) {
		u, e := url.Parse(strings.TrimSpace(raw))
		if e != nil || u.Scheme != "vless" || u.Query().Get("type") != "xdrive" {
			return parsedVLESS{}, fmt.Errorf("XDrive: expected a private VLESS/XDrive link")
		}
		return parseVLESS(raw)
	}
	old, e := parse(oldLink)
	if e != nil {
		return "", e
	}
	if _, e = parse(newLink); e != nil {
		return "", e
	}
	u, _ := url.Parse(strings.TrimSpace(newLink))
	u.Fragment = old.name
	u.RawFragment = ""
	return u.String(), nil
}
