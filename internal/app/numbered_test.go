package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/dlclient"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
)

// numberedAnime has 25, 12 and 22 episodes: S03E05 is the episode 42.
func numberedAnime() model.Series {
	s := model.Series{TmdbID: 1429, Title: "L'Attaque des Titans", EnglishTitle: "Attack on Titan", RomajiTitle: "Shingeki no Kyojin", Year: 2013, Runtime: 24,
		OriginalLanguage: "ja", Countries: []string{"JP"}, Genres: []string{"Animation"}, GenreIDs: []int{16}, AlternativeTitles: []string{"Attack on Titan", "Shingeki no Kyojin"}}
	for n, count := range []int{2, 25, 12, 22} {
		se := model.Season{Number: n}
		for e := 1; e <= count; e++ {
			se.Episodes = append(se.Episodes, model.Episode{Season: n, Number: e, Title: fmt.Sprintf("Title %d", e), AirDate: "2013-04-07"})
		}
		s.Seasons = append(s.Seasons, se)
	}
	return s
}

// From the search of an episode to its file: a release named after its
// number, found by the title in Latin letters, goes to the episode of its
// season.
func TestNumberedEpisode(t *testing.T) {
	const hash = "0123456789ABCDEF0123456789ABCDEF01234567"
	const release = "[Group] Shingeki no Kyojin - 42 (1080p)"
	var mu sync.Mutex
	var asked []string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("t") != "search" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		asked = append(asked, q.Get("q"))
		mu.Unlock()
		item := ""
		if strings.HasPrefix(q.Get("q"), "Shingeki no Kyojin") || q.Get("q") == "Attack on Titan 42" { // found twice
			item = `<item><title>` + release + `</title><guid>g1</guid><link>magnet:?xt=urn:btih:` + hash + `</link><size>1500000000</size><attr name="seeders" value="20"/></item>`
		}
		fmt.Fprint(w, `<?xml version="1.0"?><rss><channel>`+item+`</channel></rss>`)
	}))
	defer site.Close()

	dir := t.TempDir()
	video := filepath.Join(dir, "downloads", release+".mkv")
	touch(t, video)
	added := false
	client := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/v2/app/webapiVersion":
			io.WriteString(w, "2.11.4")
		case "/api/v2/torrents/categories":
			io.WriteString(w, "{}")
		case "/api/v2/torrents/files":
			io.WriteString(w, `[{"name":"`+release+`.mkv","size":1500000000}]`)
		case "/api/v2/torrents/info":
			list := []map[string]any{}
			if added {
				list = append(list, map[string]any{"hash": strings.ToLower(hash), "state": "stalledUP", "progress": 1, "size": 1500000000, "content_path": video, "save_path": filepath.Dir(video)})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/api/v2/torrents/add":
			added = true
			io.WriteString(w, "Ok.")
		default:
			io.WriteString(w, "Ok.")
		}
	}))
	defer client.Close()

	a := testApp(t)
	s := a.Store.Settings()
	s.SetupDone, s.SeriesPath, s.MinFreeSpaceMB = true, filepath.Join(dir, "series"), 0
	s.Client = dlclient.Settings{Kind: dlclient.QBittorrent, URL: client.URL}
	s.Indexers = []indexer.Config{torznabConfig("t", "Site", site.URL)}
	s.Profile.RequiredLanguages = nil
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	_ = a.Store.PutSeries(numberedAnime())

	ctx := context.Background()
	res, err := a.SearchEpisodeReleases(ctx, 1429, 3, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(asked, "Attack on Titan S03E05") || !slices.Contains(asked, "Shingeki no Kyojin S03E05") || !slices.Contains(asked, "Shingeki no Kyojin 42") {
		t.Errorf("searches %q", asked)
	}
	if len(res.Decisions) != 1 || !res.Decisions[0].Approved || res.Decisions[0].Label != "S03E05" {
		t.Fatalf("one release expected, approved: %+v", res.Decisions)
	}
	if err := a.GrabEpisodes(ctx, 1429, res.Decisions[0].Release, []model.EpisodeKey{{Season: 3, Episode: 5}}); err != nil {
		t.Fatal(err)
	}
	var e *model.Episode
	for range 100 { // the files are checked, then imported
		a.syncDownloads(ctx)
		x, _ := a.Store.Series(1429)
		if e = x.Episode(3, 5); e.File != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if e.File == nil {
		t.Fatalf("not imported: %+v", e)
	}
	want := filepath.Join(dir, "series", "L'Attaque des Titans (2013)", "Season 03", "L'Attaque des Titans - S03E05 - Title 5")
	if !strings.HasPrefix(e.File.Path, want) || e.Status != model.StatusAvailable || len(e.File.Languages) == 0 {
		t.Errorf("%+v", e.File)
	}
	if _, err := os.Stat(e.File.Path); err != nil {
		t.Error(err)
	}

	// the search of a season is the one of any series
	asked = nil
	if _, err := a.SearchEpisodeReleases(ctx, 1429, 3, 0, nil); err != nil || len(asked) == 0 ||
		slices.ContainsFunc(asked, func(q string) bool { return q != "L Attaque des Titans S03" && q != "Attack on Titan S03" }) {
		t.Errorf("season: %q %v", asked, err)
	}
}

// The files of a download of an anime: "S2 - 05" is S02E05, never the
// seasons 2 to 5, and a number is read when it is the one searched.
func TestNumberedFiles(t *testing.T) {
	anime := numberedAnime()
	classic := anime
	classic.GenreIDs = []int{18}
	key := func(season, episode int) model.EpisodeKey { return model.EpisodeKey{Season: season, Episode: episode} }
	files := func(names ...string) []video {
		var out []video
		for i, n := range names {
			out = append(out, video{path: filepath.Join("dl", n), size: int64(100 - i)})
		}
		return out
	}
	for _, c := range []struct {
		s       model.Series
		release string
		wanted  []model.EpisodeKey
		videos  []video
		want    map[model.EpisodeKey]string
	}{
		{anime, "[G] Shingeki no Kyojin S2 - 05 (1080p)", []model.EpisodeKey{key(2, 5)}, files("[G] Shingeki no Kyojin S2 - 05 (1080p).mkv"),
			map[model.EpisodeKey]string{key(2, 5): "[G] Shingeki no Kyojin S2 - 05 (1080p).mkv"}},
		{anime, "[G] Shingeki no Kyojin - 42 (1080p)", []model.EpisodeKey{key(3, 5)}, files("[G] Shingeki no Kyojin - NCED (1080p).mkv", "[G] Shingeki no Kyojin - 42 (1080p).mkv"),
			map[model.EpisodeKey]string{key(3, 5): "[G] Shingeki no Kyojin - 42 (1080p).mkv"}},
		{anime, "Shingeki no Kyojin S02 1080p", []model.EpisodeKey{key(2, 1), key(2, 2)}, files("Shingeki no Kyojin S2 - 01.mkv", "Shingeki no Kyojin S2 - 02.mkv"),
			map[model.EpisodeKey]string{key(2, 1): "Shingeki no Kyojin S2 - 01.mkv", key(2, 2): "Shingeki no Kyojin S2 - 02.mkv"}},
		{classic, "Title S2 - 05", []model.EpisodeKey{key(2, 5)}, files("Title S2 - 05.mkv"), map[model.EpisodeKey]string{}},
	} {
		got := mapEpisodeFiles(c.videos, c.s, model.SeriesDownload{Download: model.Download{ReleaseTitle: c.release}, Episodes: c.wanted})
		if len(got) != len(c.want) {
			t.Errorf("%s: %v", c.release, got)
		}
		for k, v := range c.want {
			if filepath.Base(got[k]) != v {
				t.Errorf("%s: %v", c.release, got)
			}
		}
	}

	// played while it downloads
	dir := t.TempDir()
	for _, n := range []string{"Shingeki no Kyojin S2 - 04.mkv", "Shingeki no Kyojin S2 - 05.mkv"} {
		touch(t, filepath.Join(dir, n))
	}
	if got := episodeFile(dir, anime, key(2, 5)); filepath.Base(got) != "Shingeki no Kyojin S2 - 05.mkv" {
		t.Error(got)
	}
}

// The genre, the country and the title in Latin letters come from TMDB; a
// series added before is read once more, even when it has ended.
func TestNumberedFromTMDB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/tv/1429"):
			io.WriteString(w, `{"id":1429,"name":"L'Attaque des Titans","original_name":"進撃の巨人","original_language":"ja","origin_country":["JP"],"first_air_date":"2013-04-07",
				"status":"Ended","genres":[{"id":16,"name":"Animation"}],"seasons":[],
				"alternative_titles":{"results":[{"title":"Shingeki no Kyojin","iso_3166_1":"JP","type":"Romaji"}]}}`)
		case strings.HasSuffix(r.URL.Path, "/tv/1920"):
			io.WriteString(w, `{"id":1920,"name":"Twin Peaks","original_language":"en","origin_country":["US"],"status":"Ended","genres":[{"id":18,"name":"Drame"}],"seasons":[],
				"alternative_titles":{"results":[{"title":"Tsuin Pikusu","iso_3166_1":"JP"}]}}`)
		default:
			io.WriteString(w, "{}")
		}
	}))
	useTMDB(t, srv)
	a := testApp(t)
	s := a.Store.Settings()
	s.TMDBKey, s.SetupDone = "k", true
	_ = a.Store.SaveSettings(s)
	recent := time.Now().Add(-time.Hour)
	_ = a.Store.PutSeries(model.Series{TmdbID: 1429, Title: "L'Attaque des Titans", State: "Ended", Refreshed: recent, Genres: []string{"Animation"}})
	_ = a.Store.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks", State: "Ended", Refreshed: recent, Genres: []string{"Drame"}})
	a.refreshStaleSeries(context.Background())
	anime, _ := a.Store.Series(1429)
	if !anime.Anime() || anime.RomajiTitle != "Shingeki no Kyojin" || !anime.Refreshed.After(recent) {
		t.Errorf("%+v", anime)
	}
	other, _ := a.Store.Series(1920)
	if other.Numbered() || other.RomajiTitle != "" || len(other.GenreIDs) != 1 {
		t.Errorf("%+v", other)
	}
	// once only
	a.refreshStaleSeries(context.Background())
	if again, _ := a.Store.Series(1429); !again.Refreshed.Equal(anime.Refreshed) {
		t.Error("read again")
	}
}
