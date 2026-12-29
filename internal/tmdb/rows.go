package tmdb

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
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

const rowMaxPages = 3 // pages read per search to fill a row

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

// Row is a row of the Discover page.
type Row struct {
	Key   string    `json:"key"`
	Title string    `json:"title,omitempty"` // from TMDB, else the label of the row (labelled)
	Items []Summary `json:"items"`
	Error string    `json:"error,omitempty"`
	// People are those of a row of the People tab, in place of Items.
	People []PersonSummary `json:"people,omitempty"`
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
	var r struct {
		Genres []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"genres"`
	}
	out := map[int]string{}
	if err := c.get(ctx, "/genre/"+kindOf(tv)+"/list", nil, &r); err == nil {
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

// fetchRows asks TMDB for the rows of a tab of the Discover page ("trending"
// or "popular"). A row that TMDB could not give carries its error.
func (c *Client) fetchRows(ctx context.Context, tv bool, mode string, now time.Time) []Row {
	defs := rowDefs(tv, mode)
	rows := make([]Row, len(defs))
	var names map[int]string
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		names = c.genreNames(ctx, tv)
	}()
	for i, d := range defs {
		rows[i].Key = d.key
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := c.fillRow(ctx, d, tv, mode, now)
			if err != nil {
				rows[i].Error = err.Error()
				items = []Summary{}
			}
			rows[i].Items = items
		}()
	}
	wg.Wait()
	for i, d := range defs {
		// the name TMDB gives in the language of the pages, except for the
		// composed labels (top 10, action and adventure)
		if len(d.genres) == 1 && d.key != "action" {
			rows[i].Title = names[d.genres[0]]
		}
	}
	return rows
}
