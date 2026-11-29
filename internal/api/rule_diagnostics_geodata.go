package api

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/geodata"
)

var diagnosticAssetName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,123}\\.dat$")

type diagnosticGeoSelection struct{ file, kind, selector string }

// External GeoIP and GeoSite references are typed. Filenames are not paths.
func diagnosticGeoReference(v string) (diagnosticGeoSelection, bool) {
	for _, kind := range []string{"geoip", "geosite"} {
		if tag, ok := strings.CutPrefix(v, kind+":"); ok {
			return diagnosticGeoSelection{kind + ".dat", kind + ".dat", tag}, true
		}
	}
	parts := strings.Split(v, ":")
	if len(parts) != 3 || (parts[0] != "ext" && parts[0] != "ext-ip") || !diagnosticAssetName.MatchString(parts[1]) || (parts[0] == "ext" && strings.EqualFold(parts[1], "geoip.dat")) || parts[2] == "" {
		return diagnosticGeoSelection{}, false
	}
	kind := "geosite.dat"
	if parts[0] == "ext-ip" {
		kind = "geoip.dat"
	}
	return diagnosticGeoSelection{parts[1], kind, parts[2]}, true
}

// Read only selected local assets. No activation or downloads.
func (s *Server) diagnosticGeoExpansions(cfg compiler.RoutingConfig) map[string][]string {
	result, _ := s.diagnosticGeoExpansionsDetailed(cfg)
	return result
}
func (s *Server) diagnosticGeoExpansionsDetailed(cfg compiler.RoutingConfig) (map[string][]string, map[string]string) {
	result := map[string][]string{}
	reasons := map[string]string{}
	if !cfg.Enabled || len(cfg.Rules) > 256 {
		return result, reasons
	}
	wanted := map[string]diagnosticGeoSelection{}
	for _, r := range cfg.Rules {
		if !r.AppliesToShared() {
			continue
		}
		d, i, err := compiler.RuleMatchValues(r)
		if err != nil {
			continue
		}
		for _, v := range append(d, i...) {
			if selection, ok := diagnosticGeoReference(v); ok {
				wanted[v] = selection
			}
		}
	}
	for v := range wanted {
		reasons[v] = "not_processed"
	}
	if len(wanted) == 0 {
		return result, reasons
	}
	select {
	case geoBrowseSlot <- struct{}{}:
		defer func() { <-geoBrowseSlot }()
	default:
		for v := range wanted {
			reasons[v] = "busy"
		}
		return result, reasons
	}
	if !s.opMu.TryLock() {
		for v := range wanted {
			reasons[v] = "busy"
		}
		return result, reasons
	}
	defer s.opMu.Unlock()
	dir := strings.TrimSpace(os.Getenv("XRAY_LOCATION_ASSET"))
	if !filepath.IsAbs(dir) {
		for v := range wanted {
			reasons[v] = "asset_unavailable"
		}
		return result, reasons
	}
	info, err := os.Lstat(dir)
	if err == nil && info.Mode()&os.ModeSymlink != 0 && s.stateDir != "" && dir == filepath.Join(s.stateDir, "geodata", "current") {
		st := geodata.InspectStore(filepath.Join(s.stateDir, "geodata"))
		if st.Ready && !st.Pending && st.Error == "" {
			dir, err = filepath.EvalSymlinks(dir)
			if err == nil {
				info, err = os.Lstat(dir)
			}
		}
	}
	if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
		for v := range wanted {
			reasons[v] = "asset_unavailable"
		}
		return result, reasons
	}
	// Standard files have priority. Bound total reads, selections and
	// expansion work even when a draft references many custom files.
	files := map[string][]string{}
	for v, sel := range wanted {
		files[sel.file] = append(files[sel.file], v)
	}
	order := []string{"geoip.dat", "geosite.dat"}
	custom := []string{}
	for file := range files {
		if file != "geoip.dat" && file != "geosite.dat" {
			custom = append(custom, file)
		}
	}
	sort.Strings(custom)
	if len(custom) > 4 {
		for _, file := range custom[4:] {
			for _, v := range files[file] {
				reasons[v] = "budget"
			}
		}
		custom = custom[:4]
	}
	order = append(order, custom...)
	remaining, bytesLeft, selections := 100000, 64<<20, 256
	for _, file := range order {
		keys := files[file]
		if len(keys) == 0 || remaining <= 0 || bytesLeft <= 0 || selections <= 0 {
			for _, v := range keys {
				reasons[v] = "budget"
			}
			continue
		}
		data := readDiagnosticAsset(dir, file, bytesLeft)
		if data == nil {
			for _, v := range keys {
				reasons[v] = "asset_unavailable"
			}
			continue
		}
		bytesLeft -= len(data)
		sort.Strings(keys)

		for _, v := range keys {
			if remaining <= 0 || selections <= 0 {
				reasons[v] = "budget"
				continue
			}
			selections--
			sel := wanted[v]
			items, err := geodata.DiagnosticCategory(sel.kind, data, sel.selector, remaining)
			if err != nil {
				reason := "category_invalid"
				msg := err.Error()
				if strings.Contains(msg, "limit exceeded") {
					reason = "budget"
				} else if strings.Contains(msg, "not found or empty") {
					reason = "missing_or_empty"
				} else if strings.Contains(msg, "unsupported") {
					reason = "unsupported"
				}
				reasons[v] = reason
				continue
			}
			delete(reasons, v)
			result[v] = items
			remaining -= len(items)
		}
	}
	return result, reasons
}
func readDiagnosticAsset(dir, name string, budget int) []byte {
	if !diagnosticAssetName.MatchString(name) || budget <= 0 {
		return nil
	}
	limit := min(32<<20, budget)
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0002 != 0 || info.Size() <= 0 || info.Size() > int64(limit) {
		return nil
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() || actual.Mode().Perm()&0002 != 0 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || int64(len(data)) != actual.Size() || len(data) > limit {
		return nil
	}
	return data
}
