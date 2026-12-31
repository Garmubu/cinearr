package tmdb

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
)

// The page of a trade of the People tab lists all its people, by popularity. It
// starts with those of the Popular row, and goes on as this row is made: with the
// credits of the films with the most votes, twenty films after twenty, each group
// adding the people who are not in the list yet. The four trades are read together,
// from the same credits.

const (
	peoplePart  = 40 // most people in a part
	peopleAhead = 60 // people read ahead of those given
)

// PeoplePart is a part of the people of a trade.
type PeoplePart struct {
	Title  string // name of the trade
	People []PersonSummary
	Next   string // the next part, "" when there is none
}

// tradeList is the people of a trade, as far as the films were read.
type tradeList struct {
	people []PersonSummary // in their place for good
	given  map[int]bool    // those of people
	found  map[int]*candidate
}

// add puts at the end of the list the people of a group of films who are not in it
// yet, those with a portrait first. Someone known for another trade waits for a
// second title: an actor who directed one film is no director.
func (l *tradeList) add(titles []*billing, key string) {
	var news []*candidate
	for _, x := range gather(l.found, titles, key) {
		if !l.given[x.ID] && ((x.Department == "Acting") == (key == "acting") || len(x.titles) > 1) {
			news = append(news, x)
		}
	}
	slices.SortStableFunc(news, byVotes)
	for _, portrait := range []bool{true, false} {
		for _, x := range news {
			if (x.ProfilePath != "") == portrait {
				l.given[x.ID] = true
				l.people = append(l.people, x.summary())
			}
		}
	}
}

// peopleLists are the lists of the four trades.
type peopleLists struct {
	key string // of the settings they depend on: the tabKey of the Popular row
	at  time.Time

	mu      sync.Mutex
	lists   map[string]*tradeList
	films   map[int]bool   // already read
	page    int            // of films, the last one read
	done    bool           // no film left
	wanted  map[string]int // people to have, by trade
	waiting int            // pages that wait for the next group
	reading bool
	urgency *urgency      // of the group being read
	err     error         // that stopped the reading
	next    chan struct{} // closed, and replaced, after each group
}

func newPeopleLists(key string, at time.Time, rows []Row) *peopleLists {
	l := &peopleLists{key: key, at: at, lists: map[string]*tradeList{}, films: map[int]bool{}, wanted: map[string]int{}, next: make(chan struct{})}
	for _, r := range rows {
		x := &tradeList{given: map[int]bool{}, found: map[int]*candidate{}}
		for _, p := range r.People {
			x.given[p.ID] = true
			x.people = append(x.people, p)
		}
		l.lists[r.Key] = x
	}
	return l
}

// startsWith reports whether the lists begin with the people of the rows.
func (l *peopleLists) startsWith(rows []Row) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !slices.ContainsFunc(rows, func(r Row) bool {
		x := l.lists[r.Key]
		return x == nil || len(x.people) < len(r.People) ||
			!slices.EqualFunc(x.people[:len(r.People)], r.People, func(a, b PersonSummary) bool { return a.ID == b.ID })
	})
}

// People returns the people of a trade that follow the first ones, whose number is
// given by part.
func (d *Discover) People(ctx context.Context, c *Client, trade, part string) (*PeoplePart, error) {
	i := slices.IndexFunc(peopleRowDefs, func(d rowDef) bool { return d.key == trade })
	if i < 0 {
		return nil, i18n.New("invalid request")
	}
	from, _ := strconv.Atoi(part)
	from = max(from, 0)
	l, err := d.peopleLists(ctx, c, from == 0)
	if err != nil {
		return nil, err
	}
	p := &PeoplePart{Title: i18n.T(peopleRowDefs[i].label)}
	for first := true; ; first = false {
		l.mu.Lock()
		list := l.lists[trade].people
		enough := len(list) > from || l.done
		if !enough && !first && l.err != nil {
			err := l.err
			l.mu.Unlock()
			return nil, err
		}
		to := min(from+peoplePart, len(list))
		l.wanted[trade] = max(l.wanted[trade], max(from, to)+peopleAhead)
		d.readPeople(c, l)
		if enough {
			p.People = slices.Clone(list[min(from, len(list)):max(to, min(from, len(list)))])
			if !l.done || to < len(list) {
				p.Next = strconv.Itoa(to)
			}
			l.mu.Unlock()
			return p, nil
		}
		l.waiting++
		if l.urgency != nil {
			l.urgency.raise()
		}
		next := l.next
		l.mu.Unlock()
		select {
		case <-next:
		case <-ctx.Done():
		}
		l.mu.Lock()
		l.waiting--
		l.mu.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
}

// peopleLists returns the lists for the settings of c. The first part of a list
// starts anew with the Popular row when it has changed.
func (d *Discover) peopleLists(ctx context.Context, c *Client, first bool) (*peopleLists, error) {
	tab := Tab{"person", "popular"}
	key := tabKey(c, tab)
	d.mu.Lock()
	l := d.people
	d.mu.Unlock()
	if l != nil && l.key == key && !first {
		return l, nil
	}
	rows := make([]Row, 0, len(peopleRowDefs))
	if err := d.Rows(ctx, c, tab, func(news []Row) {
		rows = append(rows, slices.DeleteFunc(slices.Clone(news), func(r Row) bool { return r.Waiting })...)
	}); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if l = d.people; l == nil || l.key != key || d.now().Sub(l.at) >= peopleTTL || !l.startsWith(rows) {
		l = newPeopleLists(key, d.now(), rows)
		d.people = l
	}
	return l, nil
}

// readPeople reads films until each list has the people wanted, unless it is being
// done. The lists are locked.
func (d *Discover) readPeople(c *Client, l *peopleLists) {
	if l.reading || l.enough() || d.ctx.Err() != nil {
		return
	}
	l.reading, l.err = true, nil
	d.wg.Add(1)
	diag.Go("people", func() {
		defer d.wg.Done()
		err := i18n.New("internal error (details in the log, Activity › Log)")
		defer func() { // whatever happens: nobody waits for nothing
			l.mu.Lock()
			defer l.mu.Unlock()
			l.reading, l.err, l.urgency = false, err, nil
			l.wake()
		}()
		err = l.read(d.ctx, c, &d.credits)
	})
}

// enough reports whether nothing more is to be read. The lists are locked.
func (l *peopleLists) enough() bool {
	for key, n := range l.wanted {
		if len(l.lists[key].people) < n {
			return l.done
		}
	}
	return true
}

func (l *peopleLists) wake() {
	close(l.next)
	l.next = make(chan struct{})
}

// read reads a group of films after the other. Its requests give way to the others
// unless somebody waits for them.
func (l *peopleLists) read(ctx context.Context, c *Client, kept *creditsMemo) error {
	for {
		l.mu.Lock()
		if l.enough() {
			l.mu.Unlock()
			return nil
		}
		group, urgency := ahead(ctx)
		if l.urgency = urgency; l.waiting > 0 {
			urgency.raise()
		}
		first, last := l.page+1, l.page+1
		if l.page == 0 { // those of the Popular row together: the best known come first
			last = popularPages
		}
		l.mu.Unlock()
		titles, more, err := c.votedFilms(group, first, last, kept)
		if err != nil {
			return err
		}
		l.mu.Lock()
		titles = slices.DeleteFunc(titles, func(b *billing) bool { return l.films[b.ID] }) // the order may have changed meanwhile
		for _, b := range titles {
			l.films[b.ID] = true
		}
		for key, x := range l.lists {
			x.add(titles, key)
		}
		l.page, l.done = last, !more
		l.wake()
		l.mu.Unlock()
	}
}
