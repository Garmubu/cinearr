package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"cinearr/internal/app"
	"cinearr/internal/model"
	"cinearr/internal/store"
)

// The films and series sent to the interface leave out their alternative
// titles; the library keeps them for the searches.
func TestLibraryWithoutAlternativeTitles(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{"Origen", "El origen", "盗梦空间"}
	_ = st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception", AlternativeTitles: titles})
	_ = st.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks", AlternativeTitles: titles})
	srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
	defer srv.Close()
	for _, path := range []string{"/api/movies", "/api/movies/27205", "/api/series/1920"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var v any
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &v) != nil {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
		if containsKey(v, "alternativeTitles") {
			t.Errorf("%s sends the alternative titles: %s", path, body)
		}
	}
	if m, _ := st.Movie(27205); len(m.AlternativeTitles) != 3 {
		t.Errorf("library lost the titles: %v", m.AlternativeTitles)
	}
}

func containsKey(v any, key string) bool {
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x[key]; ok {
			return true
		}
		for _, e := range x {
			if containsKey(e, key) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if containsKey(e, key) {
				return true
			}
		}
	}
	return false
}
