// Package auth protects Cinearr when it runs as a server (in Docker, or
// listening on the network): one account with a user name and a password,
// sessions kept in a cookie, an optional API key for scripts, and a limit
// on failed logins. The desktop application does not use it.
//
// The state is kept in auth.json in the data folder (mode 0600): the
// password as a PBKDF2-SHA256 hash, the sessions as SHA-256 hashes of
// their tokens, never the tokens themselves.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/safefile"
)

// File is the name of the state file in the data folder.
const File = "auth.json"

// The account at the first start, shown on the login page until the
// password is changed.
const (
	DefaultUser     = "admin"
	DefaultPassword = "admin"
)

// MinPasswordLength is the least length of a new password.
const MinPasswordLength = 8

// Session lengths: a browser session, or "stay signed in".
const (
	ShortSession = 24 * time.Hour
	LongSession  = 30 * 24 * time.Hour
)

// Failed logins: after MaxFailures from one address within FailureWindow,
// that address is refused until the window has passed.
var (
	MaxFailures   = 5
	FailureWindow = 15 * time.Minute
)

// Iterations of PBKDF2 for new hashes (lowered in the tests).
var Iterations = 600000

// ErrTooManyFailures is returned while an address is refused.
var ErrTooManyFailures = errors.New("too many failed logins")

type session struct {
	Hash    string    `json:"hash"` // SHA-256 of the token
	Expires time.Time `json:"expires"`
}

type state struct {
	Username     string    `json:"username"`
	PasswordHash string    `json:"passwordHash"`
	MustChange   bool      `json:"mustChange"`
	APIKey       string    `json:"apiKey,omitempty"`
	Sessions     []session `json:"sessions,omitempty"`
}

// Manager holds the account, the sessions and the failed logins.
type Manager struct {
	// Recovered is set when the previous version of a damaged file was read.
	Recovered *safefile.Recovery

	file     *safefile.File
	mu       sync.Mutex
	st       state
	failures map[string][]time.Time
	now      func() time.Time
	// defaultLogin: admin / admin still works (checked once: hashing is slow)
	defaultLogin bool
}

// Open reads the state from the data folder, or creates the default
// account (admin / admin, to be changed at the first login) when there is none.
// An account that cannot be read, nor its previous version, is an error: it
// never becomes the default one.
func Open(dir string) (*Manager, error) {
	m := newManager(dir)
	r, err := m.file.Read(func(b []byte) error {
		var st state
		if err := json.Unmarshal(b, &st); err != nil {
			return err
		}
		if st.Username == "" || st.PasswordHash == "" {
			return errors.New("no account in it")
		}
		m.st = st
		return nil
	})
	switch {
	case errors.Is(err, os.ErrNotExist):
		m.st = defaultState()
		if err := m.save(); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, i18n.Errorf("the account (%s) could not be read: %w. Run Cinearr once with -reset-password to go back to admin / admin", File, err)
	}
	m.Recovered = r
	m.defaultLogin = m.st.Username == DefaultUser && Verify(m.st.PasswordHash, DefaultPassword)
	return m, nil
}

func defaultState() state {
	return state{Username: DefaultUser, PasswordHash: Hash(DefaultPassword), MustChange: true}
}

// Reset puts back the default account and ends every session
// (cinearr -reset-password).
func Reset(dir string) error {
	m := newManager(dir)
	m.st = defaultState()
	return m.saveBoth()
}

func newManager(dir string) *Manager {
	return &Manager{file: safefile.New(filepath.Join(dir, File)), failures: map[string][]time.Time{}, now: time.Now}
}

func (m *Manager) save() error { return m.write(m.file.Write) }

// saveBoth is save for a password or a key that changed: the previous version of
// the file must not bring back the old one.
func (m *Manager) saveBoth() error { return m.write(m.file.WriteBoth) }

func (m *Manager) write(write func([]byte) error) error {
	// the expired sessions go
	keep := m.st.Sessions[:0]
	for _, s := range m.st.Sessions {
		if s.Expires.After(m.now()) {
			keep = append(keep, s)
		}
	}
	m.st.Sessions = keep
	b, err := json.MarshalIndent(m.st, "", "  ")
	if err != nil {
		return err
	}
	return write(b)
}

// State is what the login page and the settings show.
type State struct {
	Username     string `json:"username"`
	MustChange   bool   `json:"mustChange"`
	DefaultLogin bool   `json:"defaultLogin"` // admin / admin still works
}

// Public returns the state shown before signing in.
func (m *Manager) Public() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return State{MustChange: m.st.MustChange, DefaultLogin: m.defaultLogin}
}

// Account returns the state shown to a signed-in user, with the API key.
func (m *Manager) Account() (State, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return State{Username: m.st.Username, MustChange: m.st.MustChange, DefaultLogin: m.defaultLogin}, m.st.APIKey
}

// Login checks the credentials sent from addr and opens a session. It
// returns the token of the cookie and the length of the session.
func (m *Manager) Login(user, password, addr string, remember bool) (string, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	recent := m.failures[addr][:0]
	for _, t := range m.failures[addr] {
		if now.Sub(t) < FailureWindow {
			recent = append(recent, t)
		}
	}
	m.failures[addr] = recent
	if len(recent) >= MaxFailures {
		return "", 0, ErrTooManyFailures
	}
	okUser := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(user)), []byte(m.st.Username)) == 1
	okPassword := Verify(m.st.PasswordHash, password) // always computed: same time for a wrong user
	if !okUser || !okPassword {
		m.failures[addr] = append(m.failures[addr], now)
		return "", 0, i18n.New("wrong user name or password")
	}
	delete(m.failures, addr)
	length := ShortSession
	if remember {
		length = LongSession
	}
	token := randomToken()
	m.st.Sessions = append(m.st.Sessions, session{Hash: tokenHash(token), Expires: now.Add(length)})
	return token, length, m.save()
}

// Check reports whether a session token is valid.
func (m *Manager) Check(token string) bool {
	if token == "" {
		return false
	}
	h := tokenHash(token)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for _, s := range m.st.Sessions {
		if subtle.ConstantTimeCompare([]byte(s.Hash), []byte(h)) == 1 && s.Expires.After(now) {
			return true
		}
	}
	return false
}

// CheckAPIKey reports whether key is the API key (none set: false).
func (m *Manager) CheckAPIKey(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st.APIKey != "" && key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(m.st.APIKey)) == 1
}

// MustChange reports whether the password must be changed before anything else.
func (m *Manager) MustChange() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st.MustChange
}

// Logout ends a session.
func (m *Manager) Logout(token string) error {
	h := tokenHash(token)
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := m.st.Sessions[:0]
	for _, s := range m.st.Sessions {
		if s.Hash != h {
			keep = append(keep, s)
		}
	}
	m.st.Sessions = keep
	return m.save()
}

// Change sets a new user name and password. The current password is
// checked unless the change is the forced one of the first login. The
// other sessions end; keep (the session making the change) stays open.
func (m *Manager) Change(current, user, password, keep string) error {
	user = strings.TrimSpace(user)
	if user == "" {
		return i18n.New("enter a user name")
	}
	if len([]rune(password)) < MinPasswordLength {
		return i18n.Errorf("the password must have at least %d characters", MinPasswordLength)
	}
	if strings.EqualFold(password, DefaultPassword) || password == user {
		return i18n.New("choose another password")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.st.MustChange && !Verify(m.st.PasswordHash, current) {
		return i18n.New("the current password is wrong")
	}
	m.st.Username, m.st.PasswordHash, m.st.MustChange = user, Hash(password), false
	m.defaultLogin = false
	kept := tokenHash(keep)
	sessions := m.st.Sessions[:0]
	for _, s := range m.st.Sessions {
		if keep != "" && s.Hash == kept {
			sessions = append(sessions, s)
		}
	}
	m.st.Sessions = sessions
	return m.saveBoth()
}

// NewAPIKey creates (or replaces) the API key and returns it.
func (m *Manager) NewAPIKey() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.APIKey = randomToken()
	return m.st.APIKey, m.saveBoth()
}

// RemoveAPIKey removes the API key.
func (m *Manager) RemoveAPIKey() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.APIKey = ""
	return m.saveBoth()
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Hash returns the PBKDF2-SHA256 hash of a password, with a random salt:
// "pbkdf2-sha256$<iterations>$<salt>$<key>" (base64 without padding).
func Hash(password string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	key := pbkdf2([]byte(password), salt, Iterations, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", Iterations, enc.EncodeToString(salt), enc.EncodeToString(key))
}

// Verify reports whether password matches a hash made by Hash.
func Verify(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10000000 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(pbkdf2([]byte(password), salt, iter, len(want)), want) == 1
}

// pbkdf2 derives a key with HMAC-SHA256 (RFC 8018).
func pbkdf2(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	buf := make([]byte, 4)
	u := make([]byte, hashLen)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0], buf[1], buf[2], buf[3] = byte(block>>24), byte(block>>16), byte(block>>8), byte(block)
		prf.Write(buf)
		u = prf.Sum(u[:0])
		t := make([]byte, hashLen)
		copy(t, u)
		for n := 1; n < iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for i := range t {
				t[i] ^= u[i]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}
