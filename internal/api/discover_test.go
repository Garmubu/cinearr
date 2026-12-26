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
	rows := func(c *authClient) []item {
		t.Helper()
		resp, body := c.do("GET", "/api/discover/rows?kind=movie&type=trending", "", nil)
		var out struct{ Rows []struct{ Items []item } }
		if err := json.Unmarshal([]byte(body), &out); err != nil || resp.StatusCode != http.StatusOK || len(out.Rows) != 7 || len(out.Rows[0].Items) != 4 {
			t.Fatalf("%d %s", resp.StatusCode, body)
		}
		return out.Rows[0].Items
	}
	first := rows(c)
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
	for i := 0; i < 200 && images.Load() < 3; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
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
	got := rows(client(t, next))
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
