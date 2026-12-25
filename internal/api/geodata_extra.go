package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"hydraroute.local/core/internal/geodata"
)

const extraGeoMaxBytes = geodata.PresetMaxBytes
const extraGeoMaxFiles = 16
const extraGeoTotalBytes = 128 << 20

var extraGeoName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$")
var extraGeoFile = regexp.MustCompile("^hr-(geoip|geosite)-([A-Za-z0-9][A-Za-z0-9._-]{0,31})-([a-f0-9]{64})[.]dat$")
var extraGeoSlot = make(chan struct{}, 1)

type extraGeoAsset struct {
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Source       string    `json:"source"`
	Available    bool      `json:"available"`
	Size         int64     `json:"size"`
	Tags         int       `json:"tags,omitempty"`
	SHA256       string    `json:"sha256"`
	ModifiedAt   time.Time `json:"modified_at"`
	Error        string    `json:"error,omitempty"`
	Deletable    bool      `json:"deletable"`
	DeleteReason string    `json:"delete_reason,omitempty"`
}

func (s *Server) extraGeoDir() string {
	if !filepath.IsAbs(s.stateDir) {
		return ""
	}
	dir := filepath.Join(s.stateDir, "geo-assets")
	if os.Getenv("XRAY_LOCATION_ASSET") != dir {
		return ""
	}
	for _, p := range []string{s.stateDir, dir} {
		st, e := os.Lstat(p)
		if e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return ""
		}
	}
	return dir
}

func extraGeoList(dir string) []extraGeoAsset {
	if dir == "" {
		return nil
	}
	files, e := os.ReadDir(dir)
	if e != nil {
		return nil
	}
	var result []extraGeoAsset
	for _, f := range files {
		m := extraGeoFile.FindStringSubmatch(f.Name())
		if m == nil {
			continue
		}
		st, e := f.Info()
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() <= 0 || st.Size() > extraGeoMaxBytes {
			continue
		}
		result = append(result, extraGeoAsset{Name: f.Name(), Kind: m[1], Source: m[2], Available: true, Size: st.Size(), SHA256: m[3], ModifiedAt: st.ModTime().UTC()})
	}
	return result
}

// Keep physical inventory separate from availability so damaged files
// still count towards storage limits. Read one bounded file at a time to
// verify its hash and count validated tags.
var extraGeoStatusSlot = make(chan struct{}, 1)

func extraGeoVerifiedList(ctx context.Context, dir string) ([]extraGeoAsset, error) {
	if dir == "" {
		return nil, nil
	}
	select {
	case extraGeoStatusSlot <- struct{}{}:
		defer func() { <-extraGeoStatusSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, errors.New("additional database status busy")
	}
	assets := extraGeoList(dir)
	var budget int64 = extraGeoTotalBytes
	for i := range assets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a := &assets[i]
		a.Available = false
		if i >= extraGeoMaxFiles || a.Size > budget {
			a.Error = "database verification limit reached"
			continue
		}
		budget -= a.Size
		tags, err := verifyExtraGeoFile(filepath.Join(dir, a.Name), *a)
		if err != nil {
			a.Error = err.Error()
			continue
		}
		a.Tags = tags
		a.Available = true
	}
	return assets, nil
}

func verifyExtraGeoFile(path string, asset extraGeoAsset) (int, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0022 != 0 ||
		before.Size() != asset.Size || before.Size() <= 0 || before.Size() > extraGeoMaxBytes ||
		!before.ModTime().Equal(asset.ModifiedAt) {
		return 0, errors.New("database unavailable or changed")
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, errors.New("database unreadable")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || opened.Mode() != before.Mode() ||
		opened.Size() != before.Size() || !opened.ModTime().Equal(before.ModTime()) {
		return 0, errors.New("database changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, before.Size()+1))
	after, statErr := f.Stat()
	current, pathErr := os.Lstat(path)
	if err != nil || statErr != nil || pathErr != nil || int64(len(data)) != before.Size() ||
		!os.SameFile(opened, current) || after.Size() != before.Size() ||
		after.Mode() != before.Mode() || current.Mode() != before.Mode() ||
		!after.ModTime().Equal(before.ModTime()) || !current.ModTime().Equal(before.ModTime()) {
		return 0, errors.New("database changed or unreadable")
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != asset.SHA256 {
		return 0, errors.New("database checksum mismatch")
	}
	return geodata.TagCount(asset.Kind+".dat", data)
}

func publishExtraGeo(dir, name, kind string, data []byte) (extraGeoAsset, error) {
	if dir == "" || !extraGeoName.MatchString(name) || (kind != "geoip" && kind != "geosite") || len(data) == 0 || len(data) > extraGeoMaxBytes {
		return extraGeoAsset{}, errors.New("invalid database name, kind or size")
	}
	if e := geodata.ValidateTyped(kind+".dat", data); e != nil {
		return extraGeoAsset{}, e
	}
	tags, err := geodata.TagCount(kind+".dat", data)
	if err != nil {
		return extraGeoAsset{}, err
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	filename := "hr-" + kind + "-" + name + "-" + hash + ".dat"
	files := extraGeoList(dir)
	var total int64
	for _, f := range files {
		if f.Name == filename {
			existing, e := os.ReadFile(filepath.Join(dir, filename))
			if e != nil || sha256.Sum256(existing) != sum {
				return extraGeoAsset{}, errors.New("installed asset checksum mismatch")
			}
			f.Tags = tags
			return f, nil
		}
		total += f.Size
	}
	if len(files) >= extraGeoMaxFiles || total+int64(len(data)) > extraGeoTotalBytes {
		return extraGeoAsset{}, errors.New("additional GeoData storage limit reached")
	}
	f, e := os.CreateTemp(dir, ".geo-extra-")
	if e != nil {
		return extraGeoAsset{}, e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return extraGeoAsset{}, e
	}
	if closeErr != nil {
		return extraGeoAsset{}, closeErr
	}
	if e = os.Link(f.Name(), filepath.Join(dir, filename)); e != nil {
		return extraGeoAsset{}, e
	}
	d, e := os.Open(dir)
	if e != nil {
		return extraGeoAsset{}, e
	}
	e = d.Sync()
	_ = d.Close()
	if e != nil {
		return extraGeoAsset{}, e
	}
	for _, asset := range extraGeoList(dir) {
		if asset.Name == filename {
			asset.Tags = tags
			return asset, nil
		}
	}
	return extraGeoAsset{}, errors.New("installed asset not found")
}

func (s *Server) geoDataInstallExtra(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalReadRequest(r) {
		writeError(w, 403, "local same-origin request required")
		return
	}
	dir := s.extraGeoDir()
	if dir == "" {
		writeError(w, 409, "additional GeoData asset directory is not configured")
		return
	}
	select {
	case extraGeoSlot <- struct{}{}:
		defer func() { <-extraGeoSlot }()
	default:
		writeError(w, 503, "another database is being installed")
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil {
		writeError(w, 400, "invalid content type")
		return
	}
	var name, kind string
	var data []byte
	switch media {
	case "application/octet-stream":
		name, kind = r.URL.Query().Get("name"), r.URL.Query().Get("kind")
		if !extraGeoName.MatchString(name) || (kind != "geoip" && kind != "geosite") {
			writeError(w, 400, "invalid database name or type")
			return
		}
		data, e = io.ReadAll(http.MaxBytesReader(w, r.Body, extraGeoMaxBytes))
		if e != nil {
			writeError(w, 413, "file too large or unreadable")
			return
		}
	case "application/json":
		if !validLocalJSONRequest(r) {
			writeError(w, 403, "local JSON request required")
			return
		}
		var req struct {
			Name     string
			Kind     string
			URL      string
			SHA256   string
			Expected *geoDownloadChannel `json:"download_channel,omitempty"`
		}
		if decodeStrictJSON(w, r, &req, 8192) != nil {
			writeError(w, 400, "invalid source request")
			return
		}
		name, kind = req.Name, req.Kind
		if !extraGeoName.MatchString(name) || (kind != "geoip" && kind != "geosite") {
			writeError(w, 400, "invalid database name or type")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		socksAddr, routeErr := s.geoDownloadSOCKS(req.Expected)
		if routeErr != nil {
			writeError(w, 409, routeErr.Error())
			return
		}
		data, e = geodata.FetchWithSOCKS(ctx, geodata.Source{URL: req.URL, SHA256: req.SHA256}, socksAddr)
		if e != nil {
			writeError(w, 422, "Не удалось загрузить или проверить SHA-256 через выбранный канал; проверьте HTTPS URL, канал или загрузите локальный файл")
			return
		}
	default:
		writeError(w, 415, "use JSON or binary file")
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.rejectInvalidSubscriptionState(w) {
		return
	}
	if s.extraGeoDir() != dir {
		writeError(w, 409, "asset directory changed")
		return
	}
	asset, e := publishExtraGeo(dir, name, kind, data)
	if e != nil {
		writeError(w, 422, "database not installed: "+strings.TrimSpace(e.Error()))
		return
	}
	s.recordEvent("info", "geodata", "extra_installed", "Additional validated GeoData file installed")
	writeJSON(w, 200, asset)
}
