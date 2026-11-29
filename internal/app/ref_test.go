package app

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cinearr/internal/model"
	"cinearr/internal/store"
)

func testApp(t *testing.T) *App {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	return New(st, log.New(io.Discard, "", 0))
}

// A blocklist entry applies to its film or its series, and an entry
// without either to every title.
func TestBlocklisted(t *testing.T) {
	a := testApp(t)
	for _, e := range []model.BlocklistEntry{{TmdbID: 1, Hash: "AAA"}, {SeriesID: 2, Hash: "BBB"}, {Hash: "CCC"}} {
		if err := a.Store.AddBlocklist(e); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		r    Ref
		hash string
		want bool
	}{
		{MovieRef(1), "aaa", true}, {MovieRef(3), "AAA", false}, {SeriesRef(1), "AAA", false},
		{SeriesRef(2), "BBB", true}, {MovieRef(2), "BBB", false}, {SeriesRef(4), "BBB", false},
		{MovieRef(5), "CCC", true}, {SeriesRef(6), "CCC", true}, {MovieRef(1), "", false},
	}
	for _, c := range cases {
		if got := a.blocklisted(c.r, c.hash); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.r, c.hash, got, c.want)
		}
	}
	if MovieRef(7).tag() != "cinearr-7" || SeriesRef(7).tag() != "cinearr-tv-7" {
		t.Error("torrent tags")
	}
}

// Cancelling a download gives the film back to "wanted" (or "available"
// with a file) and the episodes it covered too; the history says so.
func TestCancelDownload(t *testing.T) {
	a := testApp(t)
	dl := model.Download{Hash: "ABC", ReleaseTitle: "Film.2010.1080p"}
	if err := a.Store.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Status: model.StatusDownloading, Download: &dl}); err != nil {
		t.Fatal(err)
	}
	s := model.Series{TmdbID: 2, Title: "Show", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, Status: model.StatusDownloading, DownloadHash: "DEF"},
		{Season: 1, Number: 2, Status: model.StatusDownloading, DownloadHash: "DEF", File: &model.MovieFile{Path: "x.mkv"}}}}},
		Downloads: []model.SeriesDownload{{Download: model.Download{Hash: "DEF", ReleaseTitle: "Show.S01"},
			Episodes: []model.EpisodeKey{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}}}}}
	if err := a.Store.PutSeries(s); err != nil {
		t.Fatal(err)
	}
	a.cancelDownload(context.Background(), MovieRef(1), dl, true)
	a.cancelDownload(context.Background(), SeriesRef(2), s.Downloads[0].Download, false)
	if m, _ := a.Store.Movie(1); m.Download != nil || m.Status != model.StatusWanted {
		t.Errorf("film: %+v", m)
	}
	x, _ := a.Store.Series(2)
	if len(x.Downloads) != 0 || x.Episode(1, 1).Status != model.StatusWanted || x.Episode(1, 2).Status != model.StatusAvailable ||
		x.Episode(1, 1).DownloadHash != "" {
		t.Errorf("series: %+v", x)
	}
	if !a.blocklisted(MovieRef(1), "ABC") || a.blocklisted(SeriesRef(2), "DEF") {
		t.Error("blocklist after cancel")
	}
	var msgs []string
	for _, h := range a.Store.History() {
		msgs = append(msgs, h.Message)
	}
	if got := strings.Join(msgs, "|"); !strings.Contains(got, "Download of Film.2010.1080p cancelled") || !strings.Contains(got, "Download of Show.S01 cancelled") {
		t.Errorf("history: %s", got)
	}
}

// A subtitle file added by the user lands next to the film or the episode,
// in its list.
func TestImportSubtitle(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	film, ep := filepath.Join(dir, "Film (2010).mkv"), filepath.Join(dir, "Show - S01E02.mkv")
	for _, p := range []string{film, ep} {
		if err := os.WriteFile(p, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = a.Store.PutMovie(model.Movie{TmdbID: 1, Title: "Film", File: &model.MovieFile{Path: film}})
	_ = a.Store.PutSeries(model.Series{TmdbID: 2, Title: "Show", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 2, File: &model.MovieFile{Path: ep}}}}}})
	srt := []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n")
	if err := a.ImportSubtitle(MovieRef(1), srt, "a.srt", "fr"); err != nil {
		t.Fatal(err)
	}
	if err := a.ImportSubtitle(EpisodeRef(2, 1, 2), srt, "b.srt", "en"); err != nil {
		t.Fatal(err)
	}
	if err := a.ImportSubtitle(EpisodeRef(2, 1, 3), srt, "c.srt", "en"); err == nil {
		t.Error("unknown episode accepted")
	}
	m, _ := a.Store.Movie(1)
	x, _ := a.Store.Series(2)
	if len(m.Subtitles) != 1 || m.Subtitles[0].Path != filepath.Join(dir, "Film (2010).fr.srt") {
		t.Errorf("film subtitles: %+v", m.Subtitles)
	}
	if e := x.Episode(1, 2); len(e.Subtitles) != 1 || e.Subtitles[0].Path != filepath.Join(dir, "Show - S01E02.en.srt") {
		t.Errorf("episode subtitles: %+v", e.Subtitles)
	}
	if h := a.Store.History(); len(h) < 2 || !strings.HasPrefix(h[0].Message, "Show S01E02: EN subtitles added") {
		t.Errorf("history: %+v", h)
	}
}
