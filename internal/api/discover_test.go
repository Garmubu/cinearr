package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/model"
	"cinearr/internal/store"
	"cinearr/internal/tmdb"
	"cinearr/internal/tmdb/tmdbtest"
)

// Settings › General › Show adult content, off by default, acts as soon as
// it is saved on the search and on Discover, which are kept for hours, and
// leaves the library alone.
func TestAdultContentSetting(t *testing.T) {
	film := map[string]any{"id": 603, "title": "Matrix", "release_date": "1999-03-30"}
	adult := map[string]any{"id": 900001, "title": "Marked", "release_date": "2015-01-01", "adult": true}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		results := []any{adult, film}
		if r.URL.Query().Get("query") == "paged" {
			results = map[string][]any{"": {adult}, "2": {film}}[r.URL.Query().Get("page")]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "total_pages": 2, "movie_results": []any{adult}, "genres": []any{}})
	}))
	old := tmdb.APIBase
	tmdb.APIBase = fake.URL
	t.Cleanup(func() { tmdb.APIBase = old; fake.Close() })

	srv, st := newServer(t, false)
	c := client(t, srv)
	s := st.Settings()
	if s.IncludeAdult {
		t.Fatal("on by default")
	}
	s.TMDBKey = "key"
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	get := func(path string) string {
		t.Helper()
		resp, body := c.do("GET", path, "", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
		return body
	}
	check := func(show bool) {
		t.Helper()
		for _, p := range []string{"/api/lookup?kind=movie&q=ma", "/api/discover/rows?kind=movie&type=trending", "/api/discover/rows?kind=movie&type=popular",
			"/api/discover?kind=movie&type=trending", "/api/discover?kind=movie&type=popular"} {
			body := get(p)
			if !strings.Contains(body, "Matrix") || strings.Contains(body, "Marked") != show {
				t.Errorf("shown %v: %s: %s", show, p, body)
			}
		}
		for _, q := range []string{"tt0133093", "https://www.imdb.com/title/tt0133093/"} {
			if body := get("/api/lookup?kind=movie&q=" + url.QueryEscape(q)); strings.Contains(body, "Marked") != show {
				t.Errorf("shown %v: search of an IMDb id: %s", show, body)
			}
		}
		// a page of which everything was removed is not the last one
		body := get("/api/lookup?kind=movie&q=paged")
		if strings.Contains(body, "Marked") != show || strings.Contains(body, `"hidden":1`) == show || !strings.Contains(body, `"more":true`) {
			t.Errorf("shown %v: %s", show, body)
		}
		if body := get("/api/lookup?kind=movie&q=paged&page=2"); !strings.Contains(body, "Matrix") {
			t.Errorf("shown %v: page 2: %s", show, body)
		}
	}
	save := func(show bool) {
		t.Helper()
		var form map[string]any
		_ = json.Unmarshal([]byte(get("/api/settings")), &form)
		form["includeAdult"] = show
		b, _ := json.Marshal(form)
		if resp, body := c.do("PUT", "/api/settings", string(b), nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("save: %d %s", resp.StatusCode, body)
		}
	}
	check(false)
	save(true)
	check(true)
	save(false)
	check(false)
}

// The rows come without waiting for the posters, asked apart; those kept by
// the last launch are given without any request, and what depends on the
// moment (in the library, not released yet) is worked out each time.
func TestDiscoverRowsKept(t *testing.T) {
	var requests, images atomic.Int32
	hold := make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if strings.HasSuffix(r.URL.Path, "/images") {
			images.Add(1)
			<-hold
			switch r.URL.Path {
			case "/movie/90129/images":
				_, _ = w.Write([]byte(`{"posters":[{"file_path":"/ja.jpg","iso_639_1":"ja"}]}`))
			case "/movie/90130/images":
				_, _ = w.Write([]byte(`{"posters":[]}`))
			default:
				w.WriteHeader(http.StatusInternalServerError)
			}
			return
		}
		_, _ = w.Write([]byte(`{"genres":[],"total_pages":1,"results":[
			{"id":90129,"title":"Chihiro","original_language":"ja","release_date":"2001-07-20","poster_path":"/fr-129.jpg"},
			{"id":90130,"title":"Other","original_language":"ja","release_date":"2001-07-20","poster_path":"/fr-130.jpg"},
			{"id":90131,"title":"Refused","original_language":"ja","release_date":"2001-07-20","poster_path":"/fr-131.jpg"},
			{"id":90132,"title":"Local","original_language":"fr","release_date":"2001-07-20","poster_path":"/fr-132.jpg"}]}`))
	}))
	old := tmdb.APIBase
	tmdb.APIBase = fake.URL
	t.Cleanup(func() { tmdb.APIBase = old; fake.Close() })

	srv, st := newServer(t, false)
	s := st.Settings()
	s.TMDBKey, s.Language = "key", "fr-FR"
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	c := client(t, srv)
	type item struct {
		ID         int
		Poster     string `json:"poster_path"`
		PosterWait bool
		InLibrary  bool
		Status     string
	}
	rows := func(c *authClient, rest string, n int) []item {
		t.Helper()
		resp, body := c.do("GET", "/api/discover/rows?kind=movie&type=trending"+rest, "", nil)
		var out struct {
			Rows []struct {
				Key   string
				Items []item
			}
			More bool
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil || resp.StatusCode != http.StatusOK || len(out.Rows) != n || out.More != (rest == "") || len(out.Rows[0].Items) != 4 {
			t.Fatalf("%d %s", resp.StatusCode, body)
		}
		if rest != "" && (out.Rows[0].Key != "scifi" || out.Rows[n-1].Key != "tvmovie") {
			t.Errorf("rows from %s to %s", out.Rows[0].Key, out.Rows[n-1].Key)
		}
		return out.Rows[0].Items
	}
	first := rows(c, "", 7)
	if !first[0].PosterWait || first[0].Poster != "/fr-129.jpg" || first[3].PosterWait || first[3].Poster != "/fr-132.jpg" {
		t.Errorf("without the posters: %+v", first)
	}
	close(hold)
	_, body := c.do("GET", "/api/discover/posters?kind=movie&titles=90129:ja,90130:ja,90131:ja", "", nil)
	if strings.TrimSpace(body) != `{"posters":{"90129":"/ja.jpg"}}` { // the others keep the poster given with the rows
		t.Errorf("posters: %s", body)
	}
	for _, q := range []string{"", "titles=", "titles=1", "titles=x:ja", "titles=-1:ja", "titles=1:ja%26x=1", "titles=1:ja,", "titles=" + strings.Repeat("1:ja,", 20) + "1:ja"} {
		if resp, body := c.do("GET", "/api/discover/posters?kind=movie&"+q, "", nil); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: %d %s", q, resp.StatusCode, body)
		}
	}

	// another launch, the film being in the library since then
	rows(c, "&rest=1", 12)
	time.Sleep(100 * time.Millisecond) // its posters
	if err := st.PutMovie(model.Movie{TmdbID: 90129, Title: "Chihiro", Status: model.StatusAvailable}); err != nil {
		t.Fatal(err)
	}
	again, err := store.Open(st.Dir())
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(again, log.New(io.Discard, "", 0))
	t.Cleanup(a.Close)
	next := httptest.NewServer((&Server{App: a}).Handler())
	t.Cleanup(next.Close)
	asked := requests.Load() - images.Load()
	got := rows(client(t, next), "", 7)
	rows(client(t, next), "&rest=1", 12)
	if !got[0].InLibrary || got[0].Status != model.StatusAvailable || got[1].InLibrary {
		t.Errorf("library: %+v", got)
	}
	if got[0].PosterWait || got[0].Poster != "/ja.jpg" || got[1].PosterWait || got[1].Poster != "/fr-130.jpg" || !got[2].PosterWait || got[3].PosterWait {
		t.Errorf("posters: %+v", got)
	}
	if n := requests.Load() - images.Load() - asked; n != 0 {
		t.Errorf("%d lists asked again", n)
	}
}

// The page of a genre: its titles marked like those of the rows, part by
// part, and what TMDB or the address may have wrong told clearly.
func TestDiscoverGenre(t *testing.T) {
	fake := &tmdbtest.TMDB{}
	now := time.Now()
	fake.Films = tmdbtest.Make(5000000, []int{27}, 60, 3, now)
	fake.Films = append(fake.Films, tmdbtest.Title{ID: 7, Name: "Best", Date: "2001-07-20", Genres: []int{27}, Votes: 9000, Rating: 10})
	fake.Series = tmdbtest.Make(6000000, []int{27, 18}, 10, 3, now)
	tmdbServer := httptest.NewServer(fake)
	old := tmdb.APIBase
	tmdb.APIBase = tmdbServer.URL
	t.Cleanup(func() { tmdb.APIBase = old; tmdbServer.Close() })
	srv, st := newServer(t, false)
	s := st.Settings()
	s.TMDBKey, s.Language, s.UILanguage = "key", "en-US", "fr"
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMovie(model.Movie{TmdbID: 7, Title: "Best", Status: model.StatusAvailable}); err != nil {
		t.Fatal(err)
	}
	c := client(t, srv)
	type answer struct {
		Title   string
		Results []struct {
			ID          int
			Kind        string
			Title       string
			ReleaseDate string `json:"release_date"`
			InLibrary   bool
			PosterWait  bool
		}
		Next, Error string
	}
	get := func(query string, status int) (a answer) {
		t.Helper()
		resp, body := c.do("GET", "/api/discover/genre?"+query, "", nil)
		if err := json.Unmarshal([]byte(body), &a); err != nil || resp.StatusCode != status {
			t.Fatalf("%s: %d %s", query, resp.StatusCode, body)
		}
		return a
	}
	a := get("kind=movie&genre=horror&sort=rating", 200)
	if a.Title != "Horror" || len(a.Results) != 20 || a.Results[0].ID != 7 || !a.Results[0].InLibrary || a.Results[1].InLibrary || a.Results[0].Kind != "movie" || a.Next != "2" {
		t.Errorf("by rating: %+v", a)
	}
	waits := 0
	for _, x := range a.Results { // those in Japanese, the language of the pages being English
		if x.PosterWait != (x.ID%2 == 1) {
			t.Errorf("poster of %d waited for: %v", x.ID, x.PosterWait)
		}
		waits += x.ID % 2
	}
	if waits == 0 {
		t.Error("no poster to ask")
	}
	if b := get("kind=movie&genre=horror&sort=rating&next="+a.Next, 200); len(b.Results) != 20 || b.Results[0].ID == a.Results[0].ID || b.Next != "3" {
		t.Errorf("second page: %+v", b)
	}
	if a := get("kind=tv&genre=drama&sort=date", 200); a.Title != "Drama" || len(a.Results) == 0 || a.Results[0].Kind != "tv" || a.Next == "" || a.Results[0].ReleaseDate < now.AddDate(0, -3, 0).Format("2006-01-02") {
		t.Errorf("series by date: %+v", a)
	}
	for _, q := range []string{"", "kind=movie", "kind=movie&genre=top", "kind=tv&genre=horror"} {
		if a := get(q, 400); a.Error != "unknown genre" {
			t.Errorf("%q: %q", q, a.Error)
		}
	}
	fake.Answer = func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(http.StatusBadGateway); return true }
	if a := get("kind=movie&genre=horror&sort=rating&next=9", 400); a.Error != "TMDB: HTTP 502" {
		t.Errorf("TMDB down: %q", a.Error)
	}
}
