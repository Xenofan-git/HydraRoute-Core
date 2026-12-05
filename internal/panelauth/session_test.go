package panelauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const oldPassword = "test-password-initial-927"
const newPassword = "test-password-changed-389"
const user = "test-admin"

func testHandler(m *Manager) http.Handler {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("private")) })
	assets := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("public login asset")) })
	return m.Wrap(next, assets, func(r *http.Request) bool {
		return r.Host == "127.0.0.1:17890" && (r.Header.Get("Origin") == "" || r.Header.Get("Origin") == "http://127.0.0.1:17890") && r.Header.Get("Sec-Fetch-Site") != "cross-site"
	})
}

func request(h http.Handler, method, path, origin string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	var input string
	if body != nil {
		b, _ := json.Marshal(body)
		input = string(b)
	}
	r := httptest.NewRequest(method, "http://127.0.0.1:17890"+path, strings.NewReader(input))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const origin = "http://127.0.0.1:17890"

func login(t *testing.T, h http.Handler, password string) *http.Cookie {
	t.Helper()
	w := request(h, "POST", "/auth/login", origin, map[string]string{"username": user, "password": password}, nil)
	if w.Code != 200 {
		t.Fatalf("login=%d %s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/" || cookies[0].MaxAge != 28800 {
		t.Fatalf("invalid cookie metadata")
	}
	return cookies[0]
}

func want(t *testing.T, h http.Handler, method, path, o string, body any, c *http.Cookie, code int) *httptest.ResponseRecorder {
	t.Helper()
	w := request(h, method, path, o, body, c)
	if w.Code != code {
		t.Fatalf("%s %s: got %d want %d", method, path, w.Code, code)
	}
	return w
}

func TestUnconfiguredFailsClosed(t *testing.T) {
	m, err := New(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(m)
	w := want(t, h, "GET", "/", "", nil, nil, 302)
	if w.Header().Get("Location") != "/login" {
		t.Fatal("missing redirect")
	}
	for _, p := range []string{"/v1/runtime", "/v1/events/stream", "/app.js", "/auth/check", "/../v1/runtime"} {
		want(t, h, "GET", p, "", nil, nil, 401)
	}
	want(t, h, "GET", "/healthz", "", nil, nil, 200)
	want(t, h, "GET", "/login", "", nil, nil, 200)
	want(t, h, "POST", "/auth/login", origin, map[string]string{"username": user, "password": oldPassword}, nil, 503)
}

func TestLifecycleAndPasswordPersistence(t *testing.T) {
	dir := t.TempDir()
	if err := Provision(dir, user, strings.NewReader(oldPassword+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := Provision(dir, user, strings.NewReader(newPassword)); err == nil {
		t.Fatal("provision overwrote credentials")
	}
	b, err := os.ReadFile(pathFor(dir))
	if err != nil || strings.Contains(string(b), oldPassword) {
		t.Fatal("credential storage")
	}
	info, _ := os.Stat(pathFor(dir))
	if info.Mode().Perm() != 0600 {
		t.Fatal("credential permissions")
	}
	m, err := New(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(m)
	payload := map[string]string{"username": user, "password": oldPassword}
	want(t, h, "POST", "/auth/login", "http://other.example", payload, nil, 403)
	want(t, h, "POST", "/auth/login", "", payload, nil, 403)
	want(t, h, "POST", "/auth/login", origin, map[string]string{"username": user, "password": "wrong"}, nil, 401)
	first := login(t, h, oldPassword)
	if !first.Secure {
		t.Fatal("Secure cookie not set")
	}
	second := login(t, h, oldPassword)
	want(t, h, "GET", "/v1/runtime", "", nil, first, 200)
	want(t, h, "POST", "/v1/runtime", "", map[string]string{}, first, 403)
	want(t, h, "POST", "/v1/runtime", origin, map[string]string{}, first, 200)
	want(t, h, "POST", "/auth/logout", origin, map[string]string{}, first, 200)
	want(t, h, "GET", "/v1/runtime", "", nil, first, 401)
	want(t, h, "GET", "/v1/runtime", "", nil, second, 200)
	want(t, h, "POST", "/auth/password", origin, map[string]string{"current_password": "wrong", "new_password": newPassword}, second, 403)
	want(t, h, "POST", "/auth/password", origin, map[string]string{"current_password": oldPassword, "new_password": newPassword}, second, 200)
	want(t, h, "GET", "/v1/runtime", "", nil, second, 401)
	want(t, h, "POST", "/auth/login", origin, payload, nil, 401)
	third := login(t, h, newPassword)
	want(t, h, "GET", "/v1/runtime", "", nil, third, 200)
	m2, err := New(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	h2 := testHandler(m2)
	want(t, h2, "GET", "/v1/runtime", "", nil, third, 401)
	fourth := login(t, h2, newPassword)
	m2.mu.Lock()
	for _, s := range m2.sessions {
		s.expires = time.Now().Add(-time.Second)
	}
	m2.mu.Unlock()
	want(t, h2, "GET", "/v1/runtime", "", nil, fourth, 401)
}

func TestRateLimit(t *testing.T) {
	dir := t.TempDir()
	if err := Provision(dir, user, strings.NewReader(oldPassword)); err != nil {
		t.Fatal(err)
	}
	m, err := New(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(m)
	for i := 0; i < 5; i++ {
		want(t, h, "POST", "/auth/login", origin, map[string]string{"username": user, "password": "wrong"}, nil, 401)
	}
	want(t, h, "POST", "/auth/login", origin, map[string]string{"username": user, "password": oldPassword}, nil, 429)
}

func TestInvalidCredentialFileRejected(t *testing.T) {
	dir := t.TempDir()
	if err := Provision(dir, user, strings.NewReader(oldPassword)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pathFor(dir), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir, false); err == nil {
		t.Fatal("public credentials accepted")
	}
}
