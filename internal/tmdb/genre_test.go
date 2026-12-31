package tmdb

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"cinearr/internal/tmdb/tmdbtest"
)

var genreNow = time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)

// newCatalogue is a TMDB with genres of every kind: thousands of titles
// (horror: more than TMDB gives), a few ones each year (western), long gaps
// (TV movie), and a genre that ended long ago (war).
func newCatalogue(t *testing.T) *tmdbtest.TMDB {
	f := &tmdbtest.TMDB{}
	add := func(list *[]tmdbtest.Title, genres []int, perMonth float64, years int, now time.Time) {
		*list = append(*list, tmdbtest.Make(100000*(len(*list)/100000+1)+len(genres), genres, perMonth, years, now)...)
	}
	add(&f.Films, []int{27}, 60, 15, genreNow)
	add(&f.Films, []int{18}, 25, 8, genreNow)
	add(&f.Films, []int{18, 16}, 3, 20, genreNow) // animated dramas: in the row of animation only
	add(&f.Films, []int{37}, 0.8, 90, genreNow)
	add(&f.Films, []int{10770}, 0.1, 60, genreNow)
	add(&f.Films, []int{10752}, 2, 10, genreNow.AddDate(-40, 0, 0))
	add(&f.Films, []int{99}, 10, 10, genreNow)
	for i := range f.Films {
		f.Films[i].ID = i + 1 // each its own
		f.Films[i].Adult = i%50 == 0
	}
	// the first films ever: nothing before them, and years without any
	f.Films = append(f.Films, tmdbtest.Title{ID: 90001, Name: "First western", Date: "1903-12-07", Genres: []int{37}, Votes: 300, Rating: 7},
		tmdbtest.Title{ID: 90002, Name: "No date", Genres: []int{37}, Votes: 5000, Rating: 9.9, Popularity: 999},
		tmdbtest.Title{ID: 90003, Name: "Next year", Date: "2027-02-01", Genres: []int{37}, Votes: 5000, Rating: 9.9, Popularity: 999},
		tmdbtest.Title{ID: 90004, Name: "Today", Date: "2026-12-31", Genres: []int{37}, Votes: 20, Rating: 5})
	add(&f.Series, []int{18}, 20, 8, genreNow)
	add(&f.Series, []int{10767}, 0.2, 40, genreNow)
	for i := range f.Series {
		f.Series[i].ID = i + 1
	}
	useServer(t, httptest.NewServer(f))
	return f
}

// all reads every part of a genre.
func all(t *testing.T, c *Client, tv bool, key, order string) (ids []int) {
	t.Helper()
	next := ""
	for range 2000 {
		p, err := c.Genre(context.Background(), tv, key, order, next, genreNow)
		if err != nil {
			t.Fatalf("%s by %s, part %q: %v", key, order, next, err)
		}
		for _, s := range p.Items {
			ids = append(ids, s.ID)
		}
		if next = p.Next; next == "" {
			return ids
		}
	}
	t.Fatalf("%s by %s: no end", key, order)
	return nil
}

// searches counts the searches asked since the last call.
func searches(f *tmdbtest.TMDB) (n int) {
	for _, u := range f.Asked() {
		if strings.HasPrefix(u.Path, "/discover/") {
			n++
		}
	}
	return n
}

// want is what the page of a genre lists, worked out from the titles.
func want(titles []tmdbtest.Title, genre, votes int, order string) (ids []int) {
	list := slices.DeleteFunc(slices.Clone(titles), func(t tmdbtest.Title) bool {
		other := genre != 16 && genre != 99 && (slices.Contains(t.Genres, 16) || slices.Contains(t.Genres, 99))
		return !slices.Contains(t.Genres, genre) || other || t.Date == "" || t.Date > "2026-12-31" || t.Votes < votes
	})
	switch order {
	case ByPopularity:
		slices.SortStableFunc(list, func(a, b tmdbtest.Title) int { return cmp.Compare(b.Popularity, a.Popularity) })
	case ByRating:
		slices.SortStableFunc(list, func(a, b tmdbtest.Title) int { return cmp.Compare(b.Rating, a.Rating) })
	case ByDate: // the twenty titles of each month with the most votes, the last ones first
		slices.SortStableFunc(list, func(a, b tmdbtest.Title) int { return cmp.Compare(b.Votes, a.Votes) })
		months := map[string][]tmdbtest.Title{}
		for _, t := range list {
			if m := t.Date[:7]; len(months[m]) < 20 {
				months[m] = append(months[m], t)
			}
		}
		list = nil
		for _, m := range months {
			list = append(list, m...)
		}
		slices.SortStableFunc(list, func(a, b tmdbtest.Title) int {
			return cmp.Or(cmp.Compare(b.Date, a.Date), cmp.Compare(b.Votes, a.Votes), cmp.Compare(a.ID, b.ID))
		})
	}
	if order != ByDate && len(list) > tmdbtest.LastPage*tmdbtest.PageTitles {
		list = list[:tmdbtest.LastPage*tmdbtest.PageTitles]
	}
	for _, t := range list {
		if !t.Adult {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// Each order gives all the titles it should, once each, whatever the number
// of titles of the genre, and never asks for a page that TMDB refuses.
func TestGenreOrders(t *testing.T) {
	f := newCatalogue(t)
	for _, x := range []struct {
		tv       bool
		key      string
		genre    int
		rating   int // least votes by rating
		requests int // most requests by date
	}{
		{false, "horror", 27, 1000, 190}, {false, "drama", 18, 1000, 110}, {false, "western", 37, 1000, 75}, {false, "tvmovie", 10770, 500, 12},
		{false, "war", 10752, 1000, 40}, {false, "documentary", 99, 500, 130}, {false, "animation", 16, 1000, 90},
		{true, "drama", 18, 200, 110}, {true, "talk", 10767, 200, 12},
	} {
		titles := f.Films
		if x.tv {
			titles = f.Series
		}
		c := New("key", "en-US")
		for order, votes := range map[string]int{ByPopularity: 0, ByRating: x.rating, ByDate: 20} {
			f.Asked()
			got := all(t, c, x.tv, x.key, order)
			expected := want(titles, x.genre, votes, order)
			if !slices.Equal(got, expected) || len(expected) == 0 {
				t.Errorf("%s by %s, series %v: %d titles, want %d; %.80s, want %.80s", x.key, order, x.tv, len(got), len(expected), fmt.Sprint(got), fmt.Sprint(expected))
			}
			n := searches(f)
			if most := map[bool]int{true: x.requests, false: tmdbtest.LastPage}[order == ByDate]; n > most {
				t.Errorf("%s by %s, series %v: %d requests for %d titles", x.key, order, x.tv, n, len(got))
			}
		}
	}
}

// The first part of a genre with few titles does not wait through its empty
// months, and the end of a genre is known at once.
func TestGenreDateRequests(t *testing.T) {
	f := newCatalogue(t)
	c := New("key", "en-US")
	for key, most := range map[string]int{"horror": 2, "western": 6, "tvmovie": 8} {
		f.Asked()
		p, err := c.Genre(context.Background(), false, key, ByDate, "", genreNow)
		if n := searches(f); err != nil || n > most || len(p.Items) == 0 {
			t.Errorf("%s: %d titles in %d requests, %v", key, len(p.Items), n, err)
		}
	}
	// a genre without any title, and one whose titles are all to come
	f.Films = append(f.Films, tmdbtest.Title{ID: 95000, Date: "2027-01-15", Genres: []int{10402}, Votes: 5000})
	for _, key := range []string{"scifi", "music"} {
		for _, order := range []string{ByPopularity, ByRating, ByDate} {
			if p, err := c.Genre(context.Background(), false, key, order, "", genreNow); err != nil || len(p.Items) != 0 || p.Items == nil || p.Next != "" {
				t.Errorf("%s by %s: %+v, %v", key, order, p, err)
			}
		}
	}
}

// The titles marked as adult are shown with the setting only; the name of
// the genre follows the language.
func TestGenreSettings(t *testing.T) {
	f := newCatalogue(t)
	marked := func(c *Client) (n int) {
		ids := all(t, c, false, "documentary", ByRating)
		for _, x := range f.Films {
			if x.Adult && slices.Contains(ids, x.ID) {
				n++
			}
		}
		return n
	}
	if hidden, shown := marked(New("key", "en-US")), marked(New("key", "en-US").ShowAdult(true)); hidden != 0 || shown == 0 {
		t.Errorf("%d titles marked as adult, %d with the setting", hidden, shown)
	}
	for _, u := range f.Asked() {
		if strings.HasPrefix(u.Path, "/discover") && !u.Query().Has("include_adult") {
			t.Error(u)
		}
	}
	for key, title := range map[string]string{"action": "Action & Adventure", "scifi": "Science Fiction", "history": "History"} {
		if p, err := New("key", "en-US").Genre(context.Background(), false, key, "", "", genreNow); err != nil || p.Title != title {
			t.Errorf("%s: %+v, %v", key, p, err)
		}
	}
}

// What the address of the page may hold.
func TestGenreInvalid(t *testing.T) {
	newCatalogue(t)
	c := New("key", "en-US")
	now := int(monthOf(genreNow))
	for _, x := range [][3]string{{"top", ByPopularity, ""}, {"", ByPopularity, ""}, {"soap", ByPopularity, ""}, {"drama", ByDate, "x"}, {"drama", ByDate, "1:2"},
		{"drama", ByDate, fmt.Sprintf("%d:%d:1", now+1, now-5)}, {"drama", ByDate, fmt.Sprintf("%d:%d:1", now-5, now)}, {"drama", ByDate, fmt.Sprintf("%d:-1:1", now)},
		{"drama", ByDate, fmt.Sprintf("%d:%d:0", now, now-5)}, {"drama", ByDate, fmt.Sprintf("%d:%d:100000", now, now-5)}} {
		if p, err := c.Genre(context.Background(), false, x[0], x[1], x[2], genreNow); err == nil {
			t.Errorf("%q: %+v", x, p)
		}
	}
	for _, part := range []string{"501", "100000"} { // TMDB is not asked
		if p, err := c.Genre(context.Background(), false, "drama", ByPopularity, part, genreNow); err != nil || len(p.Items) != 0 || p.Next != "" {
			t.Errorf("page %s: %+v, %v", part, p, err)
		}
	}
}

// An error of TMDB loses nothing: the same part is asked again. A page that
// is left stops its requests.
func TestGenreErrors(t *testing.T) {
	f := newCatalogue(t)
	c := New("key", "en-US")
	first, err := c.Genre(context.Background(), false, "western", ByDate, "", genreNow)
	if err != nil {
		t.Fatal(err)
	}
	down := true
	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if down {
			w.WriteHeader(http.StatusBadGateway)
		}
		return down
	}
	if p, err := c.Genre(context.Background(), false, "western", ByDate, first.Next, genreNow); err == nil {
		t.Errorf("TMDB down: %+v", p)
	}
	down = false
	if p, err := c.Genre(context.Background(), false, "western", ByDate, first.Next, genreNow); err != nil || len(p.Items) == 0 || p.Items[0].ReleaseDate > first.Items[len(first.Items)-1].ReleaseDate {
		t.Errorf("TMDB back: %+v, %v", p, err)
	}

	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		return true
	}
	f.Asked()
	ctx, leave := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, leave)
	start := time.Now()
	if _, err := c.Genre(ctx, false, "tvmovie", ByDate, "", genreNow); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("page left: %v after %s", err, time.Since(start))
	}
	if n := searches(f); n > 1 {
		t.Errorf("page left: %d requests", n)
	}
}

// The first rows and their posters are asked before the other rows, whose
// own posters come last. They give way to what the user asks.
func TestDiscoverFirstRows(t *testing.T) {
	f := &tmdbtest.TMDB{}
	for id := range tmdbtest.FilmGenres {
		f.Films = append(f.Films, tmdbtest.Make(1000000+1000*id, []int{id}, 3, 3, genreNow)...)
	}
	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/trending/movie/week" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return true
		}
		time.Sleep(3 * time.Millisecond)
		return false
	}
	useServer(t, httptest.NewServer(f))
	d := openDiscover(t, t.TempDir()+"/discover.json")
	c := New("key", "en-US")
	tab := Tab{"movie", "popular"}
	rows, more, err := d.Rows(context.Background(), c, tab)
	if err != nil || !more || len(rows) != firstRows {
		t.Fatalf("%d rows, more %v, %v", len(rows), more, err)
	}
	others, err := d.Rest(context.Background(), c, tab)
	if err != nil || len(rows)+len(others) != 18 {
		t.Fatalf("%d other rows, %v", len(others), err)
	}
	settled(t, d)
	kind := func(u *url.URL) string {
		if strings.HasPrefix(u.Path, "/genre") {
			return ""
		}
		first := false
		if strings.HasSuffix(u.Path, "/images") {
			id, _ := strconv.Atoi(strings.Split(u.Path, "/")[2])
			for _, r := range rows {
				first = first || slices.ContainsFunc(r.Items, func(s Summary) bool { return s.ID == id })
			}
			return map[bool]string{true: "2 posters", false: "4 other posters"}[first]
		}
		for _, def := range rowDefs(false, "popular")[:firstRows] {
			first = first || def.query().Get("with_genres") == u.Query().Get("with_genres")
		}
		return map[bool]string{true: "1 rows", false: "3 other rows"}[first]
	}
	var order []string
	for _, u := range f.Asked() {
		if k := kind(u); k != "" && (len(order) == 0 || order[len(order)-1] != k) {
			order = append(order, k)
		}
	}
	if !slices.Equal(order, []string{"1 rows", "2 posters", "3 other rows", "4 other posters"}) {
		t.Errorf("order of the requests: %q", order)
	}
	// everything is there at the next visit
	if rows, more, err := d.Rows(context.Background(), c, tab); err != nil || !more || len(rows) != firstRows || rows[0].Key != "action" {
		t.Errorf("next visit: %d rows, more %v, %v", len(rows), more, err)
	}
	if rest, err := d.Rest(context.Background(), c, tab); err != nil || len(rest) != 11 || rest[10].Key != "tvmovie" || rest[10].Title != "TV Movie" || len(rest[10].Items) != RowSize {
		t.Errorf("next visit: %+v, %v", rest, err)
	}
	if n := len(f.Asked()); n != 0 {
		t.Errorf("next visit: %d requests", n)
	}
	// the people have no other rows
	if rest, err := d.Rest(context.Background(), New("", ""), Tab{"person", "popular"}); err != nil || len(rest) != 0 {
		t.Errorf("without a key: %+v, %v", rest, err)
	}
}
