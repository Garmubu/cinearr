package api

import (
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/auth"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
)

// Server mode: when Cinearr listens on the network (or CINEARR_SERVER=1,
// in Docker), every page and route asks for a session opened on the login
// page, or for the API key. The desktop application is not concerned.

// SessionCookie is the name of the session cookie.
const SessionCookie = "cinearr_session"

// publicPaths are reachable without a session in server mode: the login
// page and what it loads, the translations, the state of the account, the
// login itself and the health check.
var publicPaths = map[string]bool{
	"/login": true, "/app.css": true, "/icon.svg": true, "/js/login.js": true,
	"/api/auth/state": true, "/api/auth/login": true, "/api/health": true, "/api/ping": true,
}

// mustChangePaths stay reachable while the default password has not been
// replaced; every other route answers 403.
var mustChangePaths = map[string]bool{"/api/auth/password": true, "/api/auth/logout": true}

// authorize lets a request through in server mode, or answers it: 401 for
// the API and a redirection to the login page for the interface without a
// session, 403 while the password must be changed.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if publicPaths[p] || strings.HasPrefix(p, "/api/i18n/") {
		return true
	}
	api := strings.HasPrefix(p, "/api/")
	if key := r.Header.Get("X-Api-Key"); key != "" && s.Auth.CheckAPIKey(key) {
		return true
	}
	if !s.Auth.Check(sessionToken(r)) {
		if api {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("sign in to Cinearr")})
		} else {
			http.Redirect(w, r, "/login", http.StatusFound)
		}
		return false
	}
	if s.Auth.MustChange() && !mustChangePaths[p] {
		if api {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("change the password first")})
		} else {
			http.Redirect(w, r, "/login", http.StatusFound)
		}
		return false
	}
	return true
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(SessionCookie); err == nil {
		return c.Value
	}
	return ""
}

// secure reports whether the browser reached Cinearr over HTTPS (directly
// or through a reverse proxy).
func secure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func setSession(w http.ResponseWriter, r *http.Request, token string, maxAge time.Duration) {
	c := &http.Cookie{Name: SessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secure(r)}
	switch {
	case token == "":
		c.MaxAge = -1
	case maxAge > 0:
		c.MaxAge = int(maxAge / time.Second)
	}
	http.SetCookie(w, c)
}

// clientAddr is the address the request comes from (the reverse proxy
// itself when there is one: X-Forwarded-For can be forged).
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// authRoutes adds the login page, the routes of the account and the health
// check.
func (s *Server) authRoutes(h handle, mux *http.ServeMux) {
	h("GET /api/health", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]string{"status": "ok"}, nil
	})
	if !s.ServerMode {
		return
	}
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if s.UI == nil {
			http.NotFound(w, r)
			return
		}
		page, err := fs.ReadFile(s.UI, "login.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(page)
	})
	h("GET /api/auth/state", func(w http.ResponseWriter, r *http.Request) (any, error) {
		st := s.Auth.Public()
		out := map[string]any{"serverMode": true, "mustChange": st.MustChange, "defaultLogin": st.DefaultLogin,
			"uiLanguage": s.App.Store.Settings().UILanguage, "signedIn": false}
		if s.Auth.Check(sessionToken(r)) {
			account, key := s.Auth.Account()
			out["signedIn"], out["username"], out["apiKey"] = true, account.Username, key
		}
		return out, nil
	})
	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Remember bool   `json:"remember"`
		}
		if err := readJSON(r, &v); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		addr := clientAddr(r)
		token, length, err := s.Auth.Login(v.Username, v.Password, addr, v.Remember)
		switch {
		case errors.Is(err, auth.ErrTooManyFailures):
			diag.Printf("[auth] login refused from %s: too many failures", addr)
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": i18n.Tf("too many failed logins: try again in %d minutes", int(auth.FailureWindow/time.Minute))})
			return
		case err != nil:
			diag.Printf("[auth] failed login from %s", addr)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		if !v.Remember {
			length = 0 // a cookie of the browser session
		}
		setSession(w, r, token, length)
		diag.Printf("[auth] signed in from %s", addr)
		writeJSON(w, http.StatusOK, map[string]bool{"mustChange": s.Auth.MustChange()})
	})
	h("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) (any, error) {
		err := s.Auth.Logout(sessionToken(r))
		setSession(w, r, "", 0)
		return nil, err
	})
	h("POST /api/auth/password", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var v struct {
			Current  string `json:"current"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := readJSON(r, &v); err != nil {
			return nil, err
		}
		if err := s.Auth.Change(v.Current, v.Username, v.Password, sessionToken(r)); err != nil {
			return nil, err
		}
		diag.Printf("[auth] credentials changed from %s", clientAddr(r))
		return nil, nil
	})
	h("POST /api/auth/apikey", func(w http.ResponseWriter, r *http.Request) (any, error) {
		key, err := s.Auth.NewAPIKey()
		return map[string]string{"apiKey": key}, err
	})
	h("DELETE /api/auth/apikey", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.Auth.RemoveAPIKey()
	})
}

// errServerMode refuses what needs the computer of the user (a player, a
// native dialog) when Cinearr runs as a server.
func errServerMode() error {
	return i18n.New("not available when Cinearr runs as a server")
}

// serveFile sends the video of a film or an episode, with byte ranges (a
// download can resume, a player can seek).
func (s *Server) serveFile(ref func(id int, r *http.Request) app.Ref) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		path, err := s.App.MediaFile(ref(id, r))
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		f, err := os.Open(path)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": i18n.T("file not found")})
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || fi.IsDir() {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": i18n.T("file not found")})
			return
		}
		name := filepath.Base(path)
		w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''`+urlPathEscape(name))
		http.ServeContent(w, r, name, fi.ModTime(), f)
	}
}

// urlPathEscape encodes a file name for Content-Disposition (RFC 5987).
func urlPathEscape(s string) string {
	const unreserved = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	var b strings.Builder
	for _, c := range []byte(s) {
		if strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(hex2(c)))
		}
	}
	return b.String()
}

func hex2(c byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[c>>4], digits[c&15]})
}
