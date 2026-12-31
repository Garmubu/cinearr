// Package api exposes the application to the embedded interface over a
// local HTTP JSON API.
package api

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/auth"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/player"
	"cinearr/internal/subtitles"
	"cinearr/internal/tmdb"
	"cinearr/internal/update"
)

// pollingPaths are called every few seconds by the interface: not logged
// in debug mode to keep the log readable.
var pollingPaths = map[string]bool{"/api/status": true, "/api/movies": true, "/api/series": true, "/api/logs": true, "/api/ping": true}

// Version is set at build time (-ldflags "-X cinearr/internal/api.Version=...").
var Version = "dev"

// Server serves the API and the interface.
type Server struct {
	App          *app.App
	UI           fs.FS
	Quit         func()
	AllowAnyHost bool
	ForceDebug   bool // -debug on the command line
	// ServerMode: Cinearr listens on the network or runs in Docker; every
	// request needs a session (Auth) and nothing runs on the computer of
	// the user (no player, no native dialog).
	ServerMode bool
	Auth       *auth.Manager
	// Docker: updates come with a new image (CINEARR_SERVER=1).
	Docker   bool
	lastSeen atomic.Int64
	notice   notice // the update notice (update.go)
}

// LastSeen is the time of the last API call made by the interface.
func (s *Server) LastSeen() time.Time {
	v := s.lastSeen.Load()
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, v)
}

// handle adds a route whose handler returns a value sent as JSON, or an
// error shown to the user.
type handle func(pattern string, fn func(w http.ResponseWriter, r *http.Request) (any, error))

// Handler returns the HTTP handler. The routes of each part of the
// interface are in their own file (settings.go, discover.go, people.go, movies.go,
// series.go, media.go, indexers.go, lists.go, recycle.go, diagnostic.go).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	h := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			defer func() {
				if rec := recover(); rec != nil {
					diag.ReportPanic(r.Method+" "+r.URL.Path, rec)
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("internal error (details in the log, Activity › Log)")})
				}
			}()
			v, err := fn(w, r)
			if err != nil {
				diag.Printf("[api] %s %s: %s (%s)", r.Method, r.URL.Path, diag.RedactText(diag.Detail(err)), time.Since(start).Round(time.Millisecond))
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			if !pollingPaths[r.URL.Path] {
				diag.Debugf("[api] %s %s (%s)", r.Method, diag.RedactURL(r.URL.RequestURI()), time.Since(start).Round(time.Millisecond))
			}
			if v == nil {
				v = map[string]bool{"ok": true}
			}
			writeJSON(w, http.StatusOK, v)
		})
	}

	h("GET /api/ping", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]string{"app": "cinearr", "version": Version}, nil
	})
	h("GET /api/status", s.status)
	h("GET /api/update", s.checkUpdate)
	h("GET /api/update/notice", s.updateNotice)
	h("POST /api/update", s.runUpdate)
	h("GET /api/update/target", s.updateTarget)
	h("POST /api/update/channel", s.changeChannel)
	h("POST /api/quit", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if s.Quit != nil {
			go func() { time.Sleep(300 * time.Millisecond); s.Quit() }()
		}
		return nil, nil
	})

	s.authRoutes(h, mux)
	s.diagnosticRoutes(h, mux)
	s.settingsRoutes(h)
	s.discoverRoutes(h, mux)
	s.peopleRoutes(h)
	s.movieRoutes(h)
	s.seriesRoutes(h)
	s.libraryRoutes(h)
	s.indexerRoutes(h)
	s.listRoutes(h)
	s.recycleRoutes(h)
	s.torrentRoutes(h)
	s.crossSeedRoutes(h)
	s.castRoutes(h)
	s.searchRoutes(mux)
	mux.HandleFunc("GET /api/movies/{id}/file", s.serveFile(func(id int, r *http.Request) app.Ref { return app.MovieRef(id) }))
	mux.HandleFunc("GET /api/series/{id}/file", s.serveFile(func(id int, r *http.Request) app.Ref {
		season, episode := episodeArgs(r)
		return app.EpisodeRef(id, season, episode)
	}))

	// activity
	h("GET /api/history", func(w http.ResponseWriter, r *http.Request) (any, error) { return s.App.Store.History(), nil })
	h("GET /api/blocklist", func(w http.ResponseWriter, r *http.Request) (any, error) { return s.App.Store.Blocklist(), nil })
	h("DELETE /api/blocklist/{i}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, err := strconv.Atoi(r.PathValue("i"))
		if err != nil {
			return nil, err
		}
		return nil, s.App.Store.RemoveBlocklist(i)
	})

	if s.UI != nil {
		files := http.FileServerFS(s.UI)
		mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			files.ServeHTTP(w, r)
		}))
	}
	return s.guard(mux)
}

// guard rejects requests from other sites (DNS rebinding and CSRF): the
// Host must be local and state-changing calls must carry X-Cinearr.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.AllowAnyHost {
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				host = r.Host
			}
			if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "[::1]" {
				http.Error(w, "forbidden host", http.StatusForbidden)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Header.Get("X-Cinearr") != "1" {
			http.Error(w, "missing X-Cinearr header", http.StatusForbidden)
			return
		}
		if s.ServerMode && !s.authorize(w, r) {
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			s.lastSeen.Store(time.Now().UnixNano())
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https://image.tmdb.org data:; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-src https://www.youtube-nocookie.com")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func pathID(r *http.Request) (int, error) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		return 0, i18n.New("invalid identifier")
	}
	return id, nil
}

// readJSON reads the JSON body of a request into v (8 MB at most). A body
// that does not fit gives an error the interface can show.
func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(v); err != nil {
		return i18n.New("invalid request")
	}
	return nil
}

func (s *Server) withID(fn func(ctx context.Context, id int, r *http.Request) (any, error)) func(http.ResponseWriter, *http.Request) (any, error) {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return fn(r.Context(), id, r)
	}
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) (any, error) {
	st := s.App.Store.Settings()
	last, syncErr := s.App.SyncStatus()
	exe, perr := s.App.Player()
	family := ""
	if perr == nil {
		family = player.Family(exe)
	}
	_, crashAt := diag.CrashReport()
	var crash any
	if !crashAt.IsZero() {
		crash = crashAt
	}
	return map[string]any{
		"crash": crash, "debug": diag.Debug(),
		"version": Version, "setupDone": st.SetupDone, "dataDir": s.App.Store.Dir(), "os": runtime.GOOS,
		"busy": s.App.Busy(), "busySeries": s.App.BusySeries(), "scanning": s.App.LastScan().Running, "metadata": s.App.MetadataStatus(), "seriesPath": st.SeriesPath != "", "lastSync": last, "syncError": syncErr, "playerFound": perr == nil, "playerFamily": family, "client": dlclient.Name(st.Client.Kind),
		"indexers": len(st.Indexers), "tmdb": st.TMDBKey != "" || tmdb.BuiltinKey != "", "tmdbBuiltin": tmdb.BuiltinKey != "", "subtitleProviders": len(s.App.SubtitleProviders()),
		"openSubtitlesBuiltin": subtitles.BuiltinOpenSubtitlesKey != "", "subtitleProblem": app.SubtitleSetupProblem(st.Subtitles),
		"keyProblems": app.KeyProblems(st),
		"serverMode":  s.ServerMode, "authRequired": s.ServerMode, "mustChangePassword": s.ServerMode && s.Auth.MustChange(),
		"canPlay": !s.ServerMode, "canInstallPlayers": !s.ServerMode, "canSelfUpdate": !s.Docker,
		"canNotify": s.App.Notify != nil,
		"beta":      update.IsBeta(Version), "updateChannel": s.channel(),
		"castOn": st.Player.Cast, "cast": s.App.Cast(),
	}, nil
}
