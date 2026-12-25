package geodata

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const PresetMaxBytes = 64 << 20
const presetMetaMax = 2 << 20

// GeoIP files can be tens of MiB. Metadata remains short-lived, but each
// validated asset can take up to ten minutes on a slow mobile uplink.
// The whole update has an independent bounded deadline in the API.
const presetMetadataTimeout = 45 * time.Second
const presetAssetTimeout = 10 * time.Minute

func presetRequestTimeout(u *url.URL) time.Duration {
	if u.Hostname() == "api.github.com" {
		return presetMetadataTimeout
	}
	return presetAssetTimeout
}

func presetTransferError(err error, received int) error {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return fmt.Errorf("provider transfer timeout (received %d bytes)", received)
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("provider transfer cancelled")
	}
	return fmt.Errorf("provider transfer interrupted (received %d bytes)", received)
}

func presetHTTPError(u *url.URL, response *http.Response) error {
	if u.Hostname() == "api.github.com" && (response.StatusCode == 403 || response.StatusCode == 429) && response.Header.Get("X-RateLimit-Remaining") == "0" {
		if seconds, err := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && seconds > 0 {
			return fmt.Errorf("Лимит GitHub API исчерпан (HTTP %d). Повторите после %s или выберите другое SOCKS5-подключение.", response.StatusCode, time.Unix(seconds, 0).UTC().Format("15:04 UTC"))
		}
		return fmt.Errorf("Лимит GitHub API исчерпан (HTTP %d). Повторите позже или выберите другое SOCKS5-подключение.", response.StatusCode)
	}
	return fmt.Errorf("provider HTTP %d", response.StatusCode)
}

type PresetAsset struct {
	Kind   string
	Data   []byte
	SHA256 string
}
type presetSpec struct{ kind, repo, file, branch string }

var readyPresets = map[string][]presetSpec{
	"Geo-Aggregator": {{"geoip", "Ground-Zerro/Geo-Aggregator", "geodat/geoip_GA.dat", "main"}, {"geosite", "Ground-Zerro/Geo-Aggregator", "geodat/geosite_GA.dat", "main"}},
	"RU-Block":       {{"geoip", "Nidelon/ru-block-v2ray-rules", "geoip.dat", ""}, {"geosite", "Nidelon/ru-block-v2ray-rules", "geosite.dat", ""}},
	"RoscomVPN":      {{"geoip", "hydraponique/roscomvpn-geoip", "geoip.dat", ""}, {"geosite", "hydraponique/roscomvpn-geosite", "geosite.dat", ""}},
	"ru_gov_zapret":  {{"geosite", "kutovoys/ru_gov_zapret", "zapret.dat", ""}},
	"Meta-Rules":     {{"geoip", "MetaCubeX/meta-rules-dat", "geoip.dat", ""}, {"geosite", "MetaCubeX/meta-rules-dat", "geosite.dat", ""}},
}

func KnownPreset(name string) bool { _, ok := readyPresets[name]; return ok }

func validHexDigest(s string, n int) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == n
}

func presetURLAllowed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.github.com", "github.com", "raw.githubusercontent.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return true
	}
	return false
}

func presetRead(ctx context.Context, c *http.Client, address string, max int64) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !presetURLAllowed(u) {
		return nil, errors.New("invalid preset source")
	}
	requestCtx, cancel := context.WithTimeout(ctx, presetRequestTimeout(u))
	defer cancel()
	r, err := http.NewRequestWithContext(requestCtx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "HydraRoute-Core-GeoData")
	if u.Hostname() == "api.github.com" && strings.Contains(u.Path, "/contents/") {
		r.Header.Set("Accept", "application/vnd.github.object+json")
	}
	response, err := c.Do(r)
	if err != nil {
		return nil, presetTransferError(err, 0)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, presetHTTPError(u, response)
	}
	if response.ContentLength > max {
		return nil, errors.New("provider asset exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, max+1))
	if err != nil {
		return nil, presetTransferError(err, len(data))
	}
	if len(data) == 0 || int64(len(data)) > max {
		return nil, errors.New("provider asset invalid size")
	}
	return data, nil
}

type presetReleaseAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
	State  string `json:"state"`
	URL    string `json:"browser_download_url"`
}
type presetRelease struct {
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Tag        string               `json:"tag_name"`
	Assets     []presetReleaseAsset `json:"assets"`
}

func selectPresetRelease(raw []byte, spec presetSpec) (presetReleaseAsset, error) {
	var rel presetRelease
	if json.Unmarshal(raw, &rel) != nil || rel.Draft || rel.Prerelease || rel.Tag == "" {
		return presetReleaseAsset{}, errors.New("invalid published release")
	}
	var out presetReleaseAsset
	count := 0
	for _, a := range rel.Assets {
		if a.Name == spec.file {
			out = a
			count++
		}
	}
	expected := "https://github.com/" + spec.repo + "/releases/download/" + url.PathEscape(rel.Tag) + "/" + url.PathEscape(spec.file)
	digest := strings.TrimPrefix(out.Digest, "sha256:")
	if count != 1 || out.State != "uploaded" || out.Size <= 0 || out.Size > PresetMaxBytes || !strings.HasPrefix(out.Digest, "sha256:") || !validHexDigest(digest, 32) || out.URL != expected {
		return presetReleaseAsset{}, errors.New("release asset metadata invalid or exceeds limit")
	}
	return out, nil
}

// FetchPreset resolves only built-in provider identities. Release assets are
// checked against the provider's published SHA-256. The Geo-Aggregator branch
// is pinned to one Git commit and checked against its Git blob identity.
func FetchPreset(ctx context.Context, name string) ([]PresetAsset, error) {
	return FetchPresetWithSOCKS(ctx, name, "")
}

// FetchPresetWithSOCKS uses the selected channel for metadata, assets and
// validated redirects alike.
func FetchPresetWithSOCKS(ctx context.Context, name, socksAddr string) ([]PresetAsset, error) {
	specs, ok := readyPresets[name]
	if !ok {
		return nil, errors.New("unknown ready source")
	}
	client, err := publicGeoClient(func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || !presetURLAllowed(req.URL) {
			return errors.New("unexpected provider redirect")
		}
		// Only GitHub release download requests may redirect to asset hosts.
		if len(via) == 0 || via[0].URL.Hostname() != "github.com" || (req.URL.Hostname() != "release-assets.githubusercontent.com" && req.URL.Hostname() != "objects.githubusercontent.com") {
			return errors.New("unexpected provider redirect")
		}
		return nil
	}, socksAddr)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	// presetRead supplies an independent deadline for every metadata or
	// asset request; the ordinary custom-download client keeps its 45s cap.
	client.Timeout = 0
	return fetchPreset(ctx, client, specs)
}

func fetchPreset(ctx context.Context, c *http.Client, specs []presetSpec) ([]PresetAsset, error) {
	commits := map[string]string{}
	releases := map[string][]byte{}
	var assets []PresetAsset
	var total int64
	for _, spec := range specs {
		var address, digest, blob string
		var size int64
		if spec.branch != "" {
			rev := commits[spec.repo]
			if rev == "" {
				raw, err := presetRead(ctx, c, "https://api.github.com/repos/"+spec.repo+"/commits/"+spec.branch, presetMetaMax)
				if err != nil {
					return nil, err
				}
				var commit struct {
					SHA string `json:"sha"`
				}
				if json.Unmarshal(raw, &commit) != nil || !validHexDigest(commit.SHA, 20) {
					return nil, errors.New("invalid provider commit")
				}
				rev = commit.SHA
				commits[spec.repo] = rev
			}
			raw, err := presetRead(ctx, c, "https://api.github.com/repos/"+spec.repo+"/contents/"+spec.file+"?ref="+rev, presetMetaMax)
			if err != nil {
				return nil, err
			}
			var meta struct {
				SHA  string `json:"sha"`
				Size int64  `json:"size"`
				Path string `json:"path"`
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &meta) != nil || meta.Path != spec.file || meta.Type != "file" || !validHexDigest(meta.SHA, 20) || meta.Size <= 0 || meta.Size > PresetMaxBytes {
				return nil, errors.New("invalid provider file metadata")
			}
			size = meta.Size
			blob = meta.SHA
			address = "https://raw.githubusercontent.com/" + spec.repo + "/" + rev + "/" + spec.file
		} else {
			raw := releases[spec.repo]
			if raw == nil {
				var err error
				raw, err = presetRead(ctx, c, "https://api.github.com/repos/"+spec.repo+"/releases/latest", presetMetaMax)
				if err != nil {
					return nil, err
				}
				releases[spec.repo] = raw
			}
			a, err := selectPresetRelease(raw, spec)
			if err != nil {
				return nil, err
			}
			address = a.URL
			size = a.Size
			digest = strings.TrimPrefix(a.Digest, "sha256:")
		}
		total += size
		if total > 128<<20 {
			return nil, errors.New("preset total size exceeds limit")
		}
		data, err := presetRead(ctx, c, address, size)
		if err != nil {
			return nil, err
		}
		if int64(len(data)) != size {
			return nil, errors.New("provider size mismatch")
		}
		sum := sha256.Sum256(data)
		actual := hex.EncodeToString(sum[:])
		if digest != "" && !strings.EqualFold(actual, digest) {
			return nil, errors.New("provider SHA-256 mismatch")
		}
		if blob != "" {
			h := sha1.New()
			fmt.Fprintf(h, "blob %d%c", len(data), 0)
			h.Write(data)
			if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), blob) {
				return nil, errors.New("provider Git blob mismatch")
			}
		}
		if err := ValidateTyped(spec.kind+".dat", data); err != nil {
			return nil, fmt.Errorf("%s: invalid provider database", spec.kind)
		}
		assets = append(assets, PresetAsset{Kind: spec.kind, Data: data, SHA256: actual})
	}
	return assets, nil
}
