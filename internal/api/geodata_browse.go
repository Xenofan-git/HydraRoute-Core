package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"hydraroute.local/core/internal/geodata"
)

// Limit concurrent memory-intensive database reads on small ARM boards.
var geoBrowseSlot = make(chan struct{}, 1)

func (s *Server) geoDataBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if !validLocalReadRequest(r) {
		writeError(w, http.StatusForbidden, "local request required")
		return
	}
	q := r.URL.Query()
	name := q.Get("file")
	kind := name
	var extra *extraGeoAsset
	if name != "geoip.dat" && name != "geosite.dat" {
		for _, a := range extraGeoList(s.extraGeoDir()) {
			if a.Name == name {
				copy := a
				extra = &copy
				kind = a.Kind + ".dat"
				break
			}
		}
	}
	if name != "geoip.dat" && name != "geosite.dat" && extra == nil {
		writeError(w, 400, "unsupported database file")
		return
	}
	offset := 0
	if q.Has("offset") {
		v, err := strconv.Atoi(q.Get("offset"))
		if err != nil || v < 0 {
			writeError(w, 400, "invalid offset")
			return
		}
		offset = v
	}
	select {
	case geoBrowseSlot <- struct{}{}:
		defer func() { <-geoBrowseSlot }()
	default:
		writeError(w, 503, "database reader busy")
		return
	}
	dir := strings.TrimSpace(os.Getenv("XRAY_LOCATION_ASSET"))
	if !filepath.IsAbs(dir) {
		writeError(w, 503, "database directory unavailable")
		return
	}
	info, err := os.Lstat(dir)
	if err == nil && info.Mode()&os.ModeSymlink != 0 && s.stateDir != "" && dir == filepath.Join(s.stateDir, "geodata", "current") {
		st := geodata.InspectStore(filepath.Join(s.stateDir, "geodata"))
		if st.Ready && !st.Pending && st.Error == "" {
			info, err = os.Stat(dir)
		}
	}
	if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
		writeError(w, 503, "database directory unavailable or unsafe")
		return
	}
	path := filepath.Join(dir, name)
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0002 != 0 || info.Size() <= 0 || info.Size() > maxGeoDataAssetBytes {
		writeError(w, 404, "database unavailable or unsafe")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, 503, "database unavailable")
		return
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() || actual.Mode().Perm()&0002 != 0 {
		writeError(w, 503, "database changed")
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxGeoDataAssetBytes+1))
	if err != nil || int64(len(data)) != actual.Size() {
		writeError(w, 503, "database changed or unreadable")
		return
	}
	if extra != nil {
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != extra.SHA256 {
			writeError(w, 422, "database checksum mismatch")
			return
		}
	}
	page, err := geodata.Browse(kind, data, q.Get("tag"), offset, 200)
	if err != nil {
		writeError(w, 422, "database or category invalid")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, page)
}
