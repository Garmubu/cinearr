package main

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"cinearr/internal/tmdb/tmdbtest"
)

// genresTMDB is the TMDB of genre_ui.py and of people_ui.py: genres of all sizes,
// from a few titles to more than TMDB gives. /_asked gives the requests since the
// last call, /_down?on=1 stops the answers until on=0, /_slow?ms= delays them, and
// /_again?page=N makes the page N of any list give the titles of the first one, as
// if the order had changed meanwhile. /_week?on=1 gives films of the week, and
// /_pace the most requests received within ten seconds and at the same time.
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
	var down, again, slow, week atomic.Int64
	var pace struct {
		sync.Mutex
		times          []time.Time
		busy, together int
	}
	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		pace.Lock()
		pace.times = append(pace.times, time.Now())
		pace.busy++
		pace.together = max(pace.together, pace.busy)
		pace.Unlock()
		defer func() {
			pace.Lock()
			defer pace.Unlock()
			pace.busy--
		}()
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
	mux.HandleFunc("/_week", set(&week, "on"))
	mux.HandleFunc("/_pace", func(w http.ResponseWriter, r *http.Request) {
		pace.Lock()
		defer pace.Unlock()
		most, from := 0, 0
		for i, t := range pace.times {
			for t.Sub(pace.times[from]) >= 10*time.Second {
				from++
			}
			most = max(most, i-from+1)
		}
		_ = json.NewEncoder(w).Encode(map[string]int{"tenSeconds": most, "together": pace.together})
	})
	mux.HandleFunc("/trending/", func(w http.ResponseWriter, r *http.Request) { // the week: nothing, or dramas
		if week.Load() == 1 && r.URL.Path == "/trending/movie/week" {
			r.URL.Path, r.URL.RawQuery = "/discover/movie", "with_genres=18&page="+cmp.Or(r.URL.Query().Get("page"), "1")
			f.ServeHTTP(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"results":[],"total_pages":1}`))
	})
	mux.Handle("/", f)
	return mux
}
