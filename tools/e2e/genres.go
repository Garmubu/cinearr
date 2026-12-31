package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"cinearr/internal/tmdb/tmdbtest"
)

// genresTMDB is the TMDB of genre_ui.py: genres of all sizes, from a few titles
// to more than TMDB gives. /_asked gives the requests since the last call,
// /_down?on=1 stops the answers until on=0, /_slow?ms= delays them, and
// /_again?page=N makes the page N of any list give the titles of the first one, as
// if the order had changed meanwhile.
func genresTMDB() http.Handler {
	now := time.Now()
	f := &tmdbtest.TMDB{}
	n := 1
	add := func(list *[]tmdbtest.Title, genre int, perMonth float64, years int) {
		*list = append(*list, tmdbtest.Make(n, []int{genre}, perMonth, years, now)...)
		n += 100000
	}
	for _, genre := range slices.Sorted(maps.Keys(tmdbtest.FilmGenres)) {
		if genre != 27 && genre != 37 && genre != 99 {
			add(&f.Films, genre, 4, 6)
		}
	}
	n = 20000001
	add(&f.Films, 27, 60, 20)
	add(&f.Films, 37, 0.7, 90)
	add(&f.Films, 99, 40, 10)
	for i := range f.Films {
		f.Films[i].Adult = i%97 == 0
	}
	for _, genre := range slices.Sorted(maps.Keys(tmdbtest.SeriesGenres)) {
		add(&f.Series, genre, 6, 10)
	}
	var down, again, slow atomic.Int64
	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		time.Sleep(time.Duration(slow.Load()) * time.Millisecond)
		if down.Load() == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		if q := r.URL.Query(); q.Get("page") != "" && q.Get("page") == strconv.FormatInt(again.Load(), 10) {
			q.Set("page", "1")
			first := r.Clone(r.Context())
			first.URL.RawQuery = q.Encode()
			f.ServeHTTP(w, first)
			return true
		}
		return false
	}
	set := func(v *atomic.Int64, name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			n, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
			v.Store(n)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/_down", set(&down, "on"))
	mux.HandleFunc("/_slow", set(&slow, "ms"))
	mux.HandleFunc("/_again", set(&again, "page"))
	mux.HandleFunc("/_asked", func(w http.ResponseWriter, r *http.Request) {
		out := []string{}
		for _, u := range f.Asked() {
			out = append(out, u.RequestURI())
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/trending/", func(w http.ResponseWriter, r *http.Request) { // the week: nothing
		_, _ = w.Write([]byte(`{"results":[],"total_pages":1}`))
	})
	mux.Handle("/", f)
	return mux
}
