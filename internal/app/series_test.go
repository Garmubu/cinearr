package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cinearr/internal/model"
	"cinearr/internal/tmdb"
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
	defer srv.Close()
	old := tmdb.APIBase
	tmdb.APIBase = srv.URL
	defer func() { tmdb.APIBase = old }()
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
