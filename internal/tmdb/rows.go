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

// The Discover page shows, when nothing is searched, rows of ten titles:
// the top 10 of the week (Trending tab only) and one row per genre. Each
// genre row is its own search on TMDB, so a title can be in several rows.
// The Trending tab holds recent titles (released or on the air in the last
// two months), the Popular tab well-known ones (many votes, any date); a
// genre with too few of them is completed with wider searches, so that
// every row has ten titles.

// RowSize is the number of titles of a row.
const RowSize = 10

const (
	rowMaxPages = 3             // pages read per search to fill a row
	rowsTTL     = 6 * time.Hour // rows kept per tab, kind, language and choice of ShowAdult
	rowsWorkers = 6             // rows asked to TMDB at the same time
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

// discoverSteps returns the searches of a genre row on /discover, from
// the strictest to the widest: when the first ones give fewer than ten
// titles (a genre with few new films, say), the next ones complete the row.
// The last one has no date and no vote limit, so it always has enough.
func discoverSteps(def rowDef, tv bool, mode string, now time.Time) []url.Values {
	ids := make([]string, len(def.genres))
	for i, g := range def.genres {
		ids[i] = strconv.Itoa(g)
	}
	base := func() url.Values {
		q := url.Values{"sort_by": {"popularity.desc"}, "with_genres": {strings.Join(ids, "|")}}
		// animation and documentaries only in the Animation row
		if !(len(def.genres) == 1 && def.genres[0] == 16) {
			q.Set("without_genres", "16,99")
		}
		return q
	}
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	var steps []url.Values
	if mode == "trending" {
		for _, w := range []struct{ months, votes int }{{2, 20}, {6, 10}, {12, 0}} {
			q := base()
			from := day(now.AddDate(0, -w.months, 0))
			if tv {
				// series on the air, not only the new ones
				q.Set("air_date.gte", from)
				q.Set("air_date.lte", day(now))
			} else {
				q.Set("primary_release_date.gte", from)
				q.Set("primary_release_date.lte", day(now))
			}
			if w.votes > 0 {
				q.Set("vote_count.gte", strconv.Itoa(w.votes))
			}
			steps = append(steps, q)
		}
	} else {
		votes := []int{500, 100}
		if tv {
			votes = []int{200, 50}
		}
		for _, v := range votes {
			q := base()
			q.Set("vote_count.gte", strconv.Itoa(v))
			steps = append(steps, q)
		}
	}
	// the most popular titles of the genre, already released
	last := base()
	if tv {
		last.Set("first_air_date.lte", day(now))
	} else {
		last.Set("primary_release_date.lte", day(now))
	}
	return append(steps, last)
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

// fillRow returns the ten titles of a row, released, without duplicates:
// page after page of each search, until the row is full.
func (c *Client) fillRow(ctx context.Context, def rowDef, tv bool, mode string, now time.Time) ([]Summary, error) {
	out := []Summary{}
	seen := map[int]bool{}
	read := func(fetch func(page int) ([]Summary, bool, error)) error {
		for page := 1; page <= rowMaxPages && len(out) < RowSize; page++ {
			list, more, err := fetch(page)
			if err != nil {
				return err
			}
			for _, s := range list {
				if len(out) < RowSize && !seen[s.ID] && s.Released(now) {
					seen[s.ID] = true
					out = append(out, s)
				}
			}
			if !more {
				break
			}
		}
		return nil
	}
	if def.top {
		fetch := c.Trending
		if tv {
			fetch = c.TrendingTV
		}
		err := read(func(page int) ([]Summary, bool, error) { return fetch(ctx, page) })
		return out, err
	}
	path, list := "/discover/movie", c.list
	if tv {
		path, list = "/discover/tv", c.tvList
	}
	for _, q := range discoverSteps(def, tv, mode, now) {
		if len(out) >= RowSize {
			break
		}
		q.Set("include_adult", strconv.FormatBool(c.adult))
		if err := read(func(page int) ([]Summary, bool, error) { return c.shown(list(ctx, path, q, page)) }); err != nil {
			return out, err
		}
	}
	return out, nil
}

// DiscoverRows returns the rows of a tab of the Discover page ("trending"
// or "popular"), kept six hours. A row that TMDB could not give carries
// its error; the others are shown anyway (and the tab is not kept).
func (c *Client) DiscoverRows(ctx context.Context, tv bool, mode string, now time.Time) []Row {
	key := fmt.Sprintf("%v|%s|%s|%v", tv, mode, c.language, c.adult)
	c.mu.Lock()
	if e, ok := c.rows[key]; ok && now.Sub(e.at) < rowsTTL {
		c.mu.Unlock()
		return copyRows(e.rows)
	}
	c.mu.Unlock()

	defs := rowDefs(tv, mode)
	rows := make([]Row, len(defs))
	names := c.genreNames(ctx, tv)
	sem := make(chan struct{}, rowsWorkers)
	var wg sync.WaitGroup
	for i, d := range defs {
		// the name TMDB gives in the language of the pages, except for the
		// composed labels (top 10, action and adventure)
		rows[i] = Row{Key: d.key, Title: i18n.T(d.label)}
		if len(d.genres) == 1 && d.key != "action" && names[d.genres[0]] != "" {
			rows[i].Title = names[d.genres[0]]
		}
		wg.Add(1)
		go func(i int, d rowDef) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items, err := c.fillRow(ctx, d, tv, mode, now)
			if err != nil {
				rows[i].Error = err.Error()
				items = []Summary{}
			}
			rows[i].Items = items
		}(i, d)
	}
	wg.Wait()
	failed := false
	for _, r := range rows {
		if r.Error != "" {
			failed = true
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
