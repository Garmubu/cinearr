package auth

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() { Iterations = 1000 }

// RFC 7914 §11 and the usual PBKDF2-HMAC-SHA256 vectors.
func TestPBKDF2(t *testing.T) {
	cases := []struct {
		iter int
		want string
	}{
		{1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
		{4096, "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"},
	}
	for _, c := range cases {
		if got := hex.EncodeToString(pbkdf2([]byte("password"), []byte("salt"), c.iter, 32)); got != c.want {
			t.Errorf("%d iterations: %s", c.iter, got)
		}
	}
	h := Hash("secret password")
	if !strings.HasPrefix(h, "pbkdf2-sha256$1000$") || !Verify(h, "secret password") || Verify(h, "secret passwore") || Verify("bad", "x") {
		t.Fatal(h)
	}
	if a, b := Hash("x"), Hash("x"); a == b {
		t.Fatal("no salt")
	}
}

func TestAccount(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st := m.Public(); !st.MustChange || !st.DefaultLogin {
		t.Fatalf("%+v", st)
	}
	if fi, err := os.Stat(filepath.Join(dir, File)); err != nil || fi.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatal(fi, err)
	}
	if _, _, err := m.Login("admin", "wrong", "10.0.0.1", false); err == nil {
		t.Fatal("wrong password accepted")
	}
	token, length, err := m.Login(" admin ", "admin", "10.0.0.1", true)
	if err != nil || length != LongSession || !m.Check(token) || m.Check("other") || m.Check("") {
		t.Fatal(err, length)
	}

	// the forced change: the rules of the new password
	for _, pw := range []string{"short", "ADMIN", "jean-dupont"} {
		if err := m.Change("", "jean-dupont", pw, token); err == nil {
			t.Errorf("%q accepted", pw)
		}
	}
	other, _, _ := m.Login("admin", "admin", "10.0.0.2", false)
	if err := m.Change("", "jean", "a long passphrase", token); err != nil {
		t.Fatal(err)
	}
	if m.MustChange() || m.Public().DefaultLogin || !m.Check(token) || m.Check(other) {
		t.Fatal("after the change: the session that changed stays, the others end")
	}
	// afterwards the current password is asked
	if err := m.Change("wrong", "jean", "another passphrase", token); err == nil {
		t.Fatal("changed without the current password")
	}
	if err := m.Change("a long passphrase", "jean", "another passphrase", token); err != nil {
		t.Fatal(err)
	}

	// the state is kept
	m2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !m2.Check(token) || m2.MustChange() {
		t.Fatal("state not kept")
	}
	if _, _, err := m2.Login("jean", "another passphrase", "10.0.0.3", false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, File))
	if strings.Contains(string(b), token) || strings.Contains(string(b), "passphrase") {
		t.Fatal("secret written in clear")
	}
	if err := m2.Logout(token); err != nil || m2.Check(token) {
		t.Fatal("logout", err)
	}

	// -reset-password
	if err := Reset(dir); err != nil {
		t.Fatal(err)
	}
	m3, _ := Open(dir)
	if !m3.MustChange() || !m3.Public().DefaultLogin {
		t.Fatal("reset")
	}
	if _, _, err := m3.Login("admin", "admin", "10.0.0.1", false); err != nil {
		t.Fatal(err)
	}
}

func TestSessionsExpire(t *testing.T) {
	m, _ := Open(t.TempDir())
	now := time.Now()
	m.now = func() time.Time { return now }
	token, length, _ := m.Login("admin", "admin", "a", false)
	if length != ShortSession {
		t.Fatal(length)
	}
	now = now.Add(ShortSession + time.Minute)
	if m.Check(token) {
		t.Fatal("expired session accepted")
	}
}

func TestFailedLogins(t *testing.T) {
	m, _ := Open(t.TempDir())
	now := time.Now()
	m.now = func() time.Time { return now }
	for i := 0; i < MaxFailures; i++ {
		if _, _, err := m.Login("admin", "x", "192.0.2.1", false); err == nil || errors.Is(err, ErrTooManyFailures) {
			t.Fatal(i, err)
		}
	}
	// refused, even with the right password; another address is not
	if _, _, err := m.Login("admin", "admin", "192.0.2.1", false); !errors.Is(err, ErrTooManyFailures) {
		t.Fatal(err)
	}
	if _, _, err := m.Login("admin", "admin", "192.0.2.2", false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(FailureWindow + time.Second)
	if _, _, err := m.Login("admin", "admin", "192.0.2.1", false); err != nil {
		t.Fatal("still refused after the window", err)
	}
}

func TestAPIKey(t *testing.T) {
	m, _ := Open(t.TempDir())
	if m.CheckAPIKey("") || m.CheckAPIKey("x") {
		t.Fatal("no key set")
	}
	key, err := m.NewAPIKey()
	if err != nil || len(key) != 64 || !m.CheckAPIKey(key) || m.CheckAPIKey(key[:63]) {
		t.Fatal(key, err)
	}
	if _, k := m.Account(); k != key {
		t.Fatal(k)
	}
	if err := m.RemoveAPIKey(); err != nil || m.CheckAPIKey(key) {
		t.Fatal("key still valid")
	}
}
