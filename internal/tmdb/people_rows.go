package tmdb

import (
	"cmp"
	"context"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"sync"
)

// The rows of the People tab: ten actors, ten directors and ten composers, read in
// the credits of films and series. The lists of people of TMDB hold few directors
// and hardly any composer, and cannot be asked by trade.
//
//   - Popular: those who come back most often among the films with the most votes. A
//     saga counts once, or its cast would fill the row.
//   - Trending: those of the films and series trending this week, in the order of
//     these titles.

var peopleRowDefs = []rowDef{
	{key: "acting", label: "Actors"},
	{key: "directing", label: "Directors"},
	{key: "music", label: "Composers"},
}

const (
	popularPages  = 10 // of twenty films
	trendingPages = 2
	billed        = 4 // people of a title taken for a row: the first actors, directors or composers
)

// billing is a title and the people taken in its credits, by row.
type billing struct {
	credit
	place  int // among the others: the lower, the more trending
	saga   int // the title itself when it is alone
	people map[string][]personItem
}

// candidate is a person who may be in a row.
type candidate struct {
	personItem
	titles []*billing
	sagas  int
	votes  int
	place  int
}

// fetchPeople asks TMDB for the rows of the People tab ("trending" or "popular")
// that r holds. All of them carry the error when it cannot give enough of the
// credits.
func (c *Client) fetchPeople(ctx context.Context, mode string, r *reading) {
	titles, err := c.billings(ctx, mode)
	if err != nil {
		r.end(err)
		return
	}
	var all sync.WaitGroup
	for i := range r.rows {
		key := r.rows[i].Key
		chosen := choose(titles, key, mode)
		people := make([]PersonSummary, len(chosen))
		var row sync.WaitGroup
		for n, x := range chosen {
			p := &people[n]
			*p = PersonSummary{ID: x.ID, Name: x.Name, ProfilePath: x.ProfilePath, Department: x.Department, KnownFor: x.bestKnown()}
			if mode == "popular" {
				continue
			}
			row.Add(1)
			go func() { // the titles of the week are not those the person is known for
				defer row.Done()
				if known := c.knownFor(ctx, x.ID, key); len(known) > 0 {
					p.KnownFor = known
				}
			}()
		}
		all.Add(1)
		go func() {
			defer all.Done()
			row.Wait()
			r.change(func(rows []Row) { rows[i].Items, rows[i].People = []Summary{}, people })
		}()
	}
	all.Wait()
}

// billings reads the titles of a mode and their credits.
func (c *Client) billings(ctx context.Context, mode string) ([]*billing, error) {
	var titles []*billing
	seen := map[string]bool{} // a title may be on two pages, when the order has just changed
	list := func(path, media string, q url.Values, pages, first, step int) error {
		for p := 1; p <= pages; p++ {
			var r struct {
				Results    []credit `json:"results"`
				TotalPages int      `json:"total_pages"`
			}
			v := maps.Clone(q)
			if p > 1 { // else the answer the rows of films or series have just had
				v.Set("page", strconv.Itoa(p))
			}
			if err := c.read(ctx, path, v, &r, false); err != nil {
				return err
			}
			for i, k := range r.Results {
				k.Media = media
				k.unify()
				key := posterKey(media == "tv", k.ID)
				if k.ID > 0 && !seen[key] && c.Shows(k.Summary) && !k.withoutActors() {
					seen[key] = true
					titles = append(titles, &billing{credit: k, place: first + step*(20*(p-1)+i), saga: -k.ID})
				}
			}
			if p >= r.TotalPages {
				break
			}
		}
		return nil
	}
	var err error
	if mode == "popular" {
		err = list("/discover/movie", "movie", url.Values{"sort_by": {"vote_count.desc"}, "include_adult": {strconv.FormatBool(c.adult)}}, popularPages, 0, 1)
	} else if err = list("/trending/movie/week", "movie", url.Values{}, trendingPages, 0, 1); err == nil {
		err = list("/trending/tv/week", "tv", url.Values{}, 1, 1, 2) // a series comes after the film of its place
	}
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	errs := make([]error, len(titles))
	for i, b := range titles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = c.bill(ctx, b)
		}()
	}
	wg.Wait()
	failed := slices.DeleteFunc(errs, func(e error) bool { return e == nil })
	if len(failed) > len(titles)/5 {
		return nil, failed[0]
	}
	return titles, nil
}

const (
	genreAnimation = 16
	genreReality   = 10764
	genreSoap      = 10766
)

// withoutActors reports whether a title has no actor in a role, or hardly known
// ones: documentaries, and the daily programmes of the television.
func (k *credit) withoutActors() bool {
	return slices.Contains(k.Genres, genreDocumentary) || k.onPlateau() ||
		k.Media == "tv" && slices.ContainsFunc(k.Genres, func(g int) bool { return g == genreReality || g == genreSoap || g == genreAnimation })
}

// member is a person in the credits of a film, or in those of a whole series, where
// the crew has several jobs.
type member struct {
	personItem
	Order int    `json:"order"` // of the cast
	Job   string `json:"job"`
	Jobs  []struct {
		Job      string `json:"job"`
		Episodes int    `json:"episode_count"`
	} `json:"jobs"`
}

// did is how much a person did a job in a title: 1 for a film, the episodes of a
// series.
func (m member) did(job string) (n int) {
	if m.Job == job {
		n = 1
	}
	for _, j := range m.Jobs {
		if j.Job == job {
			n += max(j.Episodes, 1)
		}
	}
	return n
}

// rowJobs are the jobs of the crew that make the rows; the actors are the cast.
var rowJobs = map[string]string{"acting": "", "directing": "Director", "music": "Original Music Composer"}

// bill reads the credits of a title and takes the first people of each row.
func (c *Client) bill(ctx context.Context, b *billing) error {
	type list struct {
		Cast []member `json:"cast"`
		Crew []member `json:"crew"`
	}
	var r struct {
		list                         // of a series
		Credits    list              `json:"credits"`
		Collection *struct{ ID int } `json:"belongs_to_collection"`
	}
	path, q := "/movie/"+strconv.Itoa(b.ID), url.Values{"append_to_response": {"credits"}}
	if b.Media == "tv" {
		path, q = "/tv/"+strconv.Itoa(b.ID)+"/aggregate_credits", nil
	}
	if err := c.read(ctx, path, q, &r, false); err != nil {
		return err
	}
	if b.Media != "tv" {
		r.list = r.Credits
	}
	if r.Collection != nil && r.Collection.ID > 0 {
		b.saga = r.Collection.ID
	}
	b.people = map[string][]personItem{}
	for key, job := range rowJobs {
		from := slices.Clone(r.Cast)
		slices.SortStableFunc(from, func(x, y member) int { return cmp.Compare(x.Order, y.Order) })
		if job != "" {
			from = slices.DeleteFunc(slices.Clone(r.Crew), func(m member) bool { return m.did(job) == 0 })
			slices.SortStableFunc(from, func(x, y member) int { return cmp.Compare(y.did(job), x.did(job)) })
		}
		for _, m := range from {
			if len(b.people[key]) < billed && m.ID > 0 && m.Name != "" && (c.adult || !m.Adult) &&
				!slices.ContainsFunc(b.people[key], func(p personItem) bool { return p.ID == m.ID }) {
				b.people[key] = append(b.people[key], m.personItem)
			}
		}
	}
	return nil
}

// fits reports whether the candidate is one to show in a row: someone with a
// portrait, and no actor who directed one film. TMDB may name another trade for a
// great director, who often writes and produces too.
func (x *candidate) fits(key string) bool {
	actor := x.Department == "Acting"
	return x.ProfilePath != "" && (actor == (key == "acting") || actor && len(x.titles) > 1)
}

// choose gives the people of a row, those who fit first.
func choose(titles []*billing, key, mode string) []*candidate {
	found := map[int]*candidate{}
	var all []*candidate
	for _, b := range titles {
		for i, p := range b.people[key] {
			x := found[p.ID]
			if x == nil {
				x = &candidate{personItem: p, place: b.place + billed*i}
				found[p.ID] = x
				all = append(all, x)
			}
			if !slices.ContainsFunc(x.titles, func(o *billing) bool { return o.saga == b.saga }) {
				x.sagas++
			}
			x.titles = append(x.titles, b)
			x.votes += b.VoteCount
			x.place = min(x.place, b.place+billed*i)
		}
	}
	slices.SortStableFunc(all, func(x, y *candidate) int {
		if mode == "popular" {
			return cmp.Or(cmp.Compare(y.sagas, x.sagas), cmp.Compare(len(y.titles), len(x.titles)), cmp.Compare(y.votes, x.votes))
		}
		// each title more is worth as much as a place in the credits
		return cmp.Or(cmp.Compare(x.place-billed*len(x.titles), y.place-billed*len(y.titles)), cmp.Compare(y.votes, x.votes))
	})
	var row, others []*candidate
	for _, x := range all {
		if x.fits(key) {
			row = append(row, x)
		} else {
			others = append(others, x)
		}
	}
	row = append(row, others...)
	return row[:min(len(row), RowSize)]
}

// bestKnown gives the best known titles of the candidate, of different sagas if
// possible.
func (x *candidate) bestKnown() []string {
	list := slices.Clone(x.titles)
	slices.SortStableFunc(list, func(a, b *billing) int { return cmp.Compare(b.VoteCount, a.VoteCount) })
	var out, others []string
	seen := map[int]bool{}
	for _, b := range list {
		if seen[b.saga] {
			others = append(others, b.Title)
		} else {
			out = append(out, b.Title)
		}
		seen[b.saga] = true
	}
	out = append(out, others...)
	return out[:min(len(out), knownTitles)]
}

// knownFor gives the best known titles of a person in a trade; none when TMDB does
// not answer.
func (c *Client) knownFor(ctx context.Context, id int, trade string) (out []string) {
	f, err := c.person(ctx, id, false)
	if err != nil {
		return nil
	}
	for _, t := range f.Trades {
		if t.Key == trade {
			for _, w := range t.Works[:min(len(t.Works), knownTitles)] {
				out = append(out, w.Title)
			}
		}
	}
	return out
}
