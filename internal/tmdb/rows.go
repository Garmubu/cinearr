package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/i18n"
)

// The Discover page shows, when nothing is searched, rows of exactly ten
// titles: the top 10 of the week (Trending tab only) and one row per genre.
// The Trending tab holds recent titles (released or on the air in the last
// two months), the Popular tab well-known ones (many votes, any date). A
// title appears in a single genre row of a tab.

// RowSize is the number of titles of a row.
const RowSize = 10

const (
	rowMaxPages = 3             // pages read to fill a row after deduplication
	rowsTTL     = 6 * time.Hour // rows kept per tab, kind and language
	rowsWorkers = 6             // requests to TMDB at the same time
)

// rowDef is a row of the Discover page.
type rowDef struct {
	key    string
	genres []int  // with_genres, joined with "|" (any of them); none for the top 10
	label  string // English label: composed ones, and the fallback of the TMDB name
	top    bool   // the top 10 of the week, all genres
}

var movieRowDefs = []rowDef{
	{key: "top", label: "Top 10 trending", top: true},
	{key: "action", genres: []int{28, 12}, label: "Action & Adventure"},
	{key: "animation", genres: []int{16}, label: "Animation"},
	{key: "comedy", genres: []int{35}, label: "Comedy"},
	{key: "fantasy", genres: []int{14}, label: "Fantasy"},
	{key: "horror", genres: []int{27}, label: "Horror"},
	{key: "thriller", genres: []int{53}, label: "Thriller"},
}

var tvRowDefs = []rowDef{
	{key: "top", label: "Top 10 trending", top: true},
	{key: "action", genres: []int{10759}, label: "Action & Adventure"},
	{key: "animation", genres: []int{16}, label: "Animation"},
	{key: "comedy", genres: []int{35}, label: "Comedy"},
	{key: "scifi", genres: []int{10765}, label: "Sci-Fi & Fantasy"},
	{key: "family", genres: []int{10751}, label: "Family"},
}

// Row is a row of the Discover page, ready to show.
type Row struct {
	Key   string    `json:"key"`
	Title string    `json:"title"`
	Items []Summary `json:"items"`
	Error string    `json:"error,omitempty"`
}

type rowsEntry struct {
	at   time.Time
	rows []Row
}

// rowDefs returns the rows of a tab ("trending" or "popular").
func rowDefs(tv bool, mode string) []rowDef {
	defs := movieRowDefs
	if tv {
		defs = tvRowDefs
	}
	if mode == "trending" {
		return defs
	}
	return defs[1:] // the top 10 of the week is in Trending only
}

// discoverQuery builds the parameters of /discover for a genre row.
func discoverQuery(def rowDef, tv bool, mode string, now time.Time) url.Values {
	ids := make([]string, len(def.genres))
	for i, g := range def.genres {
		ids[i] = strconv.Itoa(g)
	}
	q := url.Values{"sort_by": {"popularity.desc"}, "include_adult": {"false"}, "with_genres": {strings.Join(ids, "|")}}
	// animation and documentaries only in the Animation row
	if !(len(def.genres) == 1 && def.genres[0] == 16) {
		q.Set("without_genres", "16,99")
	}
	if mode == "trending" {
		from, to := now.AddDate(0, -2, 0).Format("2006-01-02"), now.Format("2006-01-02")
		if tv {
			// series on the air, not only the new ones
			q.Set("air_date.gte", from)
			q.Set("air_date.lte", to)
		} else {
			q.Set("primary_release_date.gte", from)
			q.Set("primary_release_date.lte", to)
		}
		q.Set("vote_count.gte", "20")
	} else if tv {
		q.Set("vote_count.gte", "200")
	} else {
		q.Set("vote_count.gte", "500")
	}
	return q
}

// assignRows keeps each title in a single genre row: the row of its first
// genre when that row lists it, else the first row (in display order) that
// lists it. It returns the titles each row keeps, in their order, at most
// RowSize.
func assignRows(defs []rowDef, results [][]Summary) [][]Summary {
	owner := map[int]int{} // title id -> row
	for i := range defs {
		for _, s := range results[i] {
			cur, seen := owner[s.ID]
			if !seen {
				owner[s.ID] = i
				continue
			}
			if len(s.GenreIDs) > 0 && containsInt(defs[i].genres, s.GenreIDs[0]) && !containsInt(defs[cur].genres, s.GenreIDs[0]) {
				owner[s.ID] = i
			}
		}
	}
	out := make([][]Summary, len(defs))
	for i := range defs {
		kept := map[int]bool{}
		for _, s := range results[i] {
			if owner[s.ID] == i && !kept[s.ID] && len(out[i]) < RowSize {
				kept[s.ID] = true
				out[i] = append(out[i], s)
			}
		}
	}
	return out
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// genreNames returns the names of the genres in the language of the pages.
func (c *Client) genreNames(ctx context.Context, tv bool) map[int]string {
	kind := "movie"
	if tv {
		kind = "tv"
	}
	var r struct {
		Genres []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"genres"`
	}
	out := map[int]string{}
	if err := c.get(ctx, "/genre/"+kind+"/list", nil, &r); err == nil {
		for _, g := range r.Genres {
			out[g.ID] = g.Name
		}
	}
	return out
}

// DiscoverRows returns the rows of a tab of the Discover page ("trending"
// or "popular"), kept six hours. A row that TMDB could not give carries
// its error; the others are shown anyway (and the tab is not kept).
func (c *Client) DiscoverRows(ctx context.Context, tv bool, mode string, now time.Time) []Row {
	key := fmt.Sprintf("%v|%s|%s", tv, mode, c.language)
	c.mu.Lock()
	if e, ok := c.rows[key]; ok && now.Sub(e.at) < rowsTTL {
		c.mu.Unlock()
		return copyRows(e.rows)
	}
	c.mu.Unlock()

	defs := rowDefs(tv, mode)
	rows := make([]Row, len(defs))
	names := c.genreNames(ctx, tv)
	released := func(list []Summary) []Summary {
		out := list[:0:0]
		for _, s := range list {
			if s.Released(now) {
				out = append(out, s)
			}
		}
		return out
	}
	var genreRows []int // indexes of the genre rows in defs
	for i, d := range defs {
		// the name TMDB gives in the language of the pages, except for the
		// composed labels (top 10, action and adventure)
		rows[i] = Row{Key: d.key, Title: i18n.T(d.label)}
		if len(d.genres) == 1 && d.key != "action" && names[d.genres[0]] != "" {
			rows[i].Title = names[d.genres[0]]
		}
		if !d.top {
			genreRows = append(genreRows, i)
		}
	}

	var mu sync.Mutex
	sem := make(chan struct{}, rowsWorkers)
	var wg sync.WaitGroup
	run := func(fn func()) {
		wg.Add(1)
		sem <- struct{}{}
		go func() { defer func() { <-sem; wg.Done() }(); fn() }()
	}
	// the top 10 of the week, all genres (not deduplicated)
	if defs[0].top {
		run(func() {
			fetch := c.Trending
			if tv {
				fetch = c.TrendingTV
			}
			list, _, err := fetch(ctx, 1)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				rows[0].Error = err.Error()
				return
			}
			list = released(list)
			if len(list) > RowSize {
				list = list[:RowSize]
			}
			rows[0].Items = list
		})
	}
	// genre rows: page after page until each has ten titles of its own
	results := make([][]Summary, len(defs))
	pages := make([]int, len(defs))
	more := make([]bool, len(defs))
	for _, i := range genreRows {
		more[i] = true
	}
	path := "/discover/movie"
	if tv {
		path = "/discover/tv"
	}
	var kept [][]Summary
	for round := 0; round < rowMaxPages; round++ {
		kept = assignRows(defs, results)
		var need []int
		for _, i := range genreRows {
			if more[i] && rows[i].Error == "" && (pages[i] == 0 || len(kept[i]) < RowSize) {
				need = append(need, i)
			}
		}
		if len(need) == 0 {
			break
		}
		for _, i := range need {
			i := i
			run(func() {
				q := discoverQuery(defs[i], tv, mode, now)
				var list []Summary
				var hasMore bool
				var err error
				if tv {
					list, hasMore, err = c.tvList(ctx, path, q, pages[i]+1)
				} else {
					list, hasMore, err = c.list(ctx, path, q, pages[i]+1)
				}
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					rows[i].Error = err.Error()
					return
				}
				pages[i]++
				more[i] = hasMore
				results[i] = append(results[i], released(list)...)
			})
		}
		wg.Wait()
	}
	wg.Wait()
	kept = assignRows(defs, results)
	failed := false
	for i := range rows {
		if !defs[i].top {
			rows[i].Items = kept[i]
		}
		if rows[i].Error != "" {
			failed = true
		}
		if rows[i].Items == nil {
			rows[i].Items = []Summary{}
		}
	}
	if !failed {
		c.mu.Lock()
		if c.rows == nil {
			c.rows = map[string]rowsEntry{}
		}
		c.rows[key] = rowsEntry{now, copyRows(rows)}
		c.mu.Unlock()
	}
	return rows
}

func copyRows(rows []Row) []Row {
	out := make([]Row, len(rows))
	for i, r := range rows {
		out[i] = r
		out[i].Items = append([]Summary(nil), r.Items...)
	}
	return out
}
