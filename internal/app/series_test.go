package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
)

// A refresh takes the new episodes and titles of TMDB, and keeps the state
// of the episodes: files, downloads, subtitles, and the episodes that left
// TMDB but have a file, even with their whole season.
func TestRefreshSeriesKeepsState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		episodes := func(n ...int) []map[string]any {
			var out []map[string]any
			for _, x := range n {
				out = append(out, map[string]any{"episode_number": x, "name": "New title", "air_date": "1990-01-01"})
			}
			return out
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/tv/1920/season/1"):
			json.NewEncoder(w).Encode(map[string]any{"season_number": 1, "episodes": episodes(1, 2, 3)})
		case strings.HasSuffix(r.URL.Path, "/tv/1920/season/2"):
			http.Error(w, "{}", http.StatusInternalServerError) // read again later: the season is kept as it is
		case strings.HasSuffix(r.URL.Path, "/tv/1920"):
			json.NewEncoder(w).Encode(map[string]any{"id": 1920, "name": "Twin Peaks", "first_air_date": "1990-04-08",
				"seasons": []map[string]any{{"season_number": 1}, {"season_number": 2}}})
		default:
			w.Write([]byte("{}"))
		}
	}))
	useTMDB(t, srv)
	a := testApp(t)
	s := a.Store.Settings()
	s.TMDBKey = "k"
	_ = a.Store.SaveSettings(s)
	file := func(p string) *model.MovieFile { return &model.MovieFile{Path: p} }
	_ = a.Store.PutSeries(model.Series{TmdbID: 1920, Title: "Old", Seasons: []model.Season{
		{Number: 1, Episodes: []model.Episode{
			{Season: 1, Number: 1, Title: "Old title", Status: model.StatusAvailable, File: file("/1x1"), Subtitles: []model.SubtitleFile{{Path: "/1x1.srt"}}},
			{Season: 1, Number: 2, Status: model.StatusDownloading, DownloadHash: "AB", StatusMessage: "msg"},
			{Season: 1, Number: 9, Title: "Gone", File: file("/1x9")},
			{Season: 1, Number: 10, Title: "Gone without file"}}},
		{Number: 2, Episodes: []model.Episode{{Season: 2, Number: 1, Title: "Kept", File: file("/2x1")}}},
		{Number: 7, Episodes: []model.Episode{{Season: 7, Number: 1, Title: "Season gone", File: file("/7x1")}, {Season: 7, Number: 2, File: file("/7x2")}}},
	}, Downloads: []model.SeriesDownload{{Label: "S01E02", Download: model.Download{Hash: "AB"}}}})
	if err := a.RefreshSeries(context.Background(), 1920); err != nil {
		t.Fatal(err)
	}
	x, _ := a.Store.Series(1920)
	var got []string
	for e := range x.AllEpisodes() {
		line := episodeLabel([]model.EpisodeKey{{Season: e.Season, Episode: e.Number}}) + " " + e.Title + " " + e.Status + " " + e.DownloadHash + e.StatusMessage
		if e.File != nil {
			line += " " + e.File.Path
		}
		if len(e.Subtitles) > 0 {
			line += " " + e.Subtitles[0].Path
		}
		got = append(got, line)
	}
	want := []string{"S01E01 New title available  /1x1 /1x1.srt", "S01E02 New title downloading ABmsg", "S01E03 New title  ", "S01E09 Gone   /1x9",
		"S02E01 Kept   /2x1", "S07E01 Season gone   /7x1", "S07E02    /7x2"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if x.Title != "Twin Peaks" || len(x.Downloads) != 1 {
		t.Errorf("series %+v", x)
	}
}

// "Download anyway" on a release whose name tells no episode: it goes to the
// episode or the season searched. A name that tells another one is still
// refused.
func TestGrabUnreadableName(t *testing.T) {
	const hash = "0123456789ABCDEF0123456789ABCDEF01234567"
	const release = "Twin Peaks - Episode 8 VOSTFR"
	dir := t.TempDir()
	video := filepath.Join(dir, "downloads", "episode.mkv")
	touch(t, video)
	a := testApp(t)
	s := a.Store.Settings()
	s.SetupDone, s.SeriesPath, s.MinFreeSpaceMB = true, filepath.Join(dir, "series"), 0
	s.Client = dlclient.Settings{Kind: dlclient.QBittorrent, URL: downloadedAtOnce(t, hash, video).URL}
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	season := model.Season{Number: 2}
	for e := 1; e <= 3; e++ {
		season.Episodes = append(season.Episodes, model.Episode{Season: 2, Number: e, AirDate: "1990-09-30"})
	}
	_ = a.Store.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks", Year: 1990, Seasons: []model.Season{season}})
	ctx := context.Background()
	grab := func(title string, keys ...model.EpisodeKey) error {
		return a.GrabEpisodes(ctx, 1920, model.Release{Title: title, MagnetURL: "magnet:?xt=urn:btih:" + hash}, keys)
	}
	e1, e2, e3 := model.EpisodeKey{Season: 2, Episode: 1}, model.EpisodeKey{Season: 2, Episode: 2}, model.EpisodeKey{Season: 2, Episode: 3}

	if err := grab("Twin.Peaks.S05E01.1080p.WEB.x264-GRP", e1); err == nil {
		t.Error("an episode that the series does not have was accepted")
	}
	if err := grab(release, model.EpisodeKey{Season: 7, Episode: 1}); err == nil {
		t.Error("an unknown episode was accepted")
	}
	if err := grab(release, e1, e2, e3); err != nil {
		t.Fatal(err)
	}
	if x, _ := a.Store.Series(1920); len(x.Downloads) != 1 || !slices.Equal(x.Downloads[0].Episodes, []model.EpisodeKey{e1, e2, e3}) {
		t.Fatalf("season: %+v", x.Downloads)
	}
	if err := grab(release, e2); err != nil {
		t.Fatal(err)
	}
	if x, _ := a.Store.Series(1920); len(x.Downloads) != 1 || !slices.Equal(x.Downloads[0].Episodes, []model.EpisodeKey{e2}) || x.Downloads[0].Label != "S02E02" {
		t.Fatalf("episode: %+v", x.Downloads)
	}
	for range 100 { // the files are checked, then imported
		a.syncDownloads(ctx)
		if x, _ := a.Store.Series(1920); x.Episode(2, 2).File != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	x, _ := a.Store.Series(1920)
	t.Errorf("not imported: %+v", x.Episode(2, 2))
}
