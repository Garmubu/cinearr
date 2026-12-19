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
	"testing"
	"time"

	"cinearr/internal/model"
	"cinearr/internal/store"
	"cinearr/internal/tmdb"
)

func fakeTMDB() *httptest.Server {
	films := []map[string]any{
		{"id": 27205, "title": "Inception", "original_title": "Inception", "release_date": "2010-07-15", "origin_country": []string{"US", "GB"}},
		{"id": 603, "title": "Matrix", "original_title": "The Matrix", "release_date": "1999-03-30", "production_countries": []map[string]string{{"iso_3166_1": "AU"}}},
		// two films of the same title, the most known first
		{"id": 74001, "title": "Ubu roi", "original_title": "Ubu roi", "release_date": "1974-01-01"},
		{"id": 65001, "title": "Ubu roi", "original_title": "Ubu roi", "release_date": "1965-01-01"},
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch {
		case r.URL.Path == "/search/movie":
			q := strings.ToLower(r.URL.Query().Get("query"))
			var out []map[string]any
			for _, f := range films {
				if strings.Contains(strings.ToLower(f["original_title"].(string)), q) || strings.Contains(strings.ToLower(f["title"].(string)), q) {
					out = append(out, f)
				}
			}
			enc.Encode(map[string]any{"results": out, "total_pages": 1})
		case strings.HasPrefix(r.URL.Path, "/movie/"):
			for _, f := range films {
				if r.URL.Path == "/movie/"+itoa(f["id"].(int)) {
					enc.Encode(f)
					return
				}
			}
			http.NotFound(w, r)
		case r.URL.Path == "/search/tv":
			enc.Encode(map[string]any{"results": []map[string]any{{"id": 1920, "name": "Twin Peaks", "original_name": "Twin Peaks", "first_air_date": "1990-04-08"}}, "total_pages": 1})
		case r.URL.Path == "/tv/1920":
			enc.Encode(map[string]any{"id": 1920, "name": "Twin Peaks", "original_name": "Twin Peaks", "first_air_date": "1990-04-08",
				"origin_country": []string{"US"}, "seasons": []map[string]any{{"season_number": 2, "episode_count": 2}}})
		case r.URL.Path == "/tv/1920/season/2":
			enc.Encode(map[string]any{"season_number": 2, "episodes": []map[string]any{
				{"episode_number": 1, "season_number": 2, "name": "One", "air_date": "1990-09-30"},
				{"episode_number": 2, "season_number": 2, "name": "Two", "air_date": "1990-10-06"}}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The scan finds films in folders and at the root, files moved by hand,
// subtitles added next to the videos, deleted files, and series episodes.
func TestScanLibrary(t *testing.T) {
	srv := fakeTMDB()
	defer srv.Close()
	old := tmdb.APIBase
	tmdb.APIBase = srv.URL
	defer func() { tmdb.APIBase = old }()

	dir := t.TempDir()
	films, series := filepath.Join(dir, "Films"), filepath.Join(dir, "Series")
	touch(t, filepath.Join(films, "Inception (2010)", "Inception (2010) [Bluray-1080p].mkv"))
	touch(t, filepath.Join(films, "Inception (2010)", "Inception (2010) [Bluray-1080p].fr.srt"))
	touch(t, filepath.Join(films, "The.Matrix.1999.1080p.BluRay.x264-GRP.mkv")) // at the root
	touch(t, filepath.Join(films, "Unknown.Home.Video.2021.mkv"))
	touch(t, filepath.Join(series, "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E01 - One [HDTV-720p].mkv"))
	touch(t, filepath.Join(series, "Loose.Episode.S01E01.mkv")) // ignored: not in a series folder
	// left out: recycle bins, NAS thumbnails, bonus folders and videos
	touch(t, filepath.Join(films, "$RECYCLE.BIN", "S-1-5-21", "Deleted.Film.2012.mkv"))
	touch(t, filepath.Join(films, "@eaDir", "Thumb.Film.2015.mkv"))
	touch(t, filepath.Join(films, "Inception (2010)", "Featurettes", "Making.Of.2010.mkv"))
	touch(t, filepath.Join(films, "Inception (2010)", "Inception-trailer.mkv"))
	touch(t, filepath.Join(series, "Twin Peaks (1990)", "Extras", "Twin Peaks - S02E02 - Bonus.mkv"))
	touch(t, filepath.Join(series, ".Trash-1000", "Twin Peaks - S02E03.mkv"))

	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	s.SetupDone, s.TMDBKey, s.LibraryPath, s.SeriesPath = true, "k", films, series
	_ = st.SaveSettings(s)
	// a film whose file was deleted, its folder still there
	touch(t, filepath.Join(films, "Gone (2001)", "keep.txt"))
	_ = st.PutMovie(model.Movie{TmdbID: 1, Title: "Gone", Year: 2001, Status: model.StatusAvailable,
		File: &model.MovieFile{Path: filepath.Join(films, "Gone (2001)", "Gone (2001).mkv")}})
	a := New(st, log.New(io.Discard, "", 0))

	if !a.StartScan() {
		t.Fatal("scan not started")
	}
	for i := 0; i < 100 && a.LastScan().Running; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	r := a.LastScan()
	t.Logf("report: %+v", r)
	inc, ok := st.Movie(27205)
	if !ok || inc.File == nil || inc.File.QualityName != "Bluray-1080p" || len(inc.Subtitles) != 1 || inc.Subtitles[0].Language != "fr" {
		t.Fatalf("Inception = %+v", inc)
	}
	if m, ok := st.Movie(603); !ok || m.File == nil {
		t.Fatalf("film at the root not found: %+v", m)
	}
	if g, _ := st.Movie(1); g.File != nil || g.Status != model.StatusWanted {
		t.Fatalf("deleted file still attached: %+v", g)
	}
	if len(r.Unknown) != 1 || !strings.Contains(r.Unknown[0], "Unknown.Home.Video") {
		t.Fatalf("unknown = %v", r.Unknown)
	}
	tp, ok := st.Series(1920)
	if !ok || tp.Episode(2, 1).File == nil || tp.Episode(2, 1).Status != model.StatusAvailable || tp.Episode(2, 2).File != nil {
		t.Fatalf("series = %+v", tp)
	}

	// the films folder is renamed by the user: the paths follow
	newFilms := filepath.Join(dir, "Movies")
	if err := os.Rename(films, newFilms); err != nil {
		t.Fatal(err)
	}
	if n := a.MoveLibrary(films, newFilms, false); n != 2 {
		t.Fatalf("%d films moved", n)
	}
	inc, _ = st.Movie(27205)
	if _, err := os.Stat(inc.File.Path); err != nil || !strings.HasPrefix(inc.Subtitles[0].Path, newFilms) {
		t.Fatalf("paths not rewritten: %+v", inc)
	}
}

func TestSkipDir(t *testing.T) {
	for _, c := range []struct {
		name   string
		inside bool
		want   bool
	}{
		{"$RECYCLE.BIN", false, true}, {"System Volume Information", false, true}, {"@eaDir", false, true},
		{".@__thumb", false, true}, {"#recycle", false, true}, {".hidden", false, true},
		{"Trailers", true, true}, {"Behind The Scenes", true, true}, {"Season 01", true, false},
		{"Specials", true, false}, {"Trailers", false, false}, {"Inception (2010)", false, false},
		{"$WINDOWS.~BT", false, true}, {"$9.99 (2008)", false, false}, {"...And Justice for All (1979)", false, false},
	} {
		if got := skipDir(c.name, c.inside); got != c.want {
			t.Errorf("skipDir(%q, %v) = %v", c.name, c.inside, got)
		}
	}
	if !extrasFile.MatchString("inception-trailer.mkv") || extrasFile.MatchString("the-other-side.2018.mkv") {
		t.Error("extras file rule")
	}
}

// A damaged library.json is rebuilt from the films folder.
func TestRebuildDamagedLibrary(t *testing.T) {
	srv := fakeTMDB()
	defer srv.Close()
	old := tmdb.APIBase
	tmdb.APIBase = srv.URL
	defer func() { tmdb.APIBase = old }()

	dir := t.TempDir()
	films, data := filepath.Join(dir, "Films"), filepath.Join(dir, "data")
	touch(t, filepath.Join(films, "Inception (2010)", "Inception (2010) [Bluray-1080p].mkv"))
	st, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	s.SetupDone, s.TMDBKey, s.LibraryPath = true, "k", films
	_ = st.SaveSettings(s)
	if err := os.WriteFile(filepath.Join(data, "library.json"), []byte(`[{"tmdbId":603,"title":"Matrix","status":"wanted"},{"tmd`), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err = store.Open(data)
	if err != nil {
		t.Fatalf("Open refused the damaged library: %v", err)
	}
	a := New(st, log.New(io.Discard, "", 0))
	a.reportRecovery()
	a.StartScan()
	for i := 0; i < 100 && a.LastScan().Running; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if _, ok := st.Movie(603); !ok {
		t.Fatal("readable entry lost")
	}
	if m, ok := st.Movie(27205); !ok || m.File == nil {
		t.Fatalf("film not rebuilt from the folder: %+v", m)
	}
	if r := a.LastScan(); len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "library.json") {
		t.Fatalf("notes = %v", r.Notes)
	}
	h := st.History()
	found := false
	for _, e := range h {
		found = found || (e.Kind == "warning" && strings.Contains(e.Message, "library.json"))
	}
	if !found {
		t.Fatalf("no warning in the history: %+v", h)
	}
}

// After a reset, the report of the last scan (which named the folders of
// the previous configuration) is no longer shown.
func TestForgetState(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := New(st, log.New(io.Discard, "", 0))
	a.scan = ScanReport{Finished: time.Now(), Errors: []string{"films folder not readable (old)"}}
	a.missing["HASH"] = 3
	a.ForgetState(nil)
	if r := a.LastScan(); !r.Finished.IsZero() || len(r.Errors) != 0 {
		t.Fatalf("old scan report kept: %+v", r)
	}
	if len(a.missing) != 0 {
		t.Fatal("polling counters kept")
	}
}

func TestParseSubtitleChoice(t *testing.T) {
	for in, want := range map[string]SubtitleChoice{"": {}, "none": {Set: true, Index: -1}, "0": {Set: true}, "2": {Set: true, Index: 2},
		"e0": {Set: true, Index: -1, Track: 1}, "e3": {Set: true, Index: -1, Track: 4}} {
		if got, err := ParseSubtitleChoice(in); err != nil || got != want {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"-1", "x", "../a.srt", "e", "e-1", "ex"} {
		if _, err := ParseSubtitleChoice(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A subtitle file dropped by hand next to the video is attached when the
// page opens, after the known ones (whose order does not change); a file
// deleted by hand goes.
func TestSyncMovieSubtitles(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Inception (2010)", "Inception (2010).mkv")
	touch(t, video)
	fr := filepath.Join(dir, "Inception (2010)", "Inception (2010).fr.srt")
	touch(t, fr)
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	a := New(st, log.New(io.Discard, "", 0))
	if err := st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception", File: &model.MovieFile{Path: video},
		Subtitles: []model.SubtitleFile{{Path: fr, Language: "fr"}}}); err != nil {
		t.Fatal(err)
	}
	// the first time, the tracks inside the video are read (an empty file
	// here: none)
	if !a.SyncMovieSubtitles(27205) {
		t.Fatal("tracks of the video not read")
	}
	if m, _ := st.Movie(27205); !m.File.TracksRead {
		t.Fatal("tracks not marked as read")
	}
	if a.SyncMovieSubtitles(27205) {
		t.Fatal("changed without any new file")
	}
	en := filepath.Join(dir, "Inception (2010)", "Inception (2010).en.forced.srt")
	touch(t, en)
	if !a.SyncMovieSubtitles(27205) {
		t.Fatal("dropped file not seen")
	}
	m, _ := st.Movie(27205)
	if len(m.Subtitles) != 2 || m.Subtitles[0].Path != fr || m.Subtitles[1].Path != en || m.Subtitles[1].Language != "en" || !m.Subtitles[1].Forced {
		t.Fatalf("subtitles = %+v", m.Subtitles)
	}
	if err := os.Remove(fr); err != nil {
		t.Fatal(err)
	}
	if !a.SyncMovieSubtitles(27205) {
		t.Fatal("deleted file not seen")
	}
	if m, _ := st.Movie(27205); len(m.Subtitles) != 1 || m.Subtitles[0].Path != en {
		t.Fatalf("after deletion: %+v", m.Subtitles)
	}
}

// A file the scan linked to the wrong film (a folder without a year) goes
// to the right one once its folder gives the year. The wrong film leaves
// the library when the scan had added it for this file, and goes back to
// Wanted when the user had added it. A year that matches no film keeps the
// link, with a note; a TMDB id in the name wins.
func TestScanYearOfFolder(t *testing.T) {
	srv := fakeTMDB()
	defer srv.Close()
	old := tmdb.APIBase
	tmdb.APIBase = srv.URL
	defer func() { tmdb.APIBase = old }()
	dir := t.TempDir()
	films := filepath.Join(dir, "Films")
	touch(t, filepath.Join(films, "Ubu roi", "Ubu.Roi.mkv"))
	touch(t, filepath.Join(films, "Ubu roi", "Ubu.Roi.fr.srt"))
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	s.TMDBKey, s.LibraryPath = "k", films
	_ = st.SaveSettings(s)
	a := New(st, log.New(io.Discard, "", 0))
	scan := func() ScanReport {
		var r ScanReport
		a.scanFilms(context.Background(), films, &r)
		return r
	}
	rename := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(films, from), filepath.Join(films, to)); err != nil {
			t.Fatal(err)
		}
	}
	notes := func(r ScanReport) string { return strings.Join(r.Notes, "\n") }

	scan()
	if m, ok := st.Movie(74001); !ok || m.File == nil || !m.FoundByScan {
		t.Fatalf("first scan: %+v", m)
	}

	// the user writes the year in the name of the folder
	rename("Ubu roi", "Ubu roi (1965)")
	r := scan()
	m, ok := st.Movie(65001)
	if !ok || m.File == nil || !strings.Contains(m.File.Path, "Ubu roi (1965)") || len(m.Subtitles) != 1 || m.Status != model.StatusAvailable {
		t.Fatalf("1965: %+v", m)
	}
	if _, ok := st.Movie(74001); ok {
		t.Fatal("the film the scan had added for this file is still in the library")
	}
	if !strings.Contains(notes(r), "is actually Ubu roi (1965)") {
		t.Errorf("notes: %q", r.Notes)
	}
	if r := scan(); len(r.Notes) != 0 || len(r.Added) != 0 {
		t.Errorf("second scan changed something: %+v", r)
	}

	// a film the user added stays, as Wanted
	_ = st.PutMovie(model.Movie{TmdbID: 74001, Title: "Ubu roi", Year: 1974, Status: model.StatusWanted, Added: time.Now().Add(-time.Hour)})
	rename("Ubu roi (1965)", "Ubu roi (1974)")
	scan()
	if m, _ := st.Movie(74001); m.File == nil || m.Status != model.StatusAvailable {
		t.Fatalf("1974 of the user: %+v", m)
	}
	if _, ok := st.Movie(65001); ok {
		t.Fatal("1965 added by the scan kept")
	}
	rename("Ubu roi (1974)", "Ubu roi (1965)")
	scan()
	if m, _ := st.Movie(74001); m.File != nil || m.Status != model.StatusWanted || !strings.Contains(m.StatusMessage, "1965") {
		t.Fatalf("1974 of the user after the change: %+v", m)
	}
	if m, _ := st.Movie(65001); m.File == nil {
		t.Fatal("1965 not linked")
	}

	// a year no film of that name has: the link stays, with a note
	rename("Ubu roi (1965)", "Ubu roi (1990)")
	r = scan()
	if m, _ := st.Movie(65001); m.File == nil || !strings.Contains(m.File.Path, "Ubu roi (1990)") {
		t.Fatalf("link lost: %+v", m)
	}
	if !strings.Contains(notes(r), "the year in its name (1990)") {
		t.Errorf("notes: %q", r.Notes)
	}

	// a TMDB id in the name
	rename("Ubu roi (1990)", "Matrix {tmdb-603}")
	scan()
	if m, _ := st.Movie(603); m.File == nil {
		t.Fatalf("Matrix: %+v", m)
	}
	if _, ok := st.Movie(65001); ok {
		t.Fatal("1965 added by the scan kept")
	}
}
