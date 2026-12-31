package tmdb

import (
	"cmp"
	"context"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The titles of a genre by rating follow a weighted rating, as on IMDb or
// MyAnimeList: (v × R + m × C) / (v + m), where R is the rating of the title, v
// its votes, C the mean rating and m the weight of this mean. A title with few
// votes stays near the mean, behind the classics that everybody has rated.
//
// TMDB cannot give this order: its own one, by R, is read page after page, and
// a title waits until no other one still to be read may come before it. What is
// in order never changes.

// weight is the mean rating C, in thousandths, and its weight m, in votes.
type weight struct{ mean, votes int64 }

// Worked out from public data of TMDB: 14,323 films, and 1,400 series.
var (
	filmWeight   = weight{6600, 1000}
	seriesWeight = weight{7700, 200}
)

const (
	ratedPages = 3  // of TMDB, asked at the same time
	ratedPart  = 40 // most titles in a part
	ratedKept  = 30 * time.Minute
)

// score is a weighted rating, as a fraction: two of them are compared exactly.
type score struct{ sum, votes int64 }

func (w weight) score(rating, votes int64) score {
	return score{votes*rating + w.votes*w.mean, votes + w.votes}
}

func (a score) compare(b score) int { return cmp.Compare(a.sum*b.votes, b.sum*a.votes) }

// thousandths is a rating as TMDB gives it, with three decimals at most.
func thousandths(rating float64) int64 { return int64(math.Round(rating * 1000)) }

// best is the highest score of a title still to be read, when the last one read
// is rated rating and none has less than least votes. Above the mean, votes bring
// it near its rating; below, they take it away from the mean.
func (w weight) best(rating, least int64) score {
	if rating >= w.mean {
		return score{rating, 1}
	}
	return w.score(rating, least)
}

// ratedList is the titles of a genre by weighted rating, as far as TMDB was read.
type ratedList struct {
	turn  chan struct{} // held by the one who reads TMDB
	used  time.Time
	order []Summary    // in their place for good
	held  []Summary    // others may come before them
	seen  map[int]bool // a title may be on two pages, when the order has just changed
	page  int          // the last one read
	last  int64        // rating of the last title read
	done  bool
}

// ratedLists are those opened, by genre. One that nobody uses any more is forgotten.
type ratedLists struct {
	mu sync.Mutex
	m  map[string]*ratedList
}

// get returns the list of a genre: a new one for its first part, once the one
// known is old.
func (l *ratedLists) get(key string, first bool, now time.Time) *ratedList {
	l.mu.Lock()
	defer l.mu.Unlock()
	maps.DeleteFunc(l.m, func(k string, x *ratedList) bool { return (k != key || first) && now.Sub(x.used) >= ratedKept })
	x := l.m[key]
	if x == nil {
		x = &ratedList{turn: make(chan struct{}, 1), seen: map[int]bool{}, last: math.MaxInt32}
		if l.m == nil {
			l.m = map[string]*ratedList{}
		}
		l.m[key] = x
	}
	x.used = now
	return x
}

// genreByRating returns the titles that follow the first ones, whose number is
// given by part.
func (c *Client) genreByRating(ctx context.Context, def rowDef, tv bool, part string, now time.Time) (items []Summary, next string, err error) {
	from, _ := strconv.Atoi(part)
	from = max(from, 0)
	w, least := filmWeight, cmp.Or(def.votes, filmVotes)
	if tv {
		w, least = seriesWeight, seriesVotes
	}
	q := def.query()
	q.Set(dateField(tv)+".lte", day(now))
	q.Set("sort_by", "vote_average.desc")
	q.Set("vote_count.gte", strconv.Itoa(least))

	l := c.rated.get(kindOf(tv)+"|"+def.key, from == 0, now)
	select {
	case l.turn <- struct{}{}:
		defer func() { <-l.turn }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	for asked := 0; asked < partRequests && !l.done && len(l.order) < from+partTitles; asked += ratedPages {
		if err := l.read(ctx, c, tv, q, now, w, int64(least)); err != nil {
			return nil, "", err
		}
	}
	items = slices.Clone(l.order[min(from, len(l.order)):min(from+ratedPart, len(l.order))])
	if items == nil {
		items = []Summary{}
	}
	if from += len(items); !l.done || from < len(l.order) {
		next = strconv.Itoa(from)
	}
	return items, next, nil
}

// read asks TMDB for its next pages, and puts in their place the titles that
// nothing can precede any more. When a page fails, those before it are kept.
func (l *ratedList) read(ctx context.Context, c *Client, tv bool, q url.Values, now time.Time, w weight, least int64) error {
	type answer struct {
		items []Summary
		more  bool
		err   error
	}
	var pages [ratedPages]answer
	var wg sync.WaitGroup
	for i := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := &pages[i]
			p.items, p.more, p.err = c.discover(ctx, tv, maps.Clone(q), l.page+1+i)
		}()
	}
	wg.Wait()
	var err error
	for _, p := range pages {
		if err = p.err; err != nil {
			break
		}
		l.page++
		for _, s := range p.items {
			l.last = min(l.last, thousandths(s.VoteAverage))
			if !l.seen[s.ID] && s.Released(now) {
				l.seen[s.ID] = true
				s.Overview, s.BackdropPath = "", "" // not on the cards: thousands of them stay in memory
				l.held = append(l.held, s)
			}
		}
		if l.done = !p.more; l.done {
			break
		}
	}
	of := func(s Summary) score { return w.score(thousandths(s.VoteAverage), int64(s.VoteCount)) }
	slices.SortStableFunc(l.held, func(a, b Summary) int {
		return cmp.Or(of(b).compare(of(a)), cmp.Compare(b.VoteCount, a.VoteCount))
	})
	n, best := 0, w.best(l.last, least)
	// one that is equal waits too: the other may have more votes
	for n < len(l.held) && (l.done || of(l.held[n]).compare(best) > 0) {
		n++
	}
	l.order = append(l.order, l.held[:n]...)
	l.held = slices.Delete(l.held, 0, n)
	return err
}
