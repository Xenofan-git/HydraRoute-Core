package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"hydraroute.local/core/internal/geodata"
)

type presetGeoJob struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Phase  string `json:"phase"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Done   bool   `json:"done"`
}

func (s *Server) geoPresetUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if !validLocalReadRequest(r) {
			writeError(w, 403, "local request required")
			return
		}
		s.presetGeoMu.Lock()
		job := s.presetGeoJob
		s.presetGeoMu.Unlock()
		if job.ID == "" || job.ID != r.URL.Query().Get("id") {
			writeError(w, 404, "update status unavailable")
			return
		}
		writeJSON(w, 200, job)
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, 403, "local JSON request required")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if decodeStrictJSON(w, r, &req, 4096) != nil || !geodata.KnownPreset(req.Name) {
		writeError(w, 400, "unknown ready GeoData source")
		return
	}
	if s.extraGeoDir() == "" {
		writeError(w, 409, "GeoData asset directory is not configured")
		return
	}
	s.presetGeoMu.Lock()
	defer s.presetGeoMu.Unlock()
	if s.presetGeoJob.ID != "" && !s.presetGeoJob.Done {
		if s.presetGeoJob.Name == req.Name {
			writeJSON(w, 202, s.presetGeoJob)
		} else {
			writeError(w, 409, "another GeoData update is running")
		}
		return
	}
	select {
	case extraGeoSlot <- struct{}{}:
	default:
		writeError(w, 409, "another database is being installed")
		return
	}
	s.presetGeoSeq++
	job := presetGeoJob{ID: strconv.FormatInt(time.Now().UnixNano(), 10) + "-" + strconv.FormatUint(s.presetGeoSeq, 10), Name: req.Name, Phase: "download"}
	s.presetGeoJob = job
	go s.runGeoPresetJob(job)
	writeJSON(w, 202, job)
}

func (s *Server) setPresetPhase(id, phase string) {
	s.presetGeoMu.Lock()
	defer s.presetGeoMu.Unlock()
	if s.presetGeoJob.ID == id {
		s.presetGeoJob.Phase = phase
	}
}
func (s *Server) runGeoPresetJob(job presetGeoJob) {
	defer func() { <-extraGeoSlot }()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	result, err := s.performGeoPreset(ctx, job.Name, func(phase string) { s.setPresetPhase(job.ID, phase) }, geodata.FetchPreset)
	s.presetGeoMu.Lock()
	defer s.presetGeoMu.Unlock()
	if s.presetGeoJob.ID != job.ID {
		return
	}
	s.presetGeoJob.Done = true
	s.presetGeoJob.Phase = "finished"
	if err != nil {
		s.presetGeoJob.Error = err.Error()
		s.recordEvent("error", "geodata", "preset_failed", "Ready GeoData source update failed")
	} else {
		s.presetGeoJob.Result = result
		s.recordEvent("info", "geodata", "preset_finished", "Ready GeoData source update finished")
	}
}

func geoLocalHash(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxGeoDataAssetBytes {
		return "", errors.New("active database unavailable")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) {
		return "", errors.New("active database changed")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxGeoDataAssetBytes+1))
	if err != nil || n != st.Size() {
		return "", errors.New("active database unreadable")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Server) performGeoPreset(ctx context.Context, name string, phase func(string), fetch func(context.Context, string) ([]geodata.PresetAsset, error)) (string, error) {
	dir := s.extraGeoDir()
	if dir == "" {
		return "", errors.New("GeoData storage unavailable")
	}
	if err := s.checkGeoDataStartup(); err != nil {
		return "", err
	}
	phase("download")
	assets, err := fetch(ctx, name)
	if err != nil {
		return "", err
	}
	if len(assets) == 0 || len(assets) > 2 {
		return "", errors.New("invalid provider asset batch")
	}
	seen := map[string]bool{}
	for _, a := range assets {
		sum := sha256.Sum256(a.Data)
		if seen[a.Kind] || (a.Kind != "geoip" && a.Kind != "geosite") || len(a.Data) > extraGeoMaxBytes || hex.EncodeToString(sum[:]) != a.SHA256 {
			return "", errors.New("invalid verified provider asset")
		}
		seen[a.Kind] = true
		if err := geodata.ValidateTyped(a.Kind+".dat", a.Data); err != nil {
			return "", err
		}
	}
	phase("validate")
	if !s.opMu.TryLock() {
		return "", errors.New("another configuration operation is running; retry")
	}
	defer s.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.checkGeoDataStartup(); err != nil {
		return "", err
	}
	if s.extraGeoDir() != dir {
		return "", errors.New("GeoData storage changed")
	}
	if err := s.pendingSubscriptionRecovery(); err != nil {
		return "", err
	}
	pending, err := s.activeHandoffs()
	if err != nil || len(pending) > 0 {
		return "", errors.New("subscription transition is in progress")
	}
	if name == "Geo-Aggregator" && geodata.IsAggregatorBase(dir) {
		if !seen["geoip"] || !seen["geosite"] {
			return "", errors.New("both base files required")
		}
		var ip, site []byte
		unchanged := true
		for _, a := range assets {
			old, e := geoLocalHash(filepath.Join(dir, a.Kind+".dat"))
			if e != nil {
				return "", e
			}
			if old != a.SHA256 {
				unchanged = false
			}
			if a.Kind == "geoip" {
				ip = a.Data
			} else {
				site = a.Data
			}
		}
		if unchanged {
			return "unchanged", nil
		}
		if s.supervisor == nil || !s.supervisor.Status().Running {
			return "", errors.New("Xray must be running to update active databases")
		}
		binary, config := s.supervisor.Paths()
		phase("activate")
		err := geodata.ActivateLegacyPair(ctx, s.stateDir, ip, site, (geodata.XrayCheck{Binary: binary, Config: config}).Check, geodata.SupervisorAdapter{Supervisor: s.supervisor}, s.geoRuntimeProbe)
		s.reloadGeoDataConsumers()
		if err != nil {
			return "", err
		}
		return "activated", nil
	}
	// Additional assets use immutable content-addressed filenames. Existing
	// rules remain pinned to their original files; never silently rewrite them.
	existing := extraGeoList(dir)
	names := map[string]bool{}
	var total int64
	for _, a := range existing {
		names[a.Name] = true
		total += a.Size
	}
	count := len(existing)
	changed := false
	for _, a := range assets {
		filename := "hr-" + a.Kind + "-" + name + "-" + a.SHA256 + ".dat"
		if !names[filename] {
			count++
			total += int64(len(a.Data))
			changed = true
		}
	}
	if count > extraGeoMaxFiles || total > extraGeoTotalBytes {
		return "", errors.New("additional GeoData storage limit reached; previous versions preserved")
	}
	phase("install")
	done := 0
	for _, a := range assets {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if _, err := publishExtraGeo(dir, name, a.Kind, a.Data); err != nil {
			return "", fmt.Errorf("additional databases installed: %d of %d; %w", done, len(assets), err)
		}
		done++
	}
	if !changed {
		return "unchanged", nil
	}
	return "installed", nil
}
