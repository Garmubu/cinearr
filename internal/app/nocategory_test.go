package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cinearr/internal/indexer"
	"cinearr/internal/indexer/native"
	"cinearr/internal/model"
	"cinearr/internal/torrent"
)

// TorrentsCSV gives no category: its releases are recognised by their name
// alone, films and episodes, and downloaded from their hash.
func TestReleaseWithoutCategory(t *testing.T) {
	def := native.Get("torrentscsv")
	saved := def.RateLimit
	def.RateLimit = 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, size := "Heat.1995.1080p.BluRay.x264-GRP", 8_000_000_000
		if strings.Contains(r.URL.Query().Get("q"), "Peaks") {
			name, size = "Twin.Peaks.S02E05.1080p.WEB-DL.H264-GRP", 2_000_000_000
		}
		fmt.Fprintf(w, `{"torrents":[{"infohash":"%s","name":%q,"size_bytes":%d,"created_unix":1577836800,"seeders":50,"leechers":1,"completed":2}]}`,
			strings.Repeat("ab", 20), name, size)
	}))
	t.Cleanup(func() { def.RateLimit = saved; srv.Close() })
	a := testApp(t)
	s := a.Store.Settings()
	s.Indexers = []indexer.Config{{ID: "csv", Name: "TorrentsCSV", Kind: "native", DefinitionID: "torrentscsv", BaseURL: srv.URL, Enabled: true}}
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	_ = a.Store.PutMovie(model.Movie{TmdbID: 949, Title: "Heat", OriginalTitle: "Heat", Year: 1995, Runtime: 170, OriginalLanguage: "en", Status: model.StatusWanted})
	_ = a.Store.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks", OriginalTitle: "Twin Peaks", OriginalLanguage: "en",
		Seasons: []model.Season{{Number: 2, Episodes: []model.Episode{{Season: 2, Number: 5, Title: "x", AirDate: "1990-10-20", Runtime: 47}}}}})
	film, err := a.SearchReleases(context.Background(), 949, nil)
	if err != nil {
		t.Fatal(err)
	}
	episode, err := a.SearchEpisodeReleases(context.Background(), 1920, 2, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]*SearchResult{"film": film, "episode": episode} {
		if len(r.Decisions) != 1 || len(r.Decisions[0].Release.Categories) != 1 || r.Decisions[0].Release.Categories[0] != 8000 {
			t.Fatalf("%s: %+v", name, r.Decisions)
		}
		d := r.Decisions[0]
		if m, err := torrent.ParseMagnet(d.Release.MagnetURL); !d.Approved || err != nil || m.InfoHash != strings.Repeat("AB", 20) {
			t.Errorf("%s: approved %v, %v, %+v", name, d.Approved, d.Rejections, err)
		}
	}
}
