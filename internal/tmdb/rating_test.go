package tmdb

import (
	"cmp"
	"context"
	"math"
	"math/big"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"cinearr/internal/tmdb/tmdbtest"
)

// sortRated orders all the titles at once by weighted rating, worked out apart
// from the code; those that are equal stay in the order of TMDB.
func sortRated(list []tmdbtest.Title, tv bool) {
	mean, weight := big.NewRat(66, 10), int64(1000)
	if tv {
		mean, weight = big.NewRat(77, 10), 200
	}
	of := map[int]*big.Rat{}
	for _, t := range list {
		sum := new(big.Rat).Mul(big.NewRat(int64(math.Round(t.Rating*1000)), 1000), big.NewRat(int64(t.Votes), 1))
		sum.Add(sum, new(big.Rat).Mul(mean, big.NewRat(weight, 1)))
		of[t.ID] = sum.Quo(sum, big.NewRat(int64(t.Votes)+weight, 1))
	}
	slices.SortStableFunc(list, func(a, b tmdbtest.Title) int { return cmp.Compare(b.Rating, a.Rating) })
	slices.SortStableFunc(list, func(a, b tmdbtest.Title) int { return cmp.Or(of[b.ID].Cmp(of[a.ID]), cmp.Compare(b.Votes, a.Votes)) })
}

// rated is a TMDB with one genre, whose titles have ratings and votes as real
// ones do: most of them near the mean, many of them equal.
func rated(t *testing.T, seed uint64, n int, tv bool) *tmdbtest.TMDB {
	r := rand.New(rand.NewPCG(seed, 2))
	f := &tmdbtest.TMDB{}
	mean, least := 6.6, 1000
	if tv {
		mean, least = 7.7, 200
	}
	var list []tmdbtest.Title
	for i := range n {
		rating := math.Round((mean+0.8*r.NormFloat64())*10) / 10 // one decimal: many are equal
		if i%2 == 0 {
			rating = math.Round((mean+0.8*r.NormFloat64())*1000) / 1000
		}
		votes := least + r.IntN(50)
		if i%3 > 0 {
			votes = least + int(float64(least)*r.ExpFloat64()*3)
		}
		list = append(list, tmdbtest.Title{ID: i + 1, Date: "2020-01-01", Genres: []int{18}, Votes: votes, Rating: min(max(rating, 0), 10), Adult: i%40 == 0})
	}
	if tv {
		f.Series = list
	} else {
		f.Films = list
	}
	useServer(t, httptest.NewServer(f))
	return f
}

// The order read page after page is that of all the titles sorted at once,
// whatever the ratings and the votes; none is missing nor given twice.
func TestRatedOrder(t *testing.T) {
	for seed := range uint64(12) {
		tv, n := seed%2 == 1, []int{1, 19, 20, 60, 61, 400, 1500}[seed%7]
		f := rated(t, seed, n, tv)
		titles, least := f.Films, 1000
		if tv {
			titles, least = f.Series, 200
		}
		got := all(t, New("key", "en-US"), tv, "drama", ByRating)
		if expected := want(titles, tv, 18, least, ByRating); !slices.Equal(got, expected) {
			t.Errorf("seed %d: %d titles, want %d\n%.300v\n%.300v", seed, len(got), len(expected), got, expected)
		}
	}
}

// Votes count: a title that few people rated high comes after a classic.
func TestRatedVotes(t *testing.T) {
	f := &tmdbtest.TMDB{Series: []tmdbtest.Title{
		{ID: 1, Rating: 8.7, Votes: 250}, {ID: 2, Rating: 8.6, Votes: 4000}, {ID: 3, Rating: 9.5, Votes: 199}, {ID: 4, Rating: 7.7, Votes: 300}, {ID: 5, Rating: 7.7, Votes: 9000},
		{ID: 6, Rating: 5, Votes: 210}, {ID: 7, Rating: 5, Votes: 9000},
	}, Films: []tmdbtest.Title{{ID: 1, Rating: 8.7, Votes: 1000}, {ID: 2, Rating: 8.2, Votes: 8000}, {ID: 3, Rating: 9.9, Votes: 999}}}
	for _, list := range [][]tmdbtest.Title{f.Series, f.Films} {
		for i := range list {
			list[i].Date, list[i].Genres = "2020-01-01", []int{16}
		}
	}
	useServer(t, httptest.NewServer(f))
	c := New("key", "en-US")
	if got := all(t, c, true, "animation", ByRating); !slices.Equal(got, []int{2, 1, 5, 4, 6, 7}) {
		t.Errorf("series: %v", got)
	}
	if got := all(t, c, false, "animation", ByRating); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("films: %v", got)
	}
	p, err := c.Genre(context.Background(), true, "animation", ByRating, "", genreNow)
	if err != nil || p.Items[1].VoteAverage != 8.7 {
		t.Errorf("the rating shown is that of TMDB: %+v, %v", p, err)
	}
}

// The first part takes few requests; what is known is not asked again, and the
// list is read again once it is old.
func TestRatedRequests(t *testing.T) {
	f := rated(t, 1, 2000, false)
	c := New("key", "en-US")
	part := func(from string, now time.Time) *GenrePart {
		t.Helper()
		p, err := c.Genre(context.Background(), false, "drama", ByRating, from, now)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := part("", genreNow)
	asked := searches(f)
	if asked > 2*ratedPages || len(first.Items) < partTitles {
		t.Errorf("first part: %d titles in %d requests", len(first.Items), asked)
	}
	second := part(first.Next, genreNow)
	searches(f)
	if again := part("", genreNow.Add(time.Minute)); searches(f) != 0 || !slices.Equal(again.Items[:len(first.Items)], first.Items) {
		t.Error("asked again")
	}
	// a page left open for long goes on where it was; another one starts anew
	later := genreNow.Add(2 * ratedKept)
	if p := part(first.Next, later); searches(f) != 0 || p.Items[0].ID != second.Items[0].ID {
		t.Error("the page left open starts again")
	}
	c.cache = map[string]cached{}
	if part("", later.Add(2*ratedKept)); searches(f) != asked {
		t.Error("an old list is not read again")
	}
	// a part far away, after Cinearr was started again
	c = New("key", "en-US")
	ids, next := []int{}, "500"
	for len(ids) < 100 {
		p := part(next, genreNow)
		for _, s := range p.Items {
			ids = append(ids, s.ID)
		}
		next = p.Next
	}
	if expected := want(f.Films, false, 18, 1000, ByRating); !slices.Equal(ids, expected[500:500+len(ids)]) {
		t.Errorf("from the title 500: %v", ids)
	}
	for _, from := range []string{"x", "-5"} {
		if p := part(from, genreNow); p.Items[0].ID != first.Items[0].ID {
			t.Errorf("part %q", from)
		}
	}
	if p := part("99999", genreNow); len(p.Items) != 0 {
		t.Errorf("after the end: %+v", p)
	}
}

// An error of TMDB loses nothing: the list goes on from the page that failed.
func TestRatedErrors(t *testing.T) {
	f := rated(t, 3, 900, false)
	c := New("key", "en-US")
	var down atomic.Int32 // the page that fails
	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 || int32(page) != down.Load() {
			return false
		}
		w.WriteHeader(http.StatusBadGateway)
		return true
	}
	var ids []int
	next, failures := "", 0
	for page := int32(2); ; page += 5 {
		down.Store(page)
		p, err := c.Genre(context.Background(), false, "drama", ByRating, next, genreNow)
		if err != nil {
			failures++
			down.Store(0)
			if p, err = c.Genre(context.Background(), false, "drama", ByRating, next, genreNow); err != nil {
				t.Fatal(err)
			}
		}
		for _, s := range p.Items {
			ids = append(ids, s.ID)
		}
		if next = p.Next; next == "" {
			break
		}
	}
	if expected := want(f.Films, false, 18, 1000, ByRating); !slices.Equal(ids, expected) || failures == 0 {
		t.Errorf("%d failures: %d titles, want %d", failures, len(ids), len(expected))
	}
}
