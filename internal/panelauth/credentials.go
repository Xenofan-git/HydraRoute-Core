package panelauth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const iterations = 600000

type credentials struct {
	User       string `json:"username"`
	Salt       []byte `json:"salt"`
	Hash       []byte `json:"hash"`
	Iterations int    `json:"iterations"`
}

func derive(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, iterations, 32)
}

func validUser(user string) bool {
	if len(user) < 1 || len(user) > 64 {
		return false
	}
	for _, c := range user {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func acceptable(password string) bool {
	return utf8.ValidString(password) && len(password) >= 12 && len(password) <= 1024 && !strings.ContainsAny(password, "\x00\r\n")
}

func newCredentials(user, password string) (credentials, error) {
	if !validUser(user) {
		return credentials{}, errors.New("username must be 1–64 ASCII letters, digits, dot, underscore or hyphen")
	}
	if !acceptable(password) {
		return credentials{}, errors.New("password must be 12–1024 bytes without line breaks")
	}
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return credentials{}, err
	}
	hash, err := derive(password, salt)
	return credentials{User: user, Salt: salt, Hash: hash, Iterations: iterations}, err
}

func (c credentials) matches(user, password string) bool {
	if len(password) > 1024 {
		return false
	}
	hash, err := derive(password, c.Salt)
	return err == nil && subtle.ConstantTimeCompare(hash, c.Hash) == 1 && user == c.User
}

func pathFor(state string) string { return filepath.Join(state, "auth", "credentials.json") }

func load(state string) (*credentials, error) {
	path := pathFor(state)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return nil, errors.New("credentials must be a private regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	var c credentials
	if err = d.Decode(&c); err != nil {
		return nil, err
	}
	var extra any
	if d.Decode(&extra) != io.EOF || len(c.Salt) != 32 || len(c.Hash) != 32 || c.Iterations != iterations || !validUser(c.User) {
		return nil, errors.New("invalid credentials file")
	}
	return &c, nil
}

// save replaces the private file atomically. The initial provisioning path
// uses an exclusive link, so a second invocation cannot replace an account.
func save(state string, c credentials, initial bool) error {
	path := pathFor(state)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("auth directory must be private")
	}
	f, err := os.CreateTemp(dir, "credentials-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(c); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if initial {
		err = os.Link(f.Name(), path)
	} else {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Provision initializes a new installation using a password supplied on stdin.
func Provision(state, user string, input io.Reader) error {
	if state == "" {
		return errors.New("state directory required")
	}
	b, err := io.ReadAll(io.LimitReader(input, 1026))
	if err != nil {
		return err
	}
	if len(b) > 1025 {
		return errors.New("password too long")
	}
	password := strings.TrimSuffix(string(b), "\n")
	password = strings.TrimSuffix(password, "\r")
	c, err := newCredentials(user, password)
	if err != nil {
		return err
	}
	if err = save(state, c, true); err != nil {
		return fmt.Errorf("initialize credentials: %w", err)
	}
	return nil
}
