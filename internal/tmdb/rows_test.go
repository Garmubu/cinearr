package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var rowsNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

// The parameters of /discover for each row and each tab.
func TestDiscoverQuery(t *testing.T) {
	action, anim := movieRowDefs[1], movieRowDefs[2]
	q := discoverQuery(action, false, "trending", rowsNow)
	for k, v := range map[string]string{"with_genres": "28|12", "without_genres": "16,99", "sort_by": "popularity.desc", "include_adult": "false",
		"primary_release_date.gte": "2026-09-28", "primary_release_date.lte": "2026-11-28", "vote_count.gte": "20"} {
		if q.Get(k) != v {
			t.Errorf("films trending %s = %q, want %q", k, q.Get(k), v)
		}
	}
	if q := discoverQuery(anim, false, "popular", rowsNow); q.Get("with_genres") != "16" || q.Get("without_genres") != "" || q.Get("vote_count.gte") != "500" || q.Get("primary_release_date.gte") != "" {
		t.Errorf("films popular animation: %v", q)
	}
	q = discoverQuery(tvRowDefs[4], true, "trending", rowsNow)
	if q.Get("with_genres") != "10765" || q.Get("air_date.gte") != "2026-09-28" || q.Get("air_date.lte") != "2026-11-28" || q.Get("primary_release_date.gte") != "" {
		t.Errorf("series trending sci-fi: %v", q)
	}
	if q := discoverQuery(tvRowDefs[5], true, "popular", rowsNow); q.Get("vote_count.gte") != "200" || q.Get("without_genres") != "16,99" {
		t.Errorf("series popular family: %v", q)
	}
	if n := len(rowDefs(false, "trending")); n != 7 {
		t.Errorf("films trending: %d rows", n)
	}
	if n := len(rowDefs(false, "popular")); n != 6 {
		t.Errorf("films popular: %d rows", n)
	}
	if n, m := len(rowDefs(true, "trending")), len(rowDefs(true, "popular")); n != 6 || m != 5 {
		t.Errorf("series: %d and %d rows", n, m)
	}
}

// A title listed by several genre rows stays in the row of its first genre,
// else in the first row listing it.
func TestAssignRows(t *testing.T) {
	defs := movieRowDefs[1:] // action, animation, comedy, fantasy, horror, thriller
	s := func(id int, genres ...int) Summary { return Summary{ID: id, GenreIDs: genres} }
	results := [][]Summary{
		{s(1, 28), s(2, 35, 28), s(3, 53, 28)}, // action
		{},                                     // animation
		{s(2, 35, 28), s(4, 35)},               // comedy
		{s(5, 18, 14)},                         // fantasy
		{},                                     // horror
		{s(3, 53, 28), s(5, 18, 14), s(6, 53)}, // thriller
	}
	kept := assignRows(defs, results)
	ids := func(l []Summary) string {
		var out []string
		for _, x := range l {
			out = append(out, strconv.Itoa(x.ID))
		}
		return strings.Join(out, ",")
	}
	want := []string{"1", "", "2,4", "5", "", "3,6"}
	for i := range defs {
		if got := ids(kept[i]); got != want[i] {
			t.Errorf("%s: %s, want %s", defs[i].key, got, want[i])
		}
	}
}

// fakeDiscover answers /discover with genres taken from with_genres: each
// row has its own titles, plus titles shared with other rows, and pages.
func fakeDiscover(t *testing.T, calls *[]string, mu *sync.Mutex) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls = append(*calls, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		if page == 0 {
			page = 1
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/genre/"):
			_, _ = w.Write([]byte(`{"genres":[{"id":16,"name":"Animation"},{"id":35,"name":"Comédie"},{"id":14,"name":"Fantastique"},{"id":27,"name":"Horreur"},{"id":53,"name":"Thriller"}]}`))
		case strings.HasPrefix(r.URL.Path, "/trending/"):
			var res []map[string]any
			for i := 1; i <= 20; i++ {
				res = append(res, map[string]any{"id": 9000 + i, "title": fmt.Sprint("Trend ", i), "release_date": "2026-11-01", "genre_ids": []int{28}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": res, "total_pages": 1})
		case strings.HasPrefix(r.URL.Path, "/discover/"):
			first, _ := strconv.Atoi(strings.Split(q.Get("with_genres"), "|")[0])
			var res []map[string]any
			for i := 0; i < 20; i++ {
				id := first*1000 + page*100 + i
				genres := []int{first}
				// the first 15 titles of page 1 are shared by every row (first genre: action)
				if page == 1 && i < 15 {
					id, genres = 500+i, []int{28, first}
				}
				res = append(res, map[string]any{"id": id, "title": fmt.Sprint("T", id), "release_date": "2025-01-01", "genre_ids": genres})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": res, "total_pages": 5})
		default:
			http.NotFound(w, r)
		}
	}))
}

// Every row holds ten titles of its own, numbered as TMDB ranks them; the
// rows are kept six hours per language.
func TestDiscoverRows(t *testing.T) {
	var calls []string
	var mu sync.Mutex
	srv := fakeDiscover(t, &calls, &mu)
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	c := New("key", "fr-FR")
	rows := c.DiscoverRows(context.Background(), false, "trending", rowsNow)
	if len(rows) != 7 || rows[0].Key != "top" || rows[1].Key != "action" || rows[2].Title != "Animation" || rows[3].Title != "Comédie" {
		t.Fatalf("rows: %+v", rows)
	}
	seen := map[int]string{}
	for _, r := range rows {
		if r.Error != "" || len(r.Items) != RowSize {
			t.Errorf("%s: %d titles, error %q", r.Key, len(r.Items), r.Error)
		}
		if r.Key == "top" {
			continue
		}
		for _, s := range r.Items {
			if other, dup := seen[s.ID]; dup {
				t.Errorf("title %d in %s and %s", s.ID, other, r.Key)
			}
			seen[s.ID] = r.Key
		}
	}
	// the shared titles (first genre: action) are only in the action row,
	// which shows the first ten of them
	for i := 0; i < 15; i++ {
		if want := map[bool]string{true: "action", false: ""}[i < 10]; seen[500+i] != want {
			t.Errorf("shared title %d in %q, want %q", 500+i, seen[500+i], want)
		}
	}
	mu.Lock()
	n := len(calls)
	var page2 int
	for _, c := range calls {
		if strings.Contains(c, "page=2") {
			page2++
		}
	}
	mu.Unlock()
	if page2 == 0 {
		t.Error("rows that lost titles were not completed with the next page")
	}
	// kept: no new request; another language asks again
	c.DiscoverRows(context.Background(), false, "trending", rowsNow.Add(time.Hour))
	mu.Lock()
	if len(calls) != n {
		t.Errorf("cached rows asked again: %d requests", len(calls)-n)
	}
	mu.Unlock()
	New("key", "en-US").DiscoverRows(context.Background(), false, "trending", rowsNow)
	mu.Lock()
	if len(calls) == n {
		t.Error("another language served from the cache")
	}
	mu.Unlock()
	// a failing TMDB: every row says so, nothing is kept
	srv.Close()
	rows = New("key", "de-DE").DiscoverRows(context.Background(), false, "popular", rowsNow)
	if len(rows) != 6 || rows[0].Error == "" {
		t.Fatalf("offline rows: %+v", rows)
	}
}
