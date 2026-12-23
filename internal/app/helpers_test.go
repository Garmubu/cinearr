package app

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"cinearr/internal/store"
	"cinearr/internal/tmdb"
)

// testApp is an App on an empty data folder.
func testApp(t *testing.T) *App {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	return New(st, log.New(io.Discard, "", 0))
}

// useTMDB sends the requests to TMDB to srv until the end of the test, which
// closes it.
func useTMDB(t *testing.T, srv *httptest.Server) {
	old := tmdb.APIBase
	tmdb.APIBase = srv.URL
	t.Cleanup(func() { tmdb.APIBase = old; srv.Close() })
}

// fakeQBittorrent answers torrents to the list of the torrents, and files to
// that of the files (JSON). The test may close it.
func fakeQBittorrent(t *testing.T, torrents, files string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := map[string]string{"/api/v2/auth/login": "Ok.", "/api/v2/app/webapiVersion": "2.11.4",
			"/api/v2/torrents/info": torrents, "/api/v2/torrents/files": files}[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return srv
}
