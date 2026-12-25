package api

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

type geoDownloadChannel struct {
	Mode      string `json:"mode"`
	ProfileID string `json:"profile_id,omitempty"`
}

var geoDownloadProfileID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func validGeoDownloadChannel(c geoDownloadChannel) bool {
	return (c.Mode == "direct" && c.ProfileID == "") || (c.Mode == "socks5" && geoDownloadProfileID.MatchString(c.ProfileID))
}

func (s *Server) loadGeoDownloadChannelLocked() (geoDownloadChannel, error) {
	base := geoDownloadChannel{Mode: "direct"}
	if s.stateDir == "" {
		return base, nil
	}
	dir := filepath.Join(s.stateDir, "geo-catalog")
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return base, nil
	}
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return geoDownloadChannel{}, errors.New("unsafe GeoData settings directory")
	}
	path := filepath.Join(dir, "download-channel.json")
	st, err = os.Lstat(path)
	if os.IsNotExist(err) {
		return base, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 4096 {
		return geoDownloadChannel{}, errors.New("invalid GeoData download channel settings")
	}
	f, err := os.Open(path)
	if err != nil {
		return geoDownloadChannel{}, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return geoDownloadChannel{}, errors.New("GeoData settings changed")
	}
	dec := json.NewDecoder(io.LimitReader(f, 4097))
	dec.DisallowUnknownFields()
	var c geoDownloadChannel
	if dec.Decode(&c) != nil || !validGeoDownloadChannel(c) {
		return geoDownloadChannel{}, errors.New("invalid GeoData download channel settings")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return geoDownloadChannel{}, errors.New("invalid GeoData download channel settings")
	}
	return c, nil
}

func (s *Server) saveGeoDownloadChannelLocked(c geoDownloadChannel) error {
	if s.stateDir == "" {
		return errors.New("state directory required")
	}
	dir := filepath.Join(s.stateDir, "geo-catalog")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("unsafe GeoData settings directory")
	}
	path := filepath.Join(dir, "download-channel.json")
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
			return errors.New("unsafe GeoData settings file")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(dir, ".download-channel-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// The selected ID is resolved from the stored profile and the actual prepared
// Xray inbound. No externally supplied proxy address or shared route is used.
func (s *Server) geoProfileLocalAddress(id string, requireRunning bool) (string, error) {
	if !geoDownloadProfileID.MatchString(id) || s.profileStore == nil {
		return "", errors.New("Выбранный SOCKS5-профиль недоступен")
	}
	p, err := s.profileStore.Get(id)
	if err != nil || !p.Enabled || p.Port < 1024 {
		return "", errors.New("Выбранный SOCKS5-профиль недоступен")
	}
	host := p.Listen
	if host == "" {
		host = "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return "", errors.New("Требуется локальный SOCKS5-профиль")
	}
	addr := net.JoinHostPort(host, strconv.Itoa(int(p.Port)))
	if !requireRunning {
		return addr, nil
	}
	if s.supervisor == nil || !s.supervisor.Status().Running {
		return "", errors.New("Запустите Xray для загрузки через SOCKS5")
	}
	data, err := s.supervisor.SnapshotConfig()
	var root struct {
		Inbounds []struct {
			Tag, Protocol, Listen string
			Port                  int
		}
	}
	if err != nil || json.Unmarshal(data, &root) != nil {
		return "", errors.New("Конфигурация Xray недоступна")
	}
	for _, in := range root.Inbounds {
		if in.Tag == "hr_in_"+p.ID && in.Protocol == "socks" && in.Port == int(p.Port) {
			inHost := in.Listen
			if inHost == "" {
				inHost = "127.0.0.1"
			}
			if ip := net.ParseIP(inHost); ip != nil && ip.IsLoopback() && ip.Equal(net.ParseIP(host)) {
				return addr, nil
			}
		}
	}
	return "", errors.New("Локальный SOCKS5 выбранного подключения недоступен")
}

// Empty SOCKS address means explicit direct mode only. A stale selection or
// invalid file is a hard error, never a request to silently use direct.
func (s *Server) geoDownloadSOCKS(expected *geoDownloadChannel) (string, error) {
	s.geoDownloadMu.Lock()
	c, err := s.loadGeoDownloadChannelLocked()
	s.geoDownloadMu.Unlock()
	if err != nil {
		return "", errors.New("Не удалось прочитать канал загрузки GeoData")
	}
	if expected != nil && (!validGeoDownloadChannel(*expected) || *expected != c) {
		return "", errors.New("Канал загрузки изменился; обновите настройки")
	}
	if c.Mode == "direct" {
		return "", nil
	}
	return s.geoProfileLocalAddress(c.ProfileID, true)
}

func (s *Server) geoDataDownloadChannel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		methodNotAllowed(w)
		return
	}
	if (r.Method == http.MethodGet && !validLocalReadRequest(r)) || (r.Method == http.MethodPut && !validLocalJSONRequest(r)) {
		writeError(w, 403, "local same-origin request required")
		return
	}
	if s.stateDir == "" {
		writeError(w, 503, "state directory required")
		return
	}
	s.geoDownloadMu.Lock()
	defer s.geoDownloadMu.Unlock()
	if r.Method == http.MethodGet {
		c, err := s.loadGeoDownloadChannelLocked()
		if err != nil {
			writeError(w, 500, "Не удалось прочитать канал загрузки GeoData")
			return
		}
		writeJSON(w, 200, c)
		return
	}
	var c geoDownloadChannel
	if decodeStrictJSON(w, r, &c, 4096) != nil || !validGeoDownloadChannel(c) {
		writeError(w, 400, "Выберите прямую загрузку или SOCKS5-профиль")
		return
	}
	if c.Mode == "socks5" {
		if _, err := s.geoProfileLocalAddress(c.ProfileID, false); err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	if err := s.saveGeoDownloadChannelLocked(c); err != nil {
		writeError(w, 500, "Не удалось сохранить канал загрузки GeoData")
		return
	}
	writeJSON(w, 200, c)
}
