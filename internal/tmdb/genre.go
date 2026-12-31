package tmdb

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"

	"cinearr/internal/i18n"
)

// The page of a genre lists all its titles, those not released yet left out,
// in one of three orders. It is read part by part, as the user scrolls.

// Orders of the titles of a genre.
const (
	ByPopularity = "popularity" // that of its row
	ByRating     = "rating"     // the best rated first, among those with enough votes
	ByDate       = "date"       // month by month, from the last one to the first titles of the genre
)

const (
	filmVotes   = 1000 // least votes of a film by rating (rowDef.votes for some genres)
	seriesVotes = 200
	dateVotes   = 20 // least votes of a title by date

	// A month shows its titles with the most votes only, those of one page of
	// TMDB: without a limit, the old months would grow with time, as their
	// titles go on receiving votes.
	monthTitles = 20

	partTitles   = 14  // wanted in a part by date, and in the answer to a request: a page is seldom passed
	partRequests = 8   // most requests for a part
	maxSpan      = 600 // months asked at once
)

// GenrePart is a part of the titles of a genre.
type GenrePart struct {
	Title string // name of the genre
	Items []Summary
	Next  string // the next part, "" when there is none
}

// Genre returns a part of the titles of a genre: the first one, or the one
// that the part before named. key is that of the row of the genre.
func (c *Client) Genre(ctx context.Context, tv bool, key, order, part string, now time.Time) (*GenrePart, error) {
	defs := rowDefs(tv, "popular")
	i := slices.IndexFunc(defs, func(d rowDef) bool { return d.key == key })
	if i < 0 {
		return nil, i18n.New("unknown genre")
	}
	def := defs[i]
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	names := make(chan map[int]string, 1)
	go func() { names <- c.genreNames(ctx, tv) }()
	var p GenrePart
	var err error
	if order == ByDate {
		p.Items, p.Next, err = c.genreByDate(ctx, def, tv, part, now)
	} else {
		p.Items, p.Next, err = c.genrePage(ctx, def, tv, order, part, now)
	}
	if err != nil {
		cancel()
		<-names // nothing goes on behind
		return nil, err
	}
	p.Title = cmp.Or(def.title(<-names, c.interfaceLanguage()), i18n.T(def.label))
	return &p, nil
}

// genrePage reads a page of TMDB, which orders the titles by popularity or by
// rating.
func (c *Client) genrePage(ctx context.Context, def rowDef, tv bool, order, part string, now time.Time) (items []Summary, next string, err error) {
	n, _ := strconv.Atoi(part)
	n = max(n, 1)
	q := def.query()
	q.Set(dateField(tv)+".lte", day(now))
	if order == ByRating {
		votes := cmp.Or(def.votes, filmVotes)
		if tv {
			votes = seriesVotes
		}
		q.Set("sort_by", "vote_average.desc")
		q.Set("vote_count.gte", strconv.Itoa(votes))
	}
	items, more, err := c.discover(ctx, tv, q, n)
	if more { // never after the last page that TMDB gives
		next = strconv.Itoa(n + 1)
	}
	return slices.DeleteFunc(items, func(s Summary) bool { return !s.Released(now) }), next, err
}

// month is a month, counted from the year 0.
type month int

func monthOf(t time.Time) month { return month(t.Year()*12 + int(t.Month()) - 1) }

func (m month) first() time.Time {
	return time.Date(int(m)/12, time.Month(int(m)%12+1), 1, 0, 0, 0, 0, time.UTC)
}

// months is what is left to read of a genre by date.
type months struct {
	last, first month
	span        int // months asked at once
}

func (m months) String() string { return fmt.Sprintf("%d:%d:%d", m.last, m.first, m.span) }

// genreByDate reads the next months, from the last one.
//
// A genre may have twenty titles in a month, or in ten years: the requests ask
// for more months at once while TMDB has few titles to give, so that nobody
// waits through empty months. When it has more than a page of them, the months
// are asked again in smaller numbers, down to one at a time: each month has
// the titles it would have if it was asked alone.
func (c *Client) genreByDate(ctx context.Context, def rowDef, tv bool, part string, now time.Time) (items []Summary, next string, err error) {
	date := dateField(tv)
	search := func(order string) url.Values {
		q := def.query()
		q.Set("sort_by", order)
		q.Set("vote_count.gte", strconv.Itoa(dateVotes))
		q.Set(date+".lte", day(now))
		return q
	}
	left := months{last: monthOf(now), span: 1}
	if part == "" {
		oldest, _, err := c.discover(ctx, tv, search(date+".asc"), 1)
		if err != nil {
			return nil, "", err
		}
		oldest = slices.DeleteFunc(oldest, func(s Summary) bool { return !s.Released(now) })
		if len(oldest) == 0 {
			return []Summary{}, "", nil
		}
		left.first = oldest[0].month()
	} else if n, _ := fmt.Sscanf(part, "%d:%d:%d", &left.last, &left.first, &left.span); n != 3 ||
		left.first < 0 || left.first > left.last || left.last > monthOf(now) || left.span < 1 || left.span > maxSpan {
		return nil, "", i18n.New("invalid request")
	}
	items = []Summary{}
	for range partRequests {
		from := max(left.last-month(left.span)+1, left.first)
		q := search("vote_count.desc")
		q.Set(date+".gte", day(from.first()))
		if end := (left.last + 1).first().AddDate(0, 0, -1); end.Before(now) {
			q.Set(date+".lte", day(end))
		}
		list, more, err := c.discover(ctx, tv, q, 1)
		if err != nil {
			return nil, "", err
		}
		if more && from < left.last {
			left.span = int(left.last-from+1) / 2
			continue
		}
		list = slices.DeleteFunc(list, func(s Summary) bool {
			return !s.Released(now) || s.month() < from || s.month() > left.last
		})
		slices.SortStableFunc(list, func(a, b Summary) int { return cmp.Compare(b.ReleaseDate, a.ReleaseDate) })
		items = append(items, list[:min(len(list), monthTitles)]...)
		if left.last = from - 1; left.last < left.first {
			return items, "", nil
		}
		left.span = max(min(left.span*partTitles/max(len(list), 1), 4*left.span, maxSpan), 1)
		if len(items) >= partTitles {
			break
		}
	}
	return items, left.String(), nil
}

// month is that of the release, or of the first episode.
func (s Summary) month() month {
	d, err := time.Parse("2006-01-02", s.ReleaseDate[:min(len(s.ReleaseDate), 10)])
	if err != nil {
		return -1
	}
	return monthOf(d)
}
