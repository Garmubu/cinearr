package app

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"cinearr/internal/dlclient"
	"cinearr/internal/quality"
	"cinearr/internal/store"
	"cinearr/internal/tmdb"
)

// videoStart begins a Matroska file: what is read to recognise a video.
var videoStart = []byte("\x1A\x45\xDF\xA3\x8B\x42\x82\x88matroska")

// touch writes a small file: a video, or anything when the name is not that of
// a video.
func touch(t *testing.T, p string) {
	t.Helper()
	b := []byte("x")
	if quality.IsMediaExtension(filepath.Ext(p)) {
		b = videoStart
	}
	write(t, p, b)
}

func write(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// filesOf lists the files of a download that has a file or a folder of its own.
func filesOf(t *testing.T, content string) []string {
	t.Helper()
	files, err := (*App)(nil).downloadFiles(context.Background(), dlclient.Torrent{}, content)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// touchSize is touch for a file of size bytes, empty after its start.
func touchSize(t *testing.T, p string, size int64) {
	t.Helper()
	touch(t, p)
	if err := os.Truncate(p, size); err != nil {
		t.Fatal(err)
	}
}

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

// downloadedAtOnce is a qBittorrent where the torrent added is at once
// complete: hash, whose content is the file video.
func downloadedAtOnce(t *testing.T, hash, video string) *httptest.Server {
	const size = 1500000000
	var added atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/app/webapiVersion":
			_, _ = io.WriteString(w, "2.11.4")
		case "/api/v2/torrents/categories":
			_, _ = io.WriteString(w, "{}")
		case "/api/v2/torrents/files":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": filepath.Base(video), "size": size}})
		case "/api/v2/torrents/info":
			list := []map[string]any{}
			if added.Load() {
				list = append(list, map[string]any{"hash": strings.ToLower(hash), "state": "stalledUP", "progress": 1, "size": size, "content_path": video, "save_path": filepath.Dir(video)})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/api/v2/torrents/add":
			added.Store(true)
			_, _ = io.WriteString(w, "Ok.")
		default:
			_, _ = io.WriteString(w, "Ok.")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}
