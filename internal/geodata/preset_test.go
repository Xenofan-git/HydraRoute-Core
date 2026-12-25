package geodata

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

type presetTestTransport func(*http.Request) (*http.Response, error)

func (f presetTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func presetFixture(kind, tag string) []byte {
	var item []byte
	if kind == "geoip" {
		item = append(field(1, []byte{192, 0, 2, 0}), protowire.AppendVarint(protowire.AppendTag(nil, 2, protowire.VarintType), 24)...)
	} else {
		item = field(2, []byte("example.test"))
	}
	return field(1, append(field(1, []byte(tag)), field(2, item)...))
}
func TestPresetPinnedCommitPair(t *testing.T) {
	rev := strings.Repeat("a", 40)
	calls := 0
	specs := readyPresets["Geo-Aggregator"]
	for _, corrupt := range []bool{false, true} {
		calls = 0
		client := &http.Client{Transport: presetTestTransport(func(r *http.Request) (*http.Response, error) {
			var data []byte
			if strings.HasSuffix(r.URL.Path, "/commits/main") {
				calls++
				data = []byte(fmt.Sprintf(`{"sha":"%s"}`, rev))
			}
			for _, spec := range specs {
				body := presetFixture(spec.kind, "TEST")
				h := sha1.New()
				fmt.Fprintf(h, "blob %d%c", len(body), 0)
				h.Write(body)
				if strings.HasSuffix(r.URL.Path, "/contents/"+spec.file) {
					if r.URL.Query().Get("ref") != rev {
						t.Fatal("not pinned")
					}
					data, _ = json.Marshal(map[string]any{"type": "file", "path": spec.file, "sha": hex.EncodeToString(h.Sum(nil)), "size": len(body)})
				}
				if r.URL.Host == "raw.githubusercontent.com" && strings.HasSuffix(r.URL.Path, "/"+rev+"/"+spec.file) {
					data = body
					if corrupt && spec.kind == "geosite" {
						data = append([]byte(nil), data...)
						data[len(data)-1] ^= 1
					}
				}
			}
			if data == nil {
				t.Fatalf("unexpected URL: %v", r.URL)
			}
			return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header), Request: r}, nil
		})}
		result, err := fetchPreset(context.Background(), client, specs)
		if corrupt {
			if err == nil {
				t.Fatal("corruption accepted")
			}
		} else if err != nil || len(result) != 2 || calls != 1 {
			t.Fatalf("result %v count %d calls %d", err, len(result), calls)
		}
	}
}
func TestPresetReleaseManifestAndDigest(t *testing.T) {
	spec := readyPresets["RU-Block"][0]
	body := presetFixture("geoip", "TEST")
	sum := sha256.Sum256(body)
	a := presetReleaseAsset{Name: spec.file, Size: int64(len(body)), Digest: "sha256:" + hex.EncodeToString(sum[:]), State: "uploaded", URL: "https://github.com/" + spec.repo + "/releases/download/v1/" + spec.file}
	raw, _ := json.Marshal(presetRelease{Tag: "v1", Assets: []presetReleaseAsset{a}})
	if _, err := selectPresetRelease(raw, spec); err != nil {
		t.Fatal(err)
	}
	for _, v := range []presetReleaseAsset{{Name: spec.file, Size: 1, Digest: "", State: "uploaded", URL: a.URL}, {Name: spec.file, Size: PresetMaxBytes + 1, Digest: a.Digest, State: "uploaded", URL: a.URL}, {Name: spec.file, Size: a.Size, Digest: a.Digest, State: "uploaded", URL: "https://example.test/file"}} {
		b, _ := json.Marshal(presetRelease{Tag: "v1", Assets: []presetReleaseAsset{v}})
		if _, err := selectPresetRelease(b, spec); err == nil {
			t.Fatal("unsafe metadata accepted")
		}
	}
	client := &http.Client{Transport: presetTestTransport(func(r *http.Request) (*http.Response, error) {
		data := raw
		if r.URL.Host == "github.com" {
			data = append([]byte(nil), body...)
			data[len(data)-1] ^= 1
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header)}, nil
	})}
	if _, err := fetchPreset(context.Background(), client, []presetSpec{spec}); err == nil {
		t.Fatal("release digest mismatch accepted")
	}
	for _, addr := range []string{"http://github.com/a", "https://github.com.evil.test/a", "https://127.0.0.1/a", "https://user@github.com/a", "https://github.com:8443/a"} {
		u, _ := url.Parse(addr)
		if presetURLAllowed(u) {
			t.Fatal("unsafe URL accepted", addr)
		}
	}
}

// Optional: verify public provider download and identity only, never install.
func TestPresetProviderLive(t *testing.T) {
	name := os.Getenv("HRCORE_TEST_GEO_PRESET")
	if name == "" {
		t.Skip("set HRCORE_TEST_GEO_PRESET for public provider read-only check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	assets, err := FetchPreset(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range assets {
		t.Logf("%s: verified bytes=%d SHA256=%s", a.Kind, len(a.Data), a.SHA256)
	}
}

func TestPresetDeadlinesAndTransferErrors(t *testing.T) {
	meta, _ := url.Parse("https://api.github.com/repos/example/example/commits/main")
	asset, _ := url.Parse("https://raw.githubusercontent.com/example/example/main/geoip.dat")
	if presetRequestTimeout(meta) != 45*time.Second || presetRequestTimeout(asset) < 3*time.Minute || presetRequestTimeout(asset) > 5*time.Minute {
		t.Fatal("metadata and bounded asset deadlines must differ")
	}
	for _, tc := range []struct {
		address string
		wantMin time.Duration
		wantMax time.Duration
	}{
		{meta.String(), 44 * time.Second, 45 * time.Second},
		{asset.String(), 4 * time.Minute, 5 * time.Minute},
	} {
		c := &http.Client{Transport: presetTestTransport(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			if !ok || time.Until(deadline) < tc.wantMin || time.Until(deadline) > tc.wantMax {
				t.Fatalf("unexpected request deadline: %v", deadline)
			}
			return &http.Response{StatusCode: 200, ContentLength: 3, Body: io.NopCloser(strings.NewReader("abc")), Header: make(http.Header)}, nil
		})}
		if _, err := presetRead(context.Background(), c, tc.address, 3); err != nil {
			t.Fatal(err)
		}
	}
	partial := &http.Client{Transport: presetTestTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: 10, Body: io.NopCloser(io.MultiReader(strings.NewReader("abc"), presetErrorReader{})), Header: make(http.Header)}, nil
	})}
	if _, err := presetRead(context.Background(), partial, asset.String(), 10); err == nil || !strings.Contains(err.Error(), "transfer timeout (received 3 bytes)") {
		t.Fatalf("timeout must not be reported as invalid size: %v", err)
	}
	throttled := &http.Client{Transport: presetTestTransport(func(r *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("X-RateLimit-Remaining", "0")
		h.Set("X-RateLimit-Reset", "1798226412")
		return &http.Response{StatusCode: 403, Header: h, Body: io.NopCloser(strings.NewReader("error"))}, nil
	})}
	if _, err := presetRead(context.Background(), throttled, meta.String(), 100); err == nil || !strings.Contains(err.Error(), "Лимит GitHub API") || !strings.Contains(err.Error(), "19:20 UTC") {
		t.Fatalf("expected clear rate limit and reset: %v", err)
	}
	if _, err := presetRead(context.Background(), throttled, asset.String(), 100); err == nil || err.Error() != "provider HTTP 403" {
		t.Fatalf("non-API 403 must not be mistaken for rate limit: %v", err)
	}
}

type presetErrorReader struct{}

func (presetErrorReader) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }
