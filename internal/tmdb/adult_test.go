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
)

// fakeAdult answers every list with titles marked as adult, whatever it is
// asked: page 1 only holds marked titles (their ids end with 5), page 2 one
// marked title and nineteen others.
func fakeAdult(t *testing.T) *[]*http.Request {
	var mu sync.Mutex
	calls := &[]*http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/genre/") {
			_, _ = w.Write([]byte(`{"genres":[]}`))
			return
		}
		mu.Lock()
		*calls = append(*calls, r)
		mu.Unlock()
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		page = max(page, 1)
		var res []map[string]any
		for i := 0; i < 20; i++ {
			id, adult := page*1000+i*10, page == 1 || i == 0
			if adult {
				id += 5
			}
			res = append(res, map[string]any{"id": id, "title": fmt.Sprint("T", id), "name": fmt.Sprint("T", id),
				"release_date": "2026-11-01", "first_air_date": "2026-11-01", "adult": adult})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": res, "total_pages": 2})
	}))
	old := APIBase
	APIBase = srv.URL
	t.Cleanup(func() { APIBase = old; srv.Close() })
	return calls
}

func marked(list []Summary) (n int) {
	for _, s := range list {
		if s.ID%10 == 5 {
			n++
		}
	}
	return n
}

// The titles marked as adult are in the search and in Discover only when
// they are asked for, even if TMDB gives them all the time.
func TestAdult(t *testing.T) {
	calls := fakeAdult(t)
	ctx := context.Background()
	for _, show := range []bool{false, true} {
		c := New("key", "en-US").ShowAdult(show)
		for name, fetch := range map[string]func(page int) ([]Summary, bool, error){
			"trending films":  func(p int) ([]Summary, bool, error) { return c.Trending(ctx, p) },
			"popular films":   func(p int) ([]Summary, bool, error) { return c.Popular(ctx, p) },
			"trending series": func(p int) ([]Summary, bool, error) { return c.TrendingTV(ctx, p) },
			"popular series":  func(p int) ([]Summary, bool, error) { return c.PopularTV(ctx, p) },
			"search of films": func(p int) ([]Summary, bool, error) {
				list, hidden, more, err := c.LookupPage(ctx, false, "x", 0, p)
				if len(list)+hidden != 20 {
					t.Errorf("page %d: %d films and %d hidden", p, len(list), hidden)
				}
				return list, more, err
			},
			"search of series": func(p int) ([]Summary, bool, error) {
				list, hidden, more, err := c.LookupPage(ctx, true, "x", 0, p)
				if len(list)+hidden != 20 {
					t.Errorf("page %d: %d series and %d hidden", p, len(list), hidden)
				}
				return list, more, err
			},
		} {
			one, more, err := fetch(1)
			if err != nil || !more {
				t.Fatalf("%s: more %v, %v", name, more, err) // the next page stays reachable
			}
			two, _, err := fetch(2)
			if err != nil {
				t.Fatal(err)
			}
			want := [4]int{0, 0, 19, 0}
			if show {
				want = [4]int{20, 20, 20, 1}
			}
			if got := [4]int{len(one), marked(one), len(two), marked(two)}; got != want {
				t.Errorf("%s, shown %v: %v, want %v", name, show, got, want)
			}
		}
		for _, tv := range []bool{false, true} {
			for _, mode := range []string{"trending", "popular"} {
				for _, r := range c.DiscoverRows(ctx, tv, mode, rowsNow) {
					n := 0
					if show {
						n = RowSize
					}
					if r.Error != "" || len(r.Items) != RowSize || marked(r.Items) != n {
						t.Errorf("row %s %s, series %v, shown %v: %d titles, %d marked, %q", mode, r.Key, tv, show, len(r.Items), marked(r.Items), r.Error)
					}
				}
			}
		}
		for _, r := range *calls {
			asked := r.URL.Query().Get("include_adult")
			if strings.HasPrefix(r.URL.Path, "/search/") || strings.HasPrefix(r.URL.Path, "/discover/") {
				if asked != strconv.FormatBool(show) {
					t.Errorf("shown %v: %s", show, r.URL)
				}
			} else if asked != "" {
				t.Errorf("not a parameter of TMDB: %s", r.URL)
			}
		}
		*calls = nil
	}
}

// The search that identifies the files and the titles of the import lists
// does not depend on it.
func TestAdultIdentification(t *testing.T) {
	calls := fakeAdult(t)
	ctx := context.Background()
	for _, show := range []bool{false, true} {
		c := New("key", "en-US").ShowAdult(show)
		films, _, _ := c.SearchPage(ctx, "x", 2010, 2)
		series, _, _ := c.SearchTVPage(ctx, "x", 2010, 2)
		if len(films) != 20 || len(series) != 20 || marked(films) != 1 || marked(series) != 1 {
			t.Errorf("shown %v: %d films, %d series", show, len(films), len(series))
		}
	}
	if len(*calls) != 4 || (*calls)[0].URL.String() != (*calls)[2].URL.String() || (*calls)[1].URL.String() != (*calls)[3].URL.String() ||
		(*calls)[0].URL.RawQuery != "api_key=key&include_adult=false&language=en-US&page=2&query=x&year=2010" ||
		(*calls)[1].URL.RawQuery != "api_key=key&first_air_date_year=2010&include_adult=false&language=en-US&page=2&query=x" {
		for _, r := range *calls {
			t.Error(r.URL)
		}
	}
}
