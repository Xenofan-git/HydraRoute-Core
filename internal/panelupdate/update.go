package panelupdate

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

var Version = "dev"

const Socket = "/run/hydraroute-update/agent.sock"
const Binary = "/usr/local/libexec/hydraroute/hrapi"
const releaseAPI = "https://api.github.com/repos/Xenofan-git/HydraRoute-Core/releases/latest"
const maxBinary = 96 << 20

var versionPattern = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func Revision() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}

type Status struct {
	Installed    string `json:"installed"`
	Architecture string `json:"architecture"`
	Available    string `json:"available,omitempty"`
	Notes        string `json:"notes,omitempty"`
	Ready        bool   `json:"ready"`
	Phase        string `json:"phase"`
	Message      string `json:"message,omitempty"`
}
type release struct {
	Tag        string `json:"tag_name"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

func newer(candidate, current string) bool {
	a, b := versionPattern.FindStringSubmatch(candidate), versionPattern.FindStringSubmatch(current)
	if a == nil {
		return false
	}
	if current == "dev" {
		return true
	}
	if b == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}
func trusted(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	switch u.Hostname() {
	case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
		return true
	}
	return false
}
func githubClient() *http.Client {
	return &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !trusted(r.URL) {
			return errors.New("untrusted release redirect")
		}
		return nil
	}}
}
func fetch(ctx context.Context, c *http.Client, link string, max int64) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", link, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "HydraRoute-Core-Updater")
	res, e := c.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub HTTP %d", res.StatusCode)
	}
	data, e := io.ReadAll(io.LimitReader(res.Body, max+1))
	if e != nil {
		return nil, e
	}
	if int64(len(data)) > max {
		return nil, errors.New("release file exceeds size limit")
	}
	return data, nil
}
func assetName() string { return "hrapi-linux-" + runtime.GOARCH }
func checksum(manifest []byte, name string) (string, error) {
	var found string
	for _, line := range strings.Split(string(manifest), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || strings.TrimPrefix(f[1], "*") != name {
			continue
		}
		b, e := hex.DecodeString(f[0])
		if e != nil || len(b) != 32 || found != "" {
			return "", errors.New("invalid or duplicate checksum")
		}
		found = strings.ToLower(f[0])
	}
	if found == "" {
		return "", errors.New("binary checksum not found")
	}
	return found, nil
}
func checkELF(path string) error {
	f, e := elf.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	expected := elf.EM_X86_64
	if runtime.GOARCH == "arm64" {
		expected = elf.EM_AARCH64
	}
	if f.Class != elf.ELFCLASS64 || f.Machine != expected {
		return errors.New("wrong binary architecture")
	}
	return nil
}

type Agent struct {
	mu        sync.Mutex
	status    Status
	client    *http.Client
	candidate string
}

func localVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, Binary, "-version").Output()
	if e != nil {
		return Version
	}
	v := strings.TrimSpace(string(b))
	if v == "dev" || versionPattern.MatchString(v) {
		return v
	}
	return Version
}
func NewAgent() *Agent {
	return &Agent{client: githubClient(), status: Status{Installed: localVersion(), Architecture: runtime.GOARCH, Phase: "idle"}}
}
func (a *Agent) snapshot() Status { a.mu.Lock(); defer a.mu.Unlock(); return a.status }
func (a *Agent) progress(phase, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Phase = phase
	a.status.Message = message
}
func (a *Agent) fail(e error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Phase = "error"
	a.status.Message = e.Error()
	a.status.Ready = false
	a.candidate = ""
}
func (a *Agent) lookup() {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	b, e := fetch(ctx, a.client, releaseAPI, 1<<20)
	if e != nil {
		if e.Error() == "GitHub HTTP 404" {
			a.progress("no_release", "Пока нет опубликованных релизов")
			return
		}
		a.fail(e)
		return
	}
	var r release
	if e = json.Unmarshal(b, &r); e != nil || r.Draft || r.Prerelease || !versionPattern.MatchString(r.Tag) {
		a.fail(errors.New("invalid stable release metadata"))
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Available = r.Tag
	a.status.Notes = r.Body
	if len(a.status.Notes) > 12000 {
		a.status.Notes = a.status.Notes[:12000]
	}
	if !newer(r.Tag, a.status.Installed) {
		a.status.Phase = "current"
		a.status.Message = "Установлена последняя версия"
		if r.Tag != a.status.Installed {
			a.status.Message = "Установлена более новая сборка"
		}
		return
	}
	haveBinary, haveSum := false, false
	for _, x := range r.Assets {
		if x.Name == assetName() && x.Size > 0 && x.Size <= maxBinary {
			haveBinary = true
		}
		if x.Name == "SHA256SUMS" && x.Size > 0 && x.Size <= 65536 {
			haveSum = true
		}
	}
	if !haveBinary || !haveSum {
		a.status.Phase = "error"
		a.status.Message = "В релизе отсутствует сборка для этой архитектуры или SHA256SUMS"
		return
	}
	a.candidate = r.Tag
	a.status.Ready = true
	a.status.Phase = "available"
	a.status.Message = "Доступно обновление"
}
func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/status" && r.URL.Path != "/check" && r.URL.Path != "/install" {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/status" && r.Method == "GET" {
		json.NewEncoder(w).Encode(a.snapshot())
		return
	}
	if r.Method != "POST" || r.URL.Path == "/status" {
		w.WriteHeader(405)
		return
	}
	a.mu.Lock()
	switch a.status.Phase {
	case "checking", "downloading", "verifying", "installing", "restarting", "rollback", "recovery_required":
		a.mu.Unlock()
		w.WriteHeader(409)
		return
	}
	if r.URL.Path == "/check" {
		a.status = Status{Installed: localVersion(), Architecture: runtime.GOARCH, Phase: "checking"}
		a.candidate = ""
		a.mu.Unlock()
		go a.lookup()
	} else {
		var req struct {
			Tag string `json:"tag"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || !a.status.Ready || a.candidate != req.Tag || !newer(req.Tag, a.status.Installed) {
			a.mu.Unlock()
			w.WriteHeader(409)
			return
		}
		a.status.Ready = false
		a.status.Phase = "downloading"
		a.mu.Unlock()
		go a.install(req.Tag)
	}
	json.NewEncoder(w).Encode(a.snapshot())
}
func command(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	out, e := exec.CommandContext(ctx, "/usr/bin/systemctl", args...).CombinedOutput()
	if e != nil {
		return fmt.Errorf("systemctl: %w: %.300s", e, out)
	}
	return nil
}

type health struct {
	Status  string
	Version string
	Runtime struct {
		Running    bool
		Configured bool
	}
}

func readHealth() (health, error) {
	var h health
	c := http.Client{Timeout: 2 * time.Second}
	r, e := c.Get("http://127.0.0.1:17890/healthz")
	if e != nil {
		return h, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return h, errors.New("health HTTP failure")
	}
	e = json.NewDecoder(io.LimitReader(r.Body, 65536)).Decode(&h)
	return h, e
}
func waitHealth(version string, wasRunning bool) error {
	deadline := time.Now().Add(50 * time.Second)
	for time.Now().Before(deadline) {
		h, e := readHealth()
		if e == nil && h.Status == "ok" && h.Version == version && (!wasRunning || h.Runtime.Running) {
			return nil
		}
		time.Sleep(time.Second)
	}
	return errors.New("new Core failed readiness check")
}
func (a *Agent) install(tag string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	base := "https://github.com/Xenofan-git/HydraRoute-Core/releases/download/" + tag + "/"
	sums, e := fetch(ctx, a.client, base+"SHA256SUMS", 65536)
	if e != nil {
		a.fail(e)
		return
	}
	expected, e := checksum(sums, assetName())
	if e != nil {
		a.fail(e)
		return
	}
	data, e := fetch(ctx, a.client, base+assetName(), maxBinary)
	if e != nil {
		a.fail(e)
		return
	}
	a.progress("verifying", "Проверка SHA256 и архитектуры")
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != expected {
		a.fail(errors.New("SHA256 mismatch"))
		return
	}
	dir := filepath.Dir(Binary)
	f, e := os.CreateTemp(dir, ".hrapi-update-")
	if e != nil {
		a.fail(e)
		return
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, e = f.Write(data); e == nil {
		e = f.Chmod(0755)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e == nil {
		e = checkELF(tmp)
	}
	if e != nil {
		a.fail(e)
		return
	}
	old := localVersion()
	h, e := readHealth()
	if e != nil || h.Status != "ok" {
		a.fail(errors.New("current Core health check failed; not installing"))
		return
	}
	a.progress("installing", "Резервное копирование и замена бинарника")
	if e = swapBinary(Binary, tmp, old, tag, h.Runtime.Running, func(phase string) {
		if phase == "rollback" {
			a.progress("rollback", "Восстановление предыдущего бинарника")
		} else {
			a.progress("restarting", "Перезапуск и проверка службы")
		}
	}, restartCore, waitHealth); e != nil {
		a.fail(e)
		return
	}

	a.mu.Lock()
	a.status.Installed = tag
	a.status.Phase = "done"
	a.status.Message = "Обновление установлено"
	a.candidate = ""
	a.mu.Unlock()
}
func restartCore() error { return command("restart", "hydraroute-core.service") }

type pendingUpdate struct {
	Old        string
	WasRunning bool
}

func syncDir(path string) error {
	d, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func clearPending(path string) error {
	if e := os.Remove(path + ".update-pending"); e != nil {
		return e
	}
	return syncDir(path)
}
func restoreBinary(path string, p pendingUpdate, restart func() error, ready func(string, bool) error) error {
	tmp := path + ".rollback-new"
	_ = os.Remove(tmp)
	if e := os.Link(path+".update-backup", tmp); e != nil {
		return e
	}
	defer os.Remove(tmp)
	if e := os.Rename(tmp, path); e != nil {
		return e
	}
	if e := syncDir(path); e != nil {
		return e
	}
	if e := restart(); e != nil {
		return e
	}
	if e := ready(p.Old, p.WasRunning); e != nil {
		return e
	}
	return clearPending(path)
}
func swapBinary(path, candidate, old, tag string, wasRunning bool, phase func(string), restart func() error, ready func(string, bool) error) error {
	marker := path + ".update-pending"
	if _, e := os.Stat(marker); !os.IsNotExist(e) {
		return errors.New("previous update requires recovery")
	}
	backup := path + ".update-backup"
	tmp := backup + ".new"
	_ = os.Remove(tmp)
	if e := os.Link(path, tmp); e != nil {
		return e
	}
	defer os.Remove(tmp)
	if e := os.Rename(tmp, backup); e != nil {
		return e
	}
	// Record the rollback intent durably before replacing the installed file.
	p := pendingUpdate{Old: old, WasRunning: wasRunning}
	f, e := os.CreateTemp(filepath.Dir(path), ".update-marker-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(p)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), marker); e != nil {
		return e
	}
	if e = syncDir(path); e != nil {
		return e
	}
	if e = os.Rename(candidate, path); e == nil {
		e = syncDir(path)
	}
	if e == nil {
		phase("restarting")
		e = restart()
		if e == nil {
			e = ready(tag, wasRunning)
		}
	}
	if e == nil {
		e = clearPending(path)
		return e
	}
	phase("rollback")
	if rb := restoreBinary(path, p, restart, ready); rb != nil {
		return fmt.Errorf("update failed: %v; rollback failed: %v", e, rb)
	}
	return fmt.Errorf("update failed, previous version restored: %v", e)
}
func recoverPending(path string, restart func() error, ready func(string, bool) error) error {
	b, e := os.ReadFile(path + ".update-pending")
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	var p pendingUpdate
	if e = json.Unmarshal(b, &p); e != nil {
		return e
	}
	if p.Old != "dev" && !versionPattern.MatchString(p.Old) {
		return errors.New("invalid rollback metadata")
	}
	return restoreBinary(path, p, restart, ready)
}
func ServeAgent() error {
	if os.Geteuid() != 0 {
		return errors.New("update agent requires system service root")
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return errors.New("unsupported architecture")
	}
	recoveryErr := recoverPending(Binary, restartCore, waitHealth)
	agent := NewAgent()
	if recoveryErr != nil {
		agent.status.Phase = "recovery_required"
		agent.status.Message = "Требуется ручное восстановление: " + recoveryErr.Error()
	}
	_ = os.Remove(Socket)
	l, e := net.Listen("unix", Socket)
	if e != nil {
		return e
	}
	defer l.Close()
	if e = os.Chmod(Socket, 0660); e != nil {
		return e
	}
	srv := http.Server{Handler: agent, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	return srv.Serve(l)
}
func Request(ctx context.Context, path, method string, body io.Reader) (Status, error) {
	var s Status
	t := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", Socket)
	}}
	defer t.CloseIdleConnections()
	c := http.Client{Transport: t, Timeout: 8 * time.Second}
	req, e := http.NewRequestWithContext(ctx, method, "http://localhost"+path, body)
	if e != nil {
		return s, e
	}
	req.Header.Set("Content-Type", "application/json")
	r, e := c.Do(req)
	if e != nil {
		return s, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return s, fmt.Errorf("update agent HTTP %d", r.StatusCode)
	}
	e = json.NewDecoder(io.LimitReader(r.Body, 65536)).Decode(&s)
	return s, e
}
