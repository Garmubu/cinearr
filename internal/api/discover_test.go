package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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
