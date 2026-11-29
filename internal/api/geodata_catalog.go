package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

type geoCatalogEntry struct {
	Name    string `json:"name"`
	IP      string `json:"geoip_url"`
	Site    string `json:"geosite_url"`
	IPSHA   string `json:"geoip_sha256"`
	SiteSHA string `json:"geosite_sha256"`
}

func validateGeoCatalog(items []geoCatalogEntry) error {
	if len(items) > 32 {
		return errors.New("maximum 32 sources")
	}
	seen := map[string]bool{}
	for _, e := range items {
		name := strings.ToLower(strings.TrimSpace(e.Name))
		if name == "" || len(e.Name) > 120 || seen[name] || strings.IndexFunc(e.Name, unicode.IsControl) >= 0 {
			return errors.New("invalid or duplicate source name")
		}
		seen[name] = true
		if e.IP == "" && e.Site == "" {
			return errors.New("at least one HTTPS URL required")
		}
		for _, pair := range [][2]string{{e.IP, e.IPSHA}, {e.Site, e.SiteSHA}} {
			if pair[0] == "" {
				if pair[1] != "" {
					return errors.New("digest without URL")
				}
				continue
			}
			u, err := url.Parse(pair[0])
			if err != nil || len(pair[0]) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Port() != "" && u.Port() != "443") || strings.EqualFold(u.Hostname(), "localhost") {
				return errors.New("public HTTPS URL without credentials or query required")
			}
			if ip := net.ParseIP(u.Hostname()); ip != nil && (!ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
				return errors.New("private source address forbidden")
			}
			if pair[1] != "" {
				b, err := hex.DecodeString(pair[1])
				if err != nil || len(b) != 32 {
					return errors.New("invalid SHA-256")
				}
			}
		}
	}
	return nil
}

// Catalog stores source metadata only. It does not fetch or activate data.
func (s *Server) geoDataCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		methodNotAllowed(w)
		return
	}
	if (r.Method == http.MethodGet && !validLocalReadRequest(r)) || (r.Method == http.MethodPut && !validLocalJSONRequest(r)) {
		writeError(w, http.StatusForbidden, "local request required")
		return
	}
	if s.stateDir == "" {
		writeError(w, http.StatusServiceUnavailable, "state directory required")
		return
	}
	s.geoCatalogMu.Lock()
	defer s.geoCatalogMu.Unlock()
	dir := filepath.Join(s.stateDir, "geo-catalog")
	path := filepath.Join(dir, "sources.json")
	if r.Method == http.MethodGet {
		st, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			writeJSON(w, 200, map[string]any{"sources": []geoCatalogEntry{}})
			return
		}
		if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			writeError(w, 500, "unsafe catalog directory")
			return
		}
		st, err = os.Lstat(path)
		if os.IsNotExist(err) {
			writeJSON(w, 200, map[string]any{"sources": []geoCatalogEntry{}})
			return
		}
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 160<<10 {
			writeError(w, 500, "invalid catalog file")
			return
		}
		f, err := os.Open(path)
		if err != nil {
			writeError(w, 500, "cannot read catalog")
			return
		}
		defer f.Close()
		var items []geoCatalogEntry
		if json.NewDecoder(io.LimitReader(f, 160<<10)).Decode(&items) != nil || validateGeoCatalog(items) != nil {
			writeError(w, 500, "invalid catalog")
			return
		}
		if items == nil {
			items = []geoCatalogEntry{}
		}
		writeJSON(w, 200, map[string]any{"sources": items})
		return
	}
	var req struct {
		Sources []geoCatalogEntry `json:"sources"`
	}
	if decodeStrictJSON(w, r, &req, 160<<10) != nil || validateGeoCatalog(req.Sources) != nil {
		writeError(w, 400, "invalid source catalog: check names, HTTPS URLs and SHA-256")
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		writeError(w, 500, "cannot create catalog")
		return
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		writeError(w, 500, "unsafe catalog directory")
		return
	}
	if req.Sources == nil {
		req.Sources = []geoCatalogEntry{}
	}
	f, err := os.CreateTemp(dir, ".sources-*")
	if err != nil {
		writeError(w, 500, "cannot write catalog")
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(req.Sources)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Rename(f.Name(), path) != nil {
		writeError(w, 500, "cannot save catalog")
		return
	}
	writeJSON(w, 200, req)
}
