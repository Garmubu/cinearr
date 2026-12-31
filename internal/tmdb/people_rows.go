package tmdb

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"
	"sync"
)

// The rows of the People tab: ten actors, ten directors, ten composers and ten
// writers, read in the credits of films and series. The lists of people of TMDB hold
// few directors and hardly any composer, and cannot be asked by trade. The name of a
// trade leads to all its people (people_lists.go).
//
//   - Popular: those who come back most often among the films with the most votes. A
//     saga counts once, or its cast would fill the row.
//   - Trending: those of the films and series trending this week, in the order of
//     these titles.

var peopleRowDefs = []rowDef{
	{key: "acting", label: "Actors"},
	{key: "directing", label: "Directors"},
	{key: "music", label: "Composers"},
	{key: "writing", label: "Writers"},
}

const (
	popularPages  = 10 // of twenty films
	trendingPages = 2
	maxBilled     = 4 // people of a title taken for a row: the first actors, directors or composers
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
func (c *Client) fetchPeople(ctx context.Context, mode string, kept *creditsMemo, r *reading) {
	titles, err := c.billings(ctx, mode, kept)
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
			*p = x.summary()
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
func (c *Client) billings(ctx context.Context, mode string, kept *creditsMemo) ([]*billing, error) {
	if mode == "popular" {
		titles, _, err := c.votedFilms(ctx, 1, popularPages, kept)
		return titles, err
	}
	var titles []*billing
	for p := 1; p <= trendingPages; p++ {
		list, more, err := c.creditPage(ctx, "/trending/movie/week", "movie", nil, p)
		if err != nil {
			return nil, err
		}
		for i, k := range list {
			titles = append(titles, &billing{credit: k, place: 20*(p-1) + i})
		}
		if !more {
			break
		}
	}
	list, _, err := c.creditPage(ctx, "/trending/tv/week", "tv", nil, 1)
	if err != nil {
		return nil, err
	}
	for i, k := range list { // a series comes after the film of its place
		titles = append(titles, &billing{credit: k, place: 1 + 2*i})
	}
	return c.billed(ctx, titles, nil)
}

// votedFilms reads pages of the films with the most votes, and their credits. more
// tells whether there are others.
func (c *Client) votedFilms(ctx context.Context, first, last int, kept *creditsMemo) (titles []*billing, more bool, err error) {
	type answer struct {
		list []credit
		more bool
		err  error
	}
	pages := make([]answer, last-first+1)
	var wg sync.WaitGroup
	for i := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := &pages[i]
			p.list, p.more, p.err = c.creditPage(ctx, "/discover/movie", "movie",
				url.Values{"sort_by": {"vote_count.desc"}, "include_adult": {strconv.FormatBool(c.adult)}}, first+i)
		}()
	}
	wg.Wait()
	for _, p := range pages {
		if p.err != nil {
			return nil, false, p.err
		}
		for _, k := range p.list {
			titles = append(titles, &billing{credit: k})
		}
		if more = p.more; !more {
			break
		}
	}
	titles, err = c.billed(ctx, titles, kept)
	return titles, more, err
}

// creditPage reads a page of a list of titles.
func (c *Client) creditPage(ctx context.Context, path, media string, q url.Values, page int) ([]credit, bool, error) {
	if q == nil {
		q = url.Values{}
	}
	if page > 1 { // else the answer the rows of films or series have just had
		q.Set("page", strconv.Itoa(page))
	}
	var r struct {
		Results    []credit `json:"results"`
		TotalPages int      `json:"total_pages"`
	}
	if err := c.read(ctx, path, q, &r, false); err != nil {
		return nil, false, err
	}
	for i := range r.Results {
		k := &r.Results[i]
		k.Media = media
		k.unify()
		k.Overview, k.BackdropPath = "", "" // of no use here: many titles stay in memory
	}
	return r.Results, page < r.TotalPages && page < 500, nil // TMDB limit
}

// billed reads the credits of titles, and leaves out those that count for nobody:
// without actors, not to be shown, or given twice.
func (c *Client) billed(ctx context.Context, titles []*billing, kept *creditsMemo) ([]*billing, error) {
	seen := map[string]bool{} // a title may be on two pages, when the order has just changed
	titles = slices.DeleteFunc(titles, func(b *billing) bool {
		key := posterKey(b.Media == "tv", b.ID)
		out := b.ID <= 0 || seen[key] || !c.Shows(b.Summary) || b.withoutActors()
		seen[key] = true
		b.saga = -b.ID
		return out
	})
	var wg sync.WaitGroup
	errs := make([]error, len(titles))
	for i, b := range titles {
		key := creditsKey(c, b.ID)
		if kept != nil && kept.get(key, b) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if errs[i] = c.bill(ctx, b); errs[i] == nil && kept != nil {
				kept.put(key, b)
			}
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

// did is how much a person did some jobs in a title: 1 for a film, the episodes of
// a series.
func (m member) did(jobs []string) (n int) {
	if slices.Contains(jobs, m.Job) {
		n = 1
	}
	for _, j := range m.Jobs {
		if slices.Contains(jobs, j.Job) {
			n += max(j.Episodes, 1)
		}
	}
	return n
}

// rowJobs are the jobs of the crew that make the rows; the actors are the cast.
// Who wrote the work that a film is made from (Novel, Characters…) is no writer of
// the film.
var rowJobs = map[string][]string{"acting": nil, "directing": {"Director"}, "music": {"Original Music Composer"},
	"writing": {"Screenplay", "Writer", "Co-Writer", "Story", "Screenstory", "Teleplay", "Scenario Writer", "Adaptation", "Dialogue", "Staff Writer", "Series Composition"}}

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
	for key, jobs := range rowJobs {
		from := slices.Clone(r.Cast)
		slices.SortStableFunc(from, func(x, y member) int { return cmp.Compare(x.Order, y.Order) })
		if jobs != nil {
			from = slices.DeleteFunc(slices.Clone(r.Crew), func(m member) bool { return m.did(jobs) == 0 })
			slices.SortStableFunc(from, func(x, y member) int { return cmp.Compare(y.did(jobs), x.did(jobs)) })
		}
		for _, m := range from {
			if len(b.people[key]) < maxBilled && m.ID > 0 && m.Name != "" && (c.adult || !m.Adult) &&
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

// gather adds titles to the people of a trade already found, and returns those who
// are in these titles.
func gather(found map[int]*candidate, titles []*billing, key string) (all []*candidate) {
	here := map[int]bool{}
	for _, b := range titles {
		for i, p := range b.people[key] {
			x := found[p.ID]
			if x == nil {
				x = &candidate{personItem: p, place: b.place + maxBilled*i}
				found[p.ID] = x
			}
			if !here[p.ID] {
				here[p.ID] = true
				all = append(all, x)
			}
			if !slices.ContainsFunc(x.titles, func(o *billing) bool { return o.saga == b.saga }) {
				x.sagas++
			}
			x.titles = append(x.titles, b)
			x.votes += b.VoteCount
			x.place = min(x.place, b.place+maxBilled*i)
		}
	}
	return all
}

// byVotes orders the people of the films with the most votes: those who come back
// most often first.
func byVotes(x, y *candidate) int {
	return cmp.Or(cmp.Compare(y.sagas, x.sagas), cmp.Compare(len(y.titles), len(x.titles)), cmp.Compare(y.votes, x.votes))
}

// byPlace orders those of the week: each title more is worth as much as a place in
// the credits.
func byPlace(x, y *candidate) int {
	return cmp.Or(cmp.Compare(x.place-maxBilled*len(x.titles), y.place-maxBilled*len(y.titles)), cmp.Compare(y.votes, x.votes))
}

// choose gives the people of a row, those who fit first.
func choose(titles []*billing, key, mode string) []*candidate {
	all := gather(map[int]*candidate{}, titles, key)
	order := byPlace
	if mode == "popular" {
		order = byVotes
	}
	slices.SortStableFunc(all, order)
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

// summary is the candidate as shown in a list.
func (x *candidate) summary() PersonSummary {
	return PersonSummary{ID: x.ID, Name: x.Name, ProfilePath: x.ProfilePath, Department: x.Department, KnownFor: x.bestKnown()}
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
			for _, w := range t.Works {
				// a writer also has the films made from their books
				if len(out) < knownTitles && (trade != "writing" || slices.ContainsFunc(w.Roles, func(r string) bool { return r == "Creator" || slices.Contains(rowJobs[trade], r) })) {
					out = append(out, w.Title)
				}
			}
		}
	}
	return out
}
