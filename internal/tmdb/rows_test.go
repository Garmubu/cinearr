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

// The searches of each row, from the strictest to the widest.
func TestDiscoverSteps(t *testing.T) {
	action, anim := movieRowDefs[1], movieRowDefs[2]
	steps := discoverSteps(action, false, "trending", rowsNow)
	if len(steps) != 4 {
		t.Fatalf("films trending: %d searches", len(steps))
	}
	for k, v := range map[string]string{"with_genres": "28|12", "without_genres": "16,99", "sort_by": "popularity.desc", "include_adult": "false",
		"primary_release_date.gte": "2026-09-28", "primary_release_date.lte": "2026-11-28", "vote_count.gte": "20"} {
		if steps[0].Get(k) != v {
			t.Errorf("films trending %s = %q, want %q", k, steps[0].Get(k), v)
		}
	}
	if q := steps[1]; q.Get("primary_release_date.gte") != "2026-05-28" || q.Get("vote_count.gte") != "10" {
		t.Errorf("films trending, second search: %v", q)
	}
	if q := steps[2]; q.Get("primary_release_date.gte") != "2025-11-28" || q.Has("vote_count.gte") {
		t.Errorf("films trending, third search: %v", q)
	}
	if q := steps[3]; q.Has("primary_release_date.gte") || q.Get("primary_release_date.lte") != "2026-11-28" || q.Has("vote_count.gte") || q.Get("with_genres") != "28|12" {
		t.Errorf("films trending, last search: %v", q)
	}
	steps = discoverSteps(anim, false, "popular", rowsNow)
	if len(steps) != 3 || steps[0].Get("with_genres") != "16" || steps[0].Has("without_genres") || steps[0].Get("vote_count.gte") != "500" ||
		steps[0].Has("primary_release_date.gte") || steps[1].Get("vote_count.gte") != "100" || steps[2].Has("vote_count.gte") {
		t.Errorf("films popular animation: %v", steps)
	}
	steps = discoverSteps(tvRowDefs[4], true, "trending", rowsNow)
	if q := steps[0]; q.Get("with_genres") != "10765" || q.Get("air_date.gte") != "2026-09-28" || q.Get("air_date.lte") != "2026-11-28" || q.Has("primary_release_date.gte") {
		t.Errorf("series trending sci-fi: %v", q)
	}
	if q := steps[len(steps)-1]; q.Get("first_air_date.lte") != "2026-11-28" || q.Has("air_date.gte") {
		t.Errorf("series trending sci-fi, last search: %v", q)
	}
	steps = discoverSteps(tvRowDefs[5], true, "popular", rowsNow)
	if steps[0].Get("vote_count.gte") != "200" || steps[0].Get("without_genres") != "16,99" || steps[1].Get("vote_count.gte") != "50" {
		t.Errorf("series popular family: %v", steps)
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

// fakeDiscover answers /discover for each genre on its own. Every genre
// shares titles 500-514 with the others. Recent titles (a date in the
// search): 6 per page on 2 pages for action, 3 in all for horror (too few),
// 20 for the other genres; without a date, 20 per page. Page 1 of comedy
// holds a title not released yet.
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
		item := func(id int, date string) map[string]any {
			return map[string]any{"id": id, "title": fmt.Sprint("T", id), "release_date": date}
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/genre/"):
			_, _ = w.Write([]byte(`{"genres":[{"id":16,"name":"Animation"},{"id":35,"name":"Comédie"},{"id":14,"name":"Fantastique"},{"id":27,"name":"Horreur"},{"id":53,"name":"Thriller"}]}`))
		case strings.HasPrefix(r.URL.Path, "/trending/"):
			var res []map[string]any
			for i := 1; i <= 20; i++ {
				res = append(res, item(9000+i, "2026-11-01"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": res, "total_pages": 1})
		case strings.HasPrefix(r.URL.Path, "/discover/"):
			genre, _ := strconv.Atoi(strings.Split(q.Get("with_genres"), "|")[0])
			res := []map[string]any{}
			pages := 5
			recent := q.Has("primary_release_date.gte")
			count := 20
			switch {
			case recent && genre == 28:
				count, pages = 6, 2
			case recent && genre == 27:
				count, pages = 3, 1
			}
			for i := 0; i < count; i++ {
				id := genre*1000 + page*100 + i
				if page == 1 && i < 2 {
					id = 500 + i // shared by every genre
				}
				date := "2026-10-01"
				if !recent {
					id += 50
					date = "2001-01-01"
				}
				if genre == 35 && page == 1 && i == 2 {
					date = "2099-01-01"
				}
				res = append(res, item(id, date))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": res, "total_pages": pages})
		default:
			http.NotFound(w, r)
		}
	}))
}

// Every row is its own search and holds ten titles, completed with wider
// searches when needed; the rows are kept six hours per language.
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
	byKey := map[string][]Summary{}
	for _, r := range rows {
		byKey[r.Key] = r.Items
		if r.Error != "" || len(r.Items) != RowSize {
			t.Errorf("%s: %d titles, error %q", r.Key, len(r.Items), r.Error)
		}
		ids := map[int]bool{}
		for _, s := range r.Items {
			if ids[s.ID] {
				t.Errorf("%s: title %d twice", r.Key, s.ID)
			}
			ids[s.ID] = true
			if !s.Released(rowsNow) {
				t.Errorf("%s: %d not released", r.Key, s.ID)
			}
		}
	}
	// a title of several genres is in each of their rows
	for _, k := range []string{"action", "animation", "comedy", "fantasy", "thriller"} {
		if byKey[k][0].ID != 500 {
			t.Errorf("%s starts with %d, want the shared title 500", k, byKey[k][0].ID)
		}
	}
	// action: the second page of the recent titles completes the row
	if got := byKey["action"][9].ID; got != 28000+200+3 {
		t.Errorf("action ends with %d", got)
	}
	// horror: 3 recent titles, then the widest search (without a date)
	if h := byKey["horror"]; h[2].ID != 27000+100+2 || h[3].ID != 550 {
		t.Errorf("horror: %v", h)
	}
	mu.Lock()
	n := len(calls)
	mu.Unlock()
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
