package panelauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
)

const cookieName = "hrcore_session"
const sessionTTL = 8 * time.Hour
const maxSessions = 128

type session struct {
	ctx     context.Context
	cancel  context.CancelFunc
	expires time.Time
}

type Manager struct {
	mu           sync.Mutex
	state        string
	creds        *credentials
	sessions     map[[32]byte]*session
	secureCookie bool
	attempts     int
	window       time.Time
}

func New(state string, secureCookie bool) (*Manager, error) {
	c, err := load(state)
	if err != nil {
		return nil, err
	}
	return &Manager{state: state, creds: c, sessions: make(map[[32]byte]*session), secureCookie: secureCookie}, nil
}

func (m *Manager) prune(now time.Time) {
	for k, s := range m.sessions {
		if !s.expires.After(now) {
			s.cancel()
			delete(m.sessions, k)
		}
	}
}

func tokenKey(r *http.Request) ([32]byte, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) != 43 {
		return [32]byte{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, false
	}
	return sha256.Sum256(raw), true
}

func (m *Manager) session(r *http.Request) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune(time.Now())
	key, ok := tokenKey(r)
	if !ok {
		return nil
	}
	return m.sessions[key]
}

func (m *Manager) revoke(r *http.Request) {
	if k, ok := tokenKey(r); ok {
		if s := m.sessions[k]; s != nil {
			s.cancel()
			delete(m.sessions, k)
		}
	}
}

func (m *Manager) revokeAll() {
	for k, s := range m.sessions {
		s.cancel()
		delete(m.sessions, k)
	}
}

func (m *Manager) setCookie(w http.ResponseWriter, r *http.Request, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: m.secureCookie || r.TLS != nil, MaxAge: age})
}

func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func reject(w http.ResponseWriter, code int, msg string) {
	respond(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		reject(w, 415, "JSON required")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if err = d.Decode(dst); err != nil {
		reject(w, 400, "Invalid request")
		return false
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		reject(w, 400, "Invalid request")
		return false
	}
	return true
}

func (m *Manager) allowAttempt(now time.Time) bool {
	if m.window.IsZero() || now.Sub(m.window) >= time.Minute {
		m.window = now
		m.attempts = 0
	}
	if m.attempts >= 5 {
		return false
	}
	m.attempts++
	return true
}

func (m *Manager) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.creds == nil {
		reject(w, 503, "Сначала задайте пароль администратора через hrapi -auth-init")
		return
	}
	if !m.allowAttempt(time.Now()) {
		w.Header().Set("Retry-After", "60")
		reject(w, 429, "Слишком много попыток. Повторите через минуту")
		return
	}
	if !m.creds.matches(body.Username, body.Password) {
		reject(w, 401, "Неверный логин или пароль")
		return
	}
	m.prune(time.Now())
	m.revoke(r)
	if len(m.sessions) >= maxSessions {
		reject(w, 503, "Слишком много активных сессий")
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		reject(w, 500, "Не удалось создать сессию")
		return
	}
	expiry := time.Now().Add(sessionTTL)
	ctx, cancel := context.WithDeadline(context.Background(), expiry)
	m.sessions[sha256.Sum256(raw)] = &session{ctx: ctx, cancel: cancel, expires: expiry}
	m.attempts = 0
	m.setCookie(w, r, base64.RawURLEncoding.EncodeToString(raw), int(sessionTTL/time.Second))
	respond(w, 200, map[string]bool{"ok": true})
}

func (m *Manager) change(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(w, r, &body) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune(time.Now())
	k, ok := tokenKey(r)
	if !ok || m.sessions[k] == nil {
		reject(w, 401, "Войдите в панель")
		return
	}
	if !m.allowAttempt(time.Now()) {
		reject(w, 429, "Слишком много попыток")
		return
	}
	if !m.creds.matches(m.creds.User, body.Current) {
		reject(w, 403, "Неверный текущий пароль")
		return
	}
	c, err := newCredentials(m.creds.User, body.New)
	if err != nil {
		reject(w, 400, err.Error())
		return
	}
	if err = save(m.state, c, false); err != nil {
		// If rename succeeded but the directory sync failed, fail closed with
		// the actual on-disk account rather than retaining stale credentials.
		m.creds, _ = load(m.state)
		m.revokeAll()
		reject(w, 500, "Не удалось подтвердить сохранение пароля. Войдите заново")
		return
	}
	m.creds = &c
	m.attempts = 0
	m.revokeAll()
	m.setCookie(w, r, "", -1)
	respond(w, 200, map[string]bool{"ok": true})
}

// Wrap is the outer HTTP boundary; valid enforces the Core's existing
// loopback, authority, Origin and Fetch Metadata rules before routing.
func (m *Manager) Wrap(next, assets http.Handler, valid func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if !valid(r) {
			reject(w, 403, "Local request required")
			return
		}
		read := r.Method == http.MethodGet || r.Method == http.MethodHead
		if !read && r.Header.Get("Origin") == "" {
			reject(w, 403, "Same-origin request required")
			return
		}
		path := r.URL.Path
		if path == "/healthz" && r.Method == http.MethodGet && r.TLS == nil {
			next.ServeHTTP(w, r)
			return
		}
		if read {
			switch path {
			case "/login", "/login.html":
				if m.session(r) != nil {
					http.Redirect(w, r, "/", http.StatusFound)
					return
				}
				clone := r.Clone(r.Context())
				clone.URL.Path = "/login.html"
				clone.URL.RawPath = ""
				assets.ServeHTTP(w, clone)
				return
			case "/login.css", "/login.js", "/favicon.svg":
				assets.ServeHTTP(w, r)
				return
			}
		}
		if path == "/auth/login" {
			if r.Method != http.MethodPost {
				reject(w, 405, "Method not allowed")
				return
			}
			m.login(w, r)
			return
		}
		s := m.session(r)
		if s == nil {
			if read && (path == "/" || path == "/index.html") {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			reject(w, 401, "Войдите в панель")
			return
		}
		if path == "/auth/logout" {
			if r.Method != http.MethodPost {
				reject(w, 405, "Method not allowed")
				return
			}
			m.mu.Lock()
			m.revoke(r)
			m.mu.Unlock()
			m.setCookie(w, r, "", -1)
			respond(w, 200, map[string]bool{"ok": true})
			return
		}
		if path == "/auth/password" {
			if r.Method != http.MethodPost {
				reject(w, 405, "Method not allowed")
				return
			}
			m.change(w, r)
			return
		}
		if strings.HasPrefix(path, "/auth/") {
			reject(w, 404, "Not found")
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		stop := context.AfterFunc(s.ctx, cancel)
		defer func() { stop(); cancel() }()
		if s.ctx.Err() != nil {
			reject(w, 401, "Сессия истекла")
			return
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
