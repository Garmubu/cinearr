// Package tmdbtest is a fake TMDB with thousands of films and series, whose
// lists are filtered, ordered and cut into pages as those of TMDB, for the
// tests of the pages of the genres.
package tmdbtest

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	PageTitles = 20
	LastPage   = 500 // TMDB refuses the next ones
)

// Title is a film or a series.
type Title struct {
	ID         int
	Name       string
	Date       string // of the release, or of the first episode; "" when it is not known
	Genres     []int
	Votes      int
	Rating     float64
	Popularity float64
	Adult      bool
}

// TMDB answers /discover, /genre/…/list, and the pages of its films, with their
// credits, and of the people. Any title has a poster in its original language, the
// Japanese for one out of two.
type TMDB struct {
	Films, Series []Title
	// Answer is asked before each request: it may answer in its place.
	Answer func(w http.ResponseWriter, r *http.Request) (done bool)

	mu    sync.Mutex
	asked []*url.URL
	found map[string][]Title // by search
}

// Asked returns the requests received since the last call.
func (f *TMDB) Asked() []*url.URL {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

// Forget takes the changes of the titles into account in the searches already made.
func (f *TMDB) Forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.found = nil
}

// Names of the genres of TMDB, in English.
var (
	FilmGenres = map[int]string{12: "Adventure", 14: "Fantasy", 16: "Animation", 18: "Drama", 27: "Horror", 28: "Action", 35: "Comedy", 36: "History", 37: "Western",
		53: "Thriller", 80: "Crime", 99: "Documentary", 878: "Science Fiction", 9648: "Mystery", 10402: "Music", 10749: "Romance", 10751: "Family", 10752: "War", 10770: "TV Movie"}
	SeriesGenres = map[int]string{16: "Animation", 18: "Drama", 35: "Comedy", 37: "Western", 80: "Crime", 99: "Documentary", 9648: "Mystery", 10751: "Family", 10759: "Action & Adventure",
		10762: "Kids", 10763: "News", 10764: "Reality", 10765: "Sci-Fi & Fantasy", 10766: "Soap", 10767: "Talk", 10768: "War & Politics"}
)

func (f *TMDB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL)
	f.mu.Unlock()
	if f.Answer != nil && f.Answer(w, r) {
		return
	}
	switch path := r.URL.Path; {
	case path == "/genre/movie/list", path == "/genre/tv/list":
		var genres []map[string]any
		names := FilmGenres
		if path == "/genre/tv/list" {
			names = SeriesGenres
		}
		for id, n := range names {
			genres = append(genres, map[string]any{"id": id, "name": n})
		}
		answer(w, map[string]any{"genres": genres})
	case path == "/discover/movie":
		f.discover(w, r.URL.Query(), f.Films, "primary_release_date")
	case path == "/discover/tv":
		f.discover(w, r.URL.Query(), f.Series, "first_air_date")
	case strings.HasSuffix(path, "/images"):
		id := strings.Split(path, "/")[2]
		answer(w, map[string]any{"posters": []map[string]any{{"file_path": "/ja-" + id + ".jpg", "iso_639_1": "ja"}}})
	default:
		id, film := strings.CutPrefix(path, "/movie/")
		if i := slices.IndexFunc(f.Films, func(t Title) bool { return t.ID == number(id) }); film && i >= 0 {
			film := f.Films[i].json()
			film["credits"] = Credits(f.Films[i].ID)
			answer(w, film)
			return
		}
		if id, person := strings.CutPrefix(path, "/person/"); person && number(id) > 0 {
			answer(w, map[string]any{"id": number(id), "name": "Person " + id, "combined_credits": map[string]any{}})
			return
		}
		http.NotFound(w, r)
	}
}

func answer(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

// discover answers a search. A parameter it does not know, or a value that
// makes no sense, is an error: TMDB would leave it aside without a word.
func (f *TMDB) discover(w http.ResponseWriter, q url.Values, titles []Title, date string) {
	refuse := func(why string) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		answer(w, map[string]any{"status_message": why})
	}
	page := 1
	if q.Has("page") {
		if page = number(q.Get("page")); page < 1 || page > LastPage {
			refuse("Invalid page: Pages start at 1 and max at 500.")
			return
		}
		q.Del("page")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	search := date + "?" + q.Encode()
	list, known := f.found[search]
	if !known {
		var err error
		if list, err = find(slices.Clone(titles), q, date); err != nil {
			refuse(err.Error())
			return
		}
		if f.found == nil {
			f.found = map[string][]Title{}
		}
		f.found[search] = list
	}
	results := []map[string]any{}
	for _, t := range list[min((page-1)*PageTitles, len(list)):min(page*PageTitles, len(list))] {
		results = append(results, t.json())
	}
	answer(w, map[string]any{"results": results, "page": page, "total_pages": (len(list) + PageTitles - 1) / PageTitles, "total_results": len(list)})
}

func (t Title) json() map[string]any {
	return map[string]any{"id": t.ID, "title": t.Name, "name": t.Name, "release_date": t.Date, "first_air_date": t.Date,
		"original_language": []string{"en", "ja"}[t.ID%2], "poster_path": fmt.Sprintf("/en-%d.jpg", t.ID),
		"genre_ids": t.Genres, "vote_average": t.Rating, "vote_count": t.Votes, "popularity": t.Popularity, "adult": t.Adult}
}

// The people of the films, by trade: their numbers start there. A novelist wrote
// the book, not the film.
const (
	Actors    = 1000000
	Directors = 2000000
	Composers = 3000000
	Writers   = 4000000
	Novelists = 5000000
)

// Credits are the people of a film: the same ones each time, some of them in many
// films. One out of seven has no portrait, and some actors direct a film.
func Credits(film int) map[string]any {
	r := rand.New(rand.NewPCG(uint64(film), 3))
	someone := func(trade, pool int, more map[string]any) map[string]any {
		u := r.Float64()
		n := trade + int(float64(pool)*u*u)
		more["id"], more["name"] = n, fmt.Sprintf("Person %d", n)
		more["known_for_department"] = map[int]string{Actors: "Acting", Directors: "Directing", Composers: "Sound", Writers: "Writing", Novelists: "Writing"}[trade]
		if n%7 > 0 {
			more["profile_path"] = fmt.Sprintf("/person-%d.jpg", n)
		}
		return more
	}
	var cast, crew []map[string]any
	for i := range 6 {
		cast = append(cast, someone(Actors, 5000, map[string]any{"order": i}))
	}
	crew = append(crew, someone(Directors, 3000, map[string]any{"job": "Director"}), someone(Composers, 2500, map[string]any{"job": "Original Music Composer"}),
		someone(Writers, 4000, map[string]any{"job": "Screenplay"}), someone(Novelists, 100, map[string]any{"job": "Novel"}))
	if film%9 == 0 {
		crew = append(crew, someone(Actors, 5000, map[string]any{"job": "Director"}))
	}
	return map[string]any{"cast": cast, "crew": crew}
}

func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// find returns the titles of a search, in its order.
func find(list []Title, q url.Values, date string) ([]Title, error) {
	having := func(ids string, sep string) func(Title) bool {
		return func(t Title) bool {
			return slices.ContainsFunc(strings.Split(ids, sep), func(id string) bool { return slices.Contains(t.Genres, number(id)) })
		}
	}
	keep := func(ok func(Title) bool) { list = slices.DeleteFunc(list, func(t Title) bool { return !ok(t) }) }
	order := "popularity.desc"
	for name, v := range q {
		switch s := v[0]; name {
		case "language", "api_key", "include_adult":
		case "sort_by":
			order = s
		case "with_genres":
			keep(having(s, "|"))
		case "without_genres":
			in := having(s, ",")
			keep(func(t Title) bool { return !in(t) })
		case "vote_count.gte":
			keep(func(t Title) bool { return t.Votes >= number(s) })
		case date + ".gte", "air_date.gte": // a series has one episode here
			keep(func(t Title) bool { return t.Date != "" && t.Date >= s })
		case date + ".lte", "air_date.lte":
			keep(func(t Title) bool { return t.Date != "" && t.Date <= s })
		default:
			return nil, errors.New("unknown parameter: " + name)
		}
	}
	by := map[string]func(a, b Title) int{
		"popularity.desc":   func(a, b Title) int { return cmp.Compare(b.Popularity, a.Popularity) },
		"vote_average.desc": func(a, b Title) int { return cmp.Compare(b.Rating, a.Rating) },
		"vote_count.desc":   func(a, b Title) int { return cmp.Compare(b.Votes, a.Votes) },
		date + ".asc":       func(a, b Title) int { return cmp.Compare(a.Date, b.Date) },
	}[order]
	if by == nil {
		return nil, errors.New("unknown order: " + order)
	}
	slices.SortStableFunc(list, by)
	return slices.Clone(list), nil // without the place of those left out
}

// Make returns the titles of a genre over years, until two months after now:
// perMonth of them each month on average, with any number of votes. first is
// the number of the first one.
func Make(first int, genres []int, perMonth float64, years int, now time.Time) []Title {
	r := rand.New(rand.NewPCG(uint64(first), 1))
	from := now.AddDate(-years, 0, 0)
	days := int(now.AddDate(0, 2, 0).Sub(from).Hours() / 24)
	var out []Title
	for i := range int(perMonth * float64(days) / 30.4) {
		date := from.AddDate(0, 0, r.IntN(days))
		out = append(out, Title{ID: first + i, Name: fmt.Sprintf("Title %d", first+i), Date: date.Format("2006-01-02"), Genres: genres,
			Votes: int(5 * r.ExpFloat64() * r.ExpFloat64() * 100), Rating: float64(r.IntN(100)) / 10, Popularity: 100 * r.ExpFloat64()})
	}
	return out
}
