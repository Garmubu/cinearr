package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"cinearr/internal/app"
	"cinearr/internal/auth"
	"cinearr/internal/model"
	"cinearr/internal/store"
)

func init() { auth.Iterations = 1000 }

type authClient struct {
	t    *testing.T
	base string
	c    *http.Client
}

func (a *authClient) do(method, path, body string, hdr map[string]string) (*http.Response, string) {
	a.t.Helper()
	req, _ := http.NewRequest(method, a.base+path, strings.NewReader(body))
	if method != http.MethodGet {
		req.Header.Set("X-Cinearr", "1")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func newServer(t *testing.T, serverMode bool) (*httptest.Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(st, log.New(io.Discard, "", 0))
	t.Cleanup(a.Close) // before its folder is removed
	s := &Server{App: a, ServerMode: serverMode, AllowAnyHost: serverMode,
		UI: fstest.MapFS{"login.html": {Data: []byte("<html>login</html>")}, "index.html": {Data: []byte("<html>app</html>")}}}
	if serverMode {
		if s.Auth, err = auth.Open(dir); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, st
}

func client(t *testing.T, srv *httptest.Server) *authClient {
	jar, _ := cookiejar.New(nil)
	return &authClient{t: t, base: srv.URL, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// The desktop application asks for nothing.
func TestDesktopWithoutLogin(t *testing.T) {
	srv, _ := newServer(t, false)
	c := client(t, srv)
	for _, p := range []string{"/api/status", "/api/health", "/"} {
		if resp, body := c.do("GET", p, "", nil); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
	var st map[string]any
	_, body := c.do("GET", "/api/status", "", nil)
	_ = json.Unmarshal([]byte(body), &st)
	if st["serverMode"] != false || st["canPlay"] != true || st["canInstallPlayers"] != true {
		t.Fatalf("%v", st)
	}
	if resp, _ := c.do("POST", "/api/auth/login", `{}`, nil); resp.StatusCode == http.StatusOK {
		t.Fatal("login route in desktop mode")
	}
}

func TestServerModeLogin(t *testing.T) {
	srv, _ := newServer(t, true)
	c := client(t, srv)

	// without a session: 401 for the API, the login page for the interface
	if resp, _ := c.do("GET", "/api/status", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := c.do("GET", "/", "", nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/login" {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, p := range []string{"/login", "/api/health", "/api/auth/state", "/api/i18n/fr"} {
		if resp, body := c.do("GET", p, "", nil); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
	if _, body := c.do("GET", "/api/auth/state", "", nil); !strings.Contains(body, `"defaultLogin":true`) || !strings.Contains(body, `"signedIn":false`) {
		t.Fatal(body)
	}

	// the login: the X-Cinearr header, the credentials, the cookie
	req, _ := http.NewRequest("POST", srv.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin"}`))
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusForbidden {
		t.Fatal("login without X-Cinearr", resp.StatusCode)
	}
	if resp, _ := c.do("POST", "/api/auth/login", `{"username":"admin","password":"nope"}`, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal(resp.StatusCode)
	}
	resp, body := c.do("POST", "/api/auth/login", `{"username":"admin","password":"admin","remember":true}`, map[string]string{"X-Forwarded-Proto": "https"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"mustChange":true`) {
		t.Fatal(resp.StatusCode, body)
	}
	cookie := resp.Cookies()[0]
	if cookie.Name != SessionCookie || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || !cookie.Secure || cookie.MaxAge != int(auth.LongSession.Seconds()) {
		t.Fatalf("%+v", cookie)
	}
	// the jar keeps a Secure cookie for https only: a plain session for the rest
	resp, _ = c.do("POST", "/api/auth/login", `{"username":"admin","password":"admin"}`, nil)
	if ck := resp.Cookies()[0]; ck.Secure || ck.MaxAge != 0 {
		t.Fatalf("%+v", ck)
	}

	// the forced change of the password: everything else is refused
	if resp, _ := c.do("GET", "/api/status", "", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatal("status before the change", resp.StatusCode)
	}
	if resp, body := c.do("POST", "/api/auth/password", `{"username":"admin","password":"admin123"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode, body)
	}
	resp, body = c.do("GET", "/api/status", "", nil)
	var st map[string]any
	_ = json.Unmarshal([]byte(body), &st)
	if resp.StatusCode != http.StatusOK || st["serverMode"] != true || st["canPlay"] != false || st["mustChangePassword"] != false {
		t.Fatal(resp.StatusCode, body)
	}
	if resp, _ := c.do("GET", "/", "", nil); resp.StatusCode != http.StatusOK {
		t.Fatal("interface after the login", resp.StatusCode)
	}
	// nothing runs on the server
	for _, p := range []string{"/api/movies/27205/play", "/api/fs/pick", "/api/players/vlc/install"} {
		if resp, body := c.do("POST", p, "", nil); resp.StatusCode == http.StatusOK || strings.Contains(body, "ok") {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}

	// the API key
	_, body = c.do("POST", "/api/auth/apikey", "", nil)
	var k struct{ APIKey string }
	_ = json.Unmarshal([]byte(body), &k)
	script := client(t, srv)
	if resp, _ := script.do("GET", "/api/status", "", map[string]string{"X-Api-Key": k.APIKey}); resp.StatusCode != http.StatusOK {
		t.Fatal("API key refused", resp.StatusCode)
	}
	if resp, _ := script.do("GET", "/api/status", "", map[string]string{"X-Api-Key": "wrong"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("wrong API key accepted", resp.StatusCode)
	}

	// sign out
	if resp, _ := c.do("POST", "/api/auth/logout", "", nil); resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := c.do("GET", "/api/status", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("session kept after the sign-out", resp.StatusCode)
	}
}

func TestServerModeFailedLogins(t *testing.T) {
	srv, _ := newServer(t, true)
	c := client(t, srv)
	for i := 0; i < auth.MaxFailures; i++ {
		c.do("POST", "/api/auth/login", `{"username":"admin","password":"x"}`, nil)
	}
	if resp, body := c.do("POST", "/api/auth/login", `{"username":"admin","password":"admin"}`, nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatal(resp.StatusCode, body)
	}
}

// The video of a film is sent with byte ranges.
func TestMediaFile(t *testing.T) {
	srv, st := newServer(t, false)
	path := filepath.Join(t.TempDir(), "Inception (2010).mkv")
	if err := os.WriteFile(path, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception", File: &model.MovieFile{Path: path, Size: 10}})
	c := client(t, srv)
	resp, body := c.do("GET", "/api/movies/27205/file", "", map[string]string{"Range": "bytes=2-5"})
	if resp.StatusCode != http.StatusPartialContent || body != "2345" || !strings.Contains(resp.Header.Get("Content-Disposition"), "Inception%20%282010%29.mkv") {
		t.Fatal(resp.StatusCode, body, resp.Header)
	}
	if resp, _ := c.do("GET", "/api/movies/1/file", "", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatal(resp.StatusCode)
	}
}
