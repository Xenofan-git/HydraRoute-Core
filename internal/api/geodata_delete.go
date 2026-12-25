package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Deletion is deliberately limited to validated additional filenames. The
// active standard pair and the rollback generations are never candidates.
func (s *Server) geoDataDeleteExtra(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !validLocalJSONRequest(r) {
		writeError(w, 403, "local same-origin JSON request required")
		return
	}
	var req struct {
		Files []string `json:"files"`
	}
	if decodeStrictJSON(w, r, &req, 8192) != nil || len(req.Files) == 0 || len(req.Files) > extraGeoMaxFiles {
		writeError(w, 400, "Некорректный список файлов")
		return
	}
	seen := map[string]bool{}
	source := ""
	for _, n := range req.Files {
		m := extraGeoFile.FindStringSubmatch(n)
		if m == nil || seen[n] || (source != "" && !strings.EqualFold(source, m[2])) {
			writeError(w, 400, "Разрешено удалять только дополнительные файлы одного источника")
			return
		}
		seen[n] = true
		source = m[2]
	}
	select {
	case extraGeoSlot <- struct{}{}:
		defer func() { <-extraGeoSlot }()
	default:
		writeError(w, 409, "Выполняется другая операция с GeoData")
		return
	}
	if !s.trySubscriptionOperation(w, r) {
		return
	}
	defer s.opMu.Unlock()
	if s.rejectSubscriptionMutation(w) {
		return
	}
	if err := s.checkGeoDataStartup(); err != nil {
		writeError(w, 409, "GeoData требует восстановления")
		return
	}
	dir := s.extraGeoDir()
	if dir == "" || s.routingStore == nil || s.supervisor == nil {
		writeError(w, 409, "Не удалось проверить хранилище GeoData")
		return
	}
	// Check persisted rules including disabled ones, not only live Xray rules.
	cfg, _, err := s.routingStore.Load()
	if err != nil {
		writeError(w, 409, "Не удалось проверить сохранённые правила")
		return
	}
	saved, err := json.Marshal(cfg)
	if err != nil {
		writeError(w, 409, "Не удалось проверить сохранённые правила")
		return
	}
	smart, err := json.Marshal(s.smartDNSConfig)
	if err != nil {
		writeError(w, 409, "Не удалось проверить Smart DNS")
		return
	}
	_, configPath := s.supervisor.Paths()
	prepared, err := os.ReadFile(configPath)
	if err != nil && !(os.IsNotExist(err) && !s.supervisor.Status().Running) {
		writeError(w, 409, "Не удалось проверить конфигурацию Xray")
		return
	}
	if err == nil && !json.Valid(prepared) {
		writeError(w, 409, "Не удалось проверить конфигурацию Xray")
		return
	}
	for _, n := range req.Files {
		if bytes.Contains(saved, []byte(n)) || bytes.Contains(prepared, []byte(n)) || bytes.Contains(smart, []byte(n)) {
			writeError(w, 409, "Файлы используются правилами маршрутизации или DNS. Сначала измените эти правила.")
			return
		}
		st, e := os.Lstat(filepath.Join(dir, n))
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
			writeError(w, 409, "Список файлов изменился; обновите состояние")
			return
		}
	}
	// Stage all names before deleting any file bytes. On a partial rename
	// failure, restore them. A crash can leave only unused files in quarantine.
	if err := removeExtraGeoBatch(dir, req.Files); err != nil {
		writeError(w, 500, "Не удалось удалить список GeoData")
		return
	}
	s.recordEvent("info", "geodata", "extra_deleted", "Unused additional GeoData files removed")
	writeJSON(w, 200, map[string]any{"deleted": len(req.Files)})
}

func removeExtraGeoBatch(dir string, names []string) error {
	staging, err := os.MkdirTemp(dir, ".geo-delete-")
	if err != nil {
		return err
	}
	moved := []string{}
	for _, n := range names {
		if err = os.Rename(filepath.Join(dir, n), filepath.Join(staging, n)); err != nil {
			var restore error
			for _, m := range moved {
				restore = errors.Join(restore, os.Rename(filepath.Join(staging, m), filepath.Join(dir, m)))
			}
			if restore == nil {
				_ = os.Remove(staging)
			}
			return errors.Join(err, restore)
		}
		moved = append(moved, n)
	}
	// Names are no longer in the active directory. Sync before removing the
	// private staging files; this never alters the standard base or any rule.
	d, e := os.Open(dir)
	if e == nil {
		e = d.Sync()
		_ = d.Close()
	}
	if e != nil {
		return e
	}
	return os.RemoveAll(staging)
}
