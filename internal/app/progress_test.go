package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/store"
)

// appOn starts Cinearr on a data folder.
func appOn(t *testing.T, dir string) *App {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(st, log.New(io.Discard, "", 0))
}

// TestProgressInMemory: the progress of a film and of an episode is shown as it goes
// without writing the library, and Cinearr finds it again when it starts.
func TestProgressInMemory(t *testing.T) {
	film, episode := strings.Repeat("A", 40), strings.Repeat("B", 40)
	state, percent := "downloading", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/app/webapiVersion":
			_, _ = io.WriteString(w, "2.11.4")
		case "/api/v2/torrents/info":
			var list []map[string]any
			for _, h := range []string{film, episode} {
				list = append(list, map[string]any{"hash": strings.ToLower(h), "state": state, "progress": float64(percent) / 100, "size": 1500000000,
					"dlspeed": percent, "upspeed": percent, "uploaded": percent, "ratio": percent, "eta": 100 - percent, "num_seeds": percent, "num_leechs": percent})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/api/v2/torrents/files":
			_, _ = io.WriteString(w, `[{"name":"Video.mkv","size":1500000000}]`)
		default:
			_, _ = io.WriteString(w, "Ok.")
		}
	}))
	defer srv.Close()
	a := testApp(t)
	dir := a.Store.Dir()
	s := a.Store.Settings()
	s.SetupDone, s.Client = true, dlclient.Settings{Kind: dlclient.QBittorrent, URL: srv.URL}
	_ = a.Store.SaveSettings(s)
	_ = a.Store.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Status: model.StatusDownloading, Download: &model.Download{Hash: film}})
	_ = a.Store.PutSeries(model.Series{TmdbID: 2, Title: "Serie", Downloads: []model.SeriesDownload{{Download: model.Download{Hash: episode}, Episodes: []model.EpisodeKey{{Season: 1, Episode: 1}}}},
		Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Season: 1, Number: 1, Status: model.StatusDownloading, DownloadHash: episode}}}}})

	// shown is what the Downloads page says of both
	shown := func(a *App, when, state string, percent int) {
		t.Helper()
		rows := a.Downloads().Torrents
		if len(rows) != 2 {
			t.Fatalf("%s: %d downloads", when, len(rows))
		}
		for _, r := range rows {
			if r.State != state || r.Progress != float64(percent)/100 || r.Uploaded == nil || *r.Uploaded != int64(percent) {
				t.Errorf("%s: %s, %v %%, want %s, %d %%", when, r.State, r.Progress*100, state, percent)
			}
		}
	}
	poll := func(a *App, at int) {
		percent = at
		a.syncDownloads(context.Background())
	}
	files := func() string {
		films, _ := os.ReadFile(filepath.Join(dir, "library.json"))
		series, _ := os.ReadFile(filepath.Join(dir, "series.json"))
		return string(films) + string(series)
	}

	poll(a, 10) // it starts: written
	before := files()
	for at := 11; at <= 20; at++ {
		poll(a, at)
		shown(a, "as it goes", "downloading", at)
	}
	if files() != before {
		t.Error("the library was written for the progress")
	}

	a = appOn(t, dir) // without closing the one before: a sudden stop
	shown(a, "after a sudden stop", "downloading", 10)
	poll(a, 21)
	shown(a, "then", "downloading", 21)

	a.Close()
	a = appOn(t, dir)
	shown(a, "closed and started again", "downloading", 21)
	poll(a, 30)
	shown(a, "then", "downloading", 30)

	state = "pausedDL"
	poll(a, 30)
	a.Close()
	a = appOn(t, dir)
	shown(a, "started again while it is paused", "paused", 30)
	poll(a, 30)
	shown(a, "then", "paused", 30)

	state = "downloading"
	poll(a, 40)
	poll(a, 45)
	a.Close()
	srv.Close() // the client is off
	a = appOn(t, dir)
	a.syncDownloads(context.Background())
	shown(a, "started again without the client", "downloading", 45)
	if h := a.Store.History(); len(h) != 0 {
		t.Errorf("history: %+v", h)
	}
	if m, _ := a.Store.Movie(1); m.Status != model.StatusDownloading || m.StatusMessage != "" {
		t.Errorf("film %q, %q", m.Status, m.StatusMessage)
	}
}

// TestScanWrites: the films that a scan finds are written together, and all of them are
// once it ends.
func TestScanWrites(t *testing.T) {
	a := testApp(t)
	library := filepath.Join(a.Store.Dir(), "library.json")
	versions := map[string]bool{} // of the library, seen while the scan runs
	useTMDB(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, err := os.ReadFile(library); err == nil {
			versions[string(b)] = true
		}
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Query().Get("query"), "Film "))
		if id == 0 {
			id, _ = strconv.Atoi(filepath.Base(r.URL.Path))
		}
		film := map[string]any{"id": id, "title": fmt.Sprint("Film ", id), "release_date": "2010-05-05"}
		if strings.HasPrefix(r.URL.Path, "/search/") {
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{film}})
			return
		}
		_ = json.NewEncoder(w).Encode(film)
	})))
	s := a.Store.Settings()
	s.SetupDone, s.TMDBKey, s.LibraryPath = true, "k", filepath.Join(t.TempDir(), "films")
	_ = a.Store.SaveSettings(s)
	for i := 1; i <= 40; i++ {
		touch(t, filepath.Join(s.LibraryPath, fmt.Sprintf("Film %d (2010)", i), "Film.mkv"))
	}
	if r := a.scanLibrary(context.Background()); len(r.Added) != 40 {
		t.Fatalf("%d films found: %v", len(r.Added), r.Errors)
	}
	if len(versions) > 2 { // one more would be ten seconds later
		t.Errorf("library written %d times during the scan", len(versions))
	}
	again := appOn(t, a.Store.Dir())
	if films, events := again.Store.Movies(), again.Store.History(); len(films) != 40 || len(events) != 40 {
		t.Errorf("read again: %d films, %d events", len(films), len(events))
	}
}

// TestMoveLibrary: the paths follow the folder, on the disk too, and those of another
// folder stay.
func TestMoveLibrary(t *testing.T) {
	a := testApp(t)
	old, now, other := filepath.FromSlash("/old"), filepath.FromSlash("/new"), filepath.FromSlash("/other/B/B.mkv")
	file := func(name string) (*model.MovieFile, []model.SubtitleFile) {
		p := filepath.Join(old, name, name)
		return &model.MovieFile{Path: p + ".mkv"}, []model.SubtitleFile{{Path: p + ".fr.srt"}}
	}
	f, subs := file("A")
	_ = a.Store.PutMovie(model.Movie{TmdbID: 1, File: f, Subtitles: subs})
	_ = a.Store.PutMovie(model.Movie{TmdbID: 2, File: &model.MovieFile{Path: other}})
	_ = a.Store.PutMovie(model.Movie{TmdbID: 3})
	one, oneSubs := file("One")
	two, twoSubs := file("Two")
	_ = a.Store.PutSeries(model.Series{TmdbID: 4, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, File: one, Subtitles: oneSubs}, {Season: 1, Number: 2, File: two, Subtitles: twoSubs}, {Season: 1, Number: 3}}}}})
	if films, episodes := a.MoveLibrary(old, now, false), a.MoveLibrary(old, now, true); films != 1 || episodes != 2 {
		t.Errorf("%d films and %d episodes moved", films, episodes)
	}
	st := appOn(t, a.Store.Dir()).Store
	m, _ := st.Movie(1)
	n, _ := st.Movie(2)
	x, _ := st.Series(4)
	e := x.Episode(1, 2)
	for got, want := range map[string]string{m.File.Path: "/new/A/A.mkv", m.Subtitles[0].Path: "/new/A/A.fr.srt", n.File.Path: "/other/B/B.mkv",
		e.File.Path: "/new/Two/Two.mkv", e.Subtitles[0].Path: "/new/Two/Two.fr.srt"} {
		if got != filepath.FromSlash(want) {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
