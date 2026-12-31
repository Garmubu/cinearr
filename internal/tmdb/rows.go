package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"slices"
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
// every row has ten titles. The name of a genre leads to all its titles
// (genre.go).

// RowSize is the number of titles of a row.
const RowSize = 10

const rowMaxPages = 3 // pages read per search to fill a row

// rowDef is a row of the Discover page.
type rowDef struct {
	key    string
	genres []int  // with_genres, joined with "|" (any of them); none for the top 10
	label  string // English label: composed ones, and the fallback of the TMDB name
	top    bool   // the top 10 of the week, all genres
	own    bool   // the label is shown in the languages in which TMDB leaves its name in English
	votes  int    // least votes of its titles by rating, when it is not the usual one (genre.go)
}

// The genres of TMDB (/genre/movie/list and /genre/tv/list), each in one row.
// The first rows are those on screen when the page opens (firstRows).
var movieRowDefs = []rowDef{
	{key: "top", label: "Top 10 trending", top: true},
	{key: "action", genres: []int{28, 12}, label: "Action & Adventure"},
	{key: "animation", genres: []int{16}, label: "Animation"},
	{key: "comedy", genres: []int{35}, label: "Comedy"},
	{key: "fantasy", genres: []int{14}, label: "Fantasy"},
	{key: "horror", genres: []int{27}, label: "Horror"},
	{key: "thriller", genres: []int{53}, label: "Thriller"},
	{key: "scifi", genres: []int{878}, label: "Science Fiction"},
	{key: "drama", genres: []int{18}, label: "Drama"},
	{key: "romance", genres: []int{10749}, label: "Romance"},
	{key: "crime", genres: []int{80}, label: "Crime", own: true},
	{key: "mystery", genres: []int{9648}, label: "Mystery"},
	{key: "family", genres: []int{10751}, label: "Family"},
	{key: "war", genres: []int{10752}, label: "War"},
	{key: "history", genres: []int{36}, label: "Historical"},
	{key: "western", genres: []int{37}, label: "Western"},
	{key: "music", genres: []int{10402}, label: "Music"},
	{key: "documentary", genres: []int{genreDocumentary}, label: "Documentary", votes: 500},
	{key: "tvmovie", genres: []int{10770}, label: "TV Movie", votes: 500},
}

var tvRowDefs = []rowDef{
	{key: "top", label: "Top 10 trending", top: true},
	{key: "action", genres: []int{10759}, label: "Action & Adventure"},
	{key: "animation", genres: []int{16}, label: "Animation"},
	{key: "comedy", genres: []int{35}, label: "Comedy"},
	{key: "scifi", genres: []int{10765}, label: "Sci-Fi & Fantasy"},
	{key: "family", genres: []int{10751}, label: "Family"},
	{key: "drama", genres: []int{18}, label: "Drama"},
	{key: "crime", genres: []int{80}, label: "Crime", own: true},
	{key: "mystery", genres: []int{9648}, label: "Mystery"},
	{key: "war", genres: []int{10768}, label: "War & Politics", own: true},
	{key: "western", genres: []int{37}, label: "Western"},
	{key: "kids", genres: []int{10762}, label: "Kids", own: true},
	{key: "documentary", genres: []int{genreDocumentary}, label: "Documentary"},
	{key: "reality", genres: []int{genreReality}, label: "Reality", own: true},
	{key: "talk", genres: []int{genreTalk}, label: "Talk", own: true},
	{key: "news", genres: []int{genreNews}, label: "News", own: true},
	{key: "soap", genres: []int{genreSoap}, label: "Soap", own: true},
}

// Row is a row of the Discover page.
type Row struct {
	Key   string    `json:"key"`
	Title string    `json:"title,omitempty"` // from TMDB, else the label of the row (labelled)
	Items []Summary `json:"items"`
	Error string    `json:"error,omitempty"`
	// People are those of a row of the People tab, in place of Items.
	People []PersonSummary `json:"people,omitempty"`
	// Waiting marks a row that TMDB has not given yet, sent to keep its place.
	Waiting bool `json:"-"`
}

// known reports whether TMDB has given the row, or an error.
func (r Row) known() bool { return r.Items != nil }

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

// query returns the search of the titles of a genre on /discover, the most
// popular first.
func (d rowDef) query() url.Values {
	ids := make([]string, len(d.genres))
	for i, g := range d.genres {
		ids[i] = strconv.Itoa(g)
	}
	q := url.Values{"sort_by": {"popularity.desc"}, "with_genres": {strings.Join(ids, "|")}}
	// animation and documentaries only in their own row
	if !slices.Contains(d.genres, genreAnimation) && !slices.Contains(d.genres, genreDocumentary) {
		q.Set("without_genres", fmt.Sprintf("%d,%d", genreAnimation, genreDocumentary))
	}
	return q
}

// title returns the name TMDB gives to the genre in the language of the
// pages, "" when the label is to be shown: composed ones (top 10, action and
// adventure), and those of names that TMDB does not translate.
func (d rowDef) title(names map[int]string, language string) string {
	if len(d.genres) != 1 || d.key == "action" {
		return ""
	}
	name := names[d.genres[0]]
	if d.own && name == d.label && language != "en" {
		return ""
	}
	return name
}

// dateField is the parameter of /discover for the date of a title: its
// release, or the first episode of a series.
func dateField(tv bool) string {
	if tv {
		return "first_air_date"
	}
	return "primary_release_date"
}

func day(t time.Time) string { return t.Format("2006-01-02") }

// discoverSteps returns the searches of a genre row on /discover, from
// the strictest to the widest: when the first ones give fewer than ten
// titles (a genre with few new films, say), the next ones complete the row.
// The last one has no date and no vote limit, so it always has enough.
func discoverSteps(def rowDef, tv bool, mode string, now time.Time) []url.Values {
	var steps []url.Values
	if mode == "trending" {
		date := dateField(tv)
		if tv {
			date = "air_date" // series on the air, not only the new ones
		}
		for _, w := range []struct{ months, votes int }{{2, 20}, {6, 10}, {12, 0}} {
			q := def.query()
			q.Set(date+".gte", day(now.AddDate(0, -w.months, 0)))
			q.Set(date+".lte", day(now))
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
			q := def.query()
			q.Set("vote_count.gte", strconv.Itoa(v))
			steps = append(steps, q)
		}
	}
	// the most popular titles of the genre, already released
	last := def.query()
	last.Set(dateField(tv)+".lte", day(now))
	return append(steps, last)
}

// discover returns a page of the answer of /discover, without the titles
// that must not be shown.
func (c *Client) discover(ctx context.Context, tv bool, q url.Values, pageNum int) ([]Summary, bool, error) {
	q.Set("include_adult", strconv.FormatBool(c.adult))
	if tv {
		return c.shown(c.tvList(ctx, "/discover/tv", q, pageNum))
	}
	return c.shown(c.list(ctx, "/discover/movie", q, pageNum))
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
	for _, q := range discoverSteps(def, tv, mode, now) {
		if len(out) >= RowSize {
			break
		}
		if err := read(func(page int) ([]Summary, bool, error) { return c.discover(ctx, tv, q, page) }); err != nil {
			return out, err
		}
	}
	return out, nil
}

// fetchRows asks TMDB for rows of a tab of the Discover page ("trending" or
// "popular"), those of defs, and gives each of them to r as soon as it is
// known. A row that TMDB could not give carries its error.
func (c *Client) fetchRows(ctx context.Context, tv bool, mode string, defs []rowDef, now time.Time, r *reading) {
	named := make(chan struct{})
	go func() {
		defer close(named)
		names := c.genreNames(ctx, tv)
		r.change(func(rows []Row) {
			for i, d := range defs {
				rows[i].Title = d.title(names, c.interfaceLanguage())
			}
		})
	}()
	var top, all sync.WaitGroup
	top.Add(min(firstRows, len(defs)))
	ready := make(chan struct{})
	go func() { top.Wait(); close(ready) }()
	errs := make([]error, len(defs))
	var screen sync.Mutex // the posters of one row at a time: connections are left for the rows
	for i, d := range defs {
		if i == firstRows && waitFor(ready) && !slices.Contains(errs[:i], nil) {
			r.end(errs[0]) // TMDB does not answer: no need to ask for the others
			break
		}
		all.Add(1)
		r.tasks.Add(1)
		go func() {
			defer r.tasks.Done()
			items, err := c.fillRow(ctx, d, tv, mode, now)
			errs[i] = err
			waitFor(named)
			r.change(func(rows []Row) {
				if rows[i].Items = items; err != nil {
					rows[i].Items, rows[i].Error = []Summary{}, err.Error()
				}
			})
			all.Done()
			if i < onScreen {
				screen.Lock()
				c.loadPosters(ctx, tv, []Row{{Items: items}})
				screen.Unlock()
			}
			if i < firstRows {
				top.Done()
			}
		}()
	}
	all.Wait()
	<-named
}

// waitFor waits for what is better known before a row is shown (its name) or
// asked (the rows above), but not for long: nothing depends on what is very
// slow. It returns false when it gave up.
func waitFor(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-time.After(firstWait):
		return false
	}
}
