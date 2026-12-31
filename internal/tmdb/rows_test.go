package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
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
	for k, v := range map[string]string{"with_genres": "28|12", "without_genres": "16,99", "sort_by": "popularity.desc",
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
	// a documentary may be animated: it is in both rows
	if q := discoverSteps(rowDef{genres: []int{99}}, false, "popular", rowsNow)[0]; q.Get("with_genres") != "99" || q.Has("without_genres") {
		t.Errorf("documentaries: %v", q)
	}
}

// Every genre of TMDB has its row, in both tabs, below those there were
// before: the numbers are those of /genre/movie/list and /genre/tv/list.
func TestEveryGenre(t *testing.T) {
	for _, x := range []struct {
		tv     bool
		genres []int
		first  []string
	}{
		{false, []int{12, 14, 16, 18, 27, 28, 35, 36, 37, 53, 80, 99, 878, 9648, 10402, 10749, 10751, 10752, 10770}, []string{"action", "animation", "comedy", "fantasy", "horror", "thriller"}},
		{true, []int{16, 18, 35, 37, 80, 99, 9648, 10751, 10759, 10762, 10763, 10764, 10765, 10766, 10767, 10768}, []string{"action", "animation", "comedy", "scifi", "family"}},
	} {
		var genres []int
		keys := map[string]bool{}
		defs := rowDefs(x.tv, "popular")
		for i, d := range defs {
			genres = append(genres, d.genres...)
			if keys[d.key] || d.key == "" || d.label == "" || i < len(x.first) && d.key != x.first[i] {
				t.Errorf("series %v, row %d: %+v", x.tv, i, d)
			}
			keys[d.key] = true
		}
		slices.Sort(genres)
		if !slices.Equal(genres, x.genres) {
			t.Errorf("series %v: %v, want %v", x.tv, genres, x.genres)
		}
		if all := rowDefs(x.tv, "trending"); len(all) != len(defs)+1 || !all[0].top {
			t.Errorf("series %v: %d trending rows", x.tv, len(all))
		}
	}
}

// The name of a genre is that of TMDB, unless it leaves it in English.
func TestGenreTitle(t *testing.T) {
	names := map[int]string{28: "Action", 16: "Animation", 80: "Crime", 10762: "Kids", 10764: "Telerrealidad", 53: "Thriller"}
	for _, x := range []struct {
		def      rowDef
		language string
		want     string // "" for the label of Cinearr
	}{
		{movieRowDefs[0], "es", ""},
		{movieRowDefs[1], "es", ""},
		{movieRowDefs[2], "fr", "Animation"},
		{movieRowDefs[6], "pt", "Thriller"},
		{rowDef{key: "kids", genres: []int{10762}, label: "Kids", own: true}, "fr", ""},
		{rowDef{key: "kids", genres: []int{10762}, label: "Kids", own: true}, "en", "Kids"},
		{rowDef{key: "reality", genres: []int{10764}, label: "Reality", own: true}, "es", "Telerrealidad"},
		{rowDef{key: "news", genres: []int{10763}, label: "News", own: true}, "es", ""}, // TMDB gave no name
	} {
		if got := x.def.title(names, x.language); got != x.want {
			t.Errorf("%s in %s: %q, want %q", x.def.key, x.language, got, x.want)
		}
	}
}

// fakeDiscover answers /discover for each genre on its own. Every genre
// shares titles 500-514 with the others. Recent titles (a date in the
// search): 6 per page on 2 pages for action, 3 in all for horror (too few),
// 20 for the other genres; without a date, 20 per page. Page 1 of comedy
// holds a title not released yet.
func fakeDiscover(calls *[]string, mu *sync.Mutex) *httptest.Server {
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
// searches when needed.
func TestFetchRows(t *testing.T) {
	var calls []string
	var mu sync.Mutex
	srv := fakeDiscover(&calls, &mu)
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	c := New("key", "fr-FR")
	rows := c.fetchRows(context.Background(), false, "trending", movieRowDefs, rowsNow)
	if len(rows) != 19 || rows[0].Key != "top" || rows[1].Key != "action" || rows[2].Title != "Animation" || rows[3].Title != "Comédie" {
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
	// a failing TMDB: every row says so
	srv.Close()
	rows = New("key", "de-DE").fetchRows(context.Background(), false, "popular", rowDefs(false, "popular"), rowsNow)
	if len(rows) != 18 || rows[0].Error == "" {
		t.Fatalf("offline rows: %+v", rows)
	}
}
