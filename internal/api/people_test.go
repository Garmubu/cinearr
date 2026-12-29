package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cinearr/internal/model"
	"cinearr/internal/tmdb"
	"cinearr/internal/wikipedia"
)

// TestPeople: the page of a person marks the titles of the library, a film and a
// series of the same id apart, and leaves the posters to be asked.
func TestPeople(t *testing.T) {
	peaks := map[string]any{"media_type": "tv", "id": 603, "name": "Twin Peaks", "original_language": "en", "first_air_date": "1990-04-08", "vote_count": 10, "poster_path": "/tv.jpg"}
	matrix := map[string]any{"media_type": "movie", "id": 603, "title": "Matrix", "original_language": "ja", "release_date": "1999-03-30", "vote_count": 5, "department": "Directing", "job": "Director"}
	person := map[string]any{"id": 7, "name": "Somebody", "known_for_department": "Directing", "known_for": []any{peaks, matrix},
		"combined_credits": map[string]any{"cast": []any{peaks}, "crew": []any{matrix}}}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search/person":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{person}, "total_pages": 1})
		case r.URL.Path == "/person/7" && r.URL.Query().Get("append_to_response") == "combined_credits":
			_ = json.NewEncoder(w).Encode(person)
		case r.URL.Path == "/person/7/external_ids":
			_, _ = io.WriteString(w, `{"id":7,"imdb_id":null,"wikidata_id":"Q2263"}`)
		case r.URL.Path == "/person/9/external_ids":
			_, _ = io.WriteString(w, `{"id":9,"wikidata_id":null}`)
		case r.URL.Path == "/wikidata":
			_, _ = io.WriteString(w, `{"entities":{"Q2263":{"sitelinks":{"enwiki":{"title":"Some Body"}}}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	old, oldWiki := tmdb.APIBase, wikipedia.API
	tmdb.APIBase, wikipedia.API = fake.URL, fake.URL+"/wikidata"
	t.Cleanup(func() { tmdb.APIBase, wikipedia.API = old, oldWiki; fake.Close() })
	srv, st := newServer(t, false)
	s := st.Settings()
	s.TMDBKey, s.Language = "key", "en-US"
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMovie(model.Movie{TmdbID: 603, Title: "Matrix", Year: 1999, Status: model.StatusWanted}); err != nil {
		t.Fatal(err)
	}
	c := client(t, srv)
	if resp, body := c.do("GET", "/api/people?q=some", "", nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, `"job":"Directing"`) || !strings.Contains(body, `"knownFor":["Twin Peaks","Matrix"]`) {
		t.Errorf("search: %d %s", resp.StatusCode, body)
	}
	if _, body := c.do("GET", "/api/people?q=", "", nil); !strings.Contains(body, `"results":[]`) {
		t.Errorf("nothing searched: %s", body)
	}
	var p struct {
		Name, Job string
		Groups    []struct {
			Key, Title string
			Items      []struct {
				Title, Kind, Role     string
				InLibrary, PosterWait bool
			}
		}
	}
	_, body := c.do("GET", "/api/people/7", "", nil)
	if err := json.Unmarshal([]byte(body), &p); err != nil || len(p.Groups) != 2 || p.Name != "Somebody" || p.Job != "Directing" {
		t.Fatalf("%v: %s", err, body)
	}
	if x := p.Groups[0].Items[0]; x.Title != "Matrix" || x.Kind != "movie" || x.Role != "Director" || !x.InLibrary || !x.PosterWait {
		t.Errorf("film %+v", x)
	}
	if x := p.Groups[1].Items[0]; x.Title != "Twin Peaks" || x.Kind != "tv" || x.Role != "Acting" || x.InLibrary || x.PosterWait {
		t.Errorf("series %+v", x)
	}
	if resp, body := c.do("GET", "/api/people/8", "", nil); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "not found on TMDB") {
		t.Errorf("nobody: %d %s", resp.StatusCode, body)
	}
	for id, want := range map[string]string{"7": `{"url":"https://en.wikipedia.org/wiki/Some_Body"}`, "9": `{"url":""}`} {
		if _, body := c.do("GET", "/api/people/"+id+"/wikipedia", "", nil); strings.TrimSpace(body) != want {
			t.Errorf("Wikipedia, %s: %s", id, body)
		}
	}
}
