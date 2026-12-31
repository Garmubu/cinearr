package tmdb

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cinearr/internal/tmdb/tmdbtest"
)

// votedTMDB has films with any number of votes, one out of fifty marked as adult.
func votedTMDB(t *testing.T, films int) *tmdbtest.TMDB {
	f := &tmdbtest.TMDB{}
	for i := range films {
		genre := 18
		if i%30 == 0 { // a documentary has no actors
			genre = genreDocumentary
		}
		f.Films = append(f.Films, tmdbtest.Title{ID: i + 1, Name: fmt.Sprint("Film ", i+1), Date: "2001-01-01", Genres: []int{genre}, Votes: (i*7919)%films*10 + 10, Adult: i%50 == 0})
	}
	useServer(t, httptest.NewServer(f))
	return f
}

// creditsAsked counts the credits asked since the last call; twice for one is an error.
func creditsAsked(t *testing.T, f *tmdbtest.TMDB) (n int) {
	t.Helper()
	seen := map[string]bool{}
	for _, u := range f.Asked() {
		if strings.HasPrefix(u.Path, "/movie/") {
			if n++; seen[u.Path] {
				t.Errorf("%s asked twice", u.Path)
			}
			seen[u.Path] = true
		}
	}
	return n
}

// people reads the list of a trade until it has n people, or to its end.
func people(t *testing.T, d *Discover, c *Client, trade string, n int) (ids []int) {
	t.Helper()
	next := ""
	for len(ids) < n {
		p, err := d.People(context.Background(), c, trade, next)
		if err != nil {
			t.Fatalf("%s from %q: %v", trade, next, err)
		}
		for _, x := range p.People {
			if x.Name != fmt.Sprint("Person ", x.ID) || len(x.KnownFor) == 0 {
				t.Errorf("%+v", x)
			}
			ids = append(ids, x.ID)
		}
		if next = p.Next; next == "" {
			break
		}
	}
	return ids
}

// wantPeople is the list of a trade worked out from the credits: the films with the
// most votes, two hundred then twenty by twenty; in each group, the new people with
// the most films first.
func wantPeople(f *tmdbtest.TMDB, trade string) (ids []int) {
	job := map[string]string{"directing": "Director", "music": "Original Music Composer", "writing": "Screenplay"}[trade]
	films := slices.Clone(f.Films)
	slices.SortStableFunc(films, func(a, b tmdbtest.Title) int { return cmp.Compare(b.Votes, a.Votes) })
	type person struct{ id, films, votes, order int }
	all, given := map[int]*person{}, map[int]bool{}
	for from := 0; from < len(films); {
		to := min(from+20, len(films))
		if from == 0 {
			to = min(200, len(films))
		}
		here := map[int]bool{}
		for _, film := range films[from:to] {
			if film.Adult || film.Genres[0] == genreDocumentary {
				continue
			}
			list := tmdbtest.Credits(film.ID)["crew"].([]map[string]any)
			if job == "" {
				list = tmdbtest.Credits(film.ID)["cast"].([]map[string]any)
			}
			inFilm := map[int]bool{}
			for _, x := range list {
				id := x["id"].(int)
				if job != "" && x["job"] != job || inFilm[id] || len(inFilm) == 4 {
					continue
				}
				inFilm[id] = true
				if all[id] == nil {
					all[id] = &person{id: id, order: len(all)}
				}
				all[id].films++
				all[id].votes += film.Votes
				here[id] = true
			}
		}
		var news []*person
		for id := range here {
			if actor := id < tmdbtest.Directors; !given[id] && (actor == (job == "") || all[id].films > 1) {
				news = append(news, all[id])
			}
		}
		portrait := func(p *person) int { return map[bool]int{true: 0, false: 1}[p.id%7 > 0] }
		slices.SortFunc(news, func(a, b *person) int {
			return cmp.Or(cmp.Compare(portrait(a), portrait(b)), cmp.Compare(b.films, a.films), cmp.Compare(b.votes, a.votes), cmp.Compare(a.order, b.order))
		})
		for _, p := range news {
			given[p.id] = true
			ids = append(ids, p.id)
		}
		from = to
	}
	return ids
}

// apart tells where two lists part.
func apart(got, want []int) string {
	i := 0
	for i < min(len(got), len(want)) && got[i] == want[i] {
		i++
	}
	return fmt.Sprintf("%d in common, then %v, want %v", i, got[i:min(i+5, len(got))], want[i:min(i+5, len(want))])
}

// The list of each trade starts with its Popular row and goes on with the films that
// follow: nobody comes twice, and nobody comes from another trade.
func TestPeopleLists(t *testing.T) {
	f := votedTMDB(t, 1500)
	file := filepath.Join(t.TempDir(), "discover.json")
	d := openDiscover(t, file)
	c := New("key", "en-US")
	rows, err := tabOf(context.Background(), d, c, Tab{"person", "popular"})
	if err != nil {
		t.Fatal(err)
	}
	lists := map[string][]int{}
	for _, r := range rows {
		got := people(t, d, c, r.Key, 500)
		for i, p := range r.People {
			if got[i] != p.ID {
				t.Errorf("%s: %v does not start with the row", r.Key, got[:RowSize])
				break
			}
		}
		if want := wantPeople(f, r.Key); len(got) < 500 || !slices.Equal(got, want[:min(len(got), len(want))]) {
			t.Errorf("%s: %d people, not those expected\n%s", r.Key, len(got), apart(got, want))
		}
		if slices.ContainsFunc(got, func(id int) bool { return id >= tmdbtest.Novelists }) {
			t.Errorf("%s: novelists", r.Key)
		}
		lists[r.Key] = got
	}
	d.Close()
	if n := creditsAsked(t, f); n == 0 || n > 1500 { // each film once for the four trades
		t.Errorf("%d credits asked", n)
	}

	// the next launch asks for no credits, and gives the same people
	d = openDiscover(t, file)
	c = New("key", "en-US")
	for key, want := range lists {
		if got := people(t, d, c, key, 500); !slices.Equal(got[:500], want[:500]) {
			t.Errorf("%s, next launch: %s", key, apart(got, want))
		}
	}
	d.Close()
	if n := creditsAsked(t, f); n > 100 { // those read ahead
		t.Errorf("next launch: %d credits asked", n)
	}

	// too old, they are read again
	d = openDiscover(t, file)
	d.now = func() time.Time { return wallClock().Add(creditsTTL + time.Hour) }
	people(t, d, New("key", "en-US"), "music", 30)
	d.Close()
	if n := creditsAsked(t, f); n < 150 {
		t.Errorf("a month later: %d credits asked", n)
	}

	// a damaged file is ignored, and written again
	kept := filepath.Join(filepath.Dir(file), "credits.json")
	if err := os.WriteFile(kept, []byte(`{"version":1,"films":{"en`), 0o600); err != nil {
		t.Fatal(err)
	}
	d = openDiscover(t, file)
	people(t, d, New("key", "en-US"), "music", 30)
	d.Close()
	if data, err := os.ReadFile(kept); err != nil || len(data) < 10000 {
		t.Errorf("%d bytes, %v", len(data), err)
	}
}

// peopleSettled waits for the end of what is read ahead.
func peopleSettled(t *testing.T, d *Discover) {
	t.Helper()
	settled(t, d)
	for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(5 * time.Millisecond) {
		d.mu.Lock()
		l := d.people
		d.mu.Unlock()
		l.mu.Lock()
		reading := l.reading
		l.mu.Unlock()
		if !reading {
			return
		}
	}
	t.Fatal("films are still being read")
}

// The end of the films is that of the list; an unknown trade is refused.
func TestPeopleListsEnd(t *testing.T) {
	f := votedTMDB(t, 260)
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "en-US")
	for _, trade := range []string{"acting", "directing", "music", "writing"} {
		if got, want := people(t, d, c, trade, 1e6), wantPeople(f, trade); !slices.Equal(got, want) {
			t.Errorf("%s: %d people, want %d", trade, len(got), len(want))
		}
		if p, err := d.People(context.Background(), c, trade, "99999"); err != nil || len(p.People) != 0 || p.People == nil || p.Next != "" {
			t.Errorf("after the end: %+v, %v", p, err)
		}
	}
	for _, trade := range []string{"", "top", "sound"} {
		if p, err := d.People(context.Background(), c, trade, ""); err == nil {
			t.Errorf("%q: %+v", trade, p)
		}
	}
	if p, err := d.People(context.Background(), New("", "en-US"), "acting", ""); err == nil {
		t.Errorf("without a key: %+v", p)
	}
}

// Films are read a little ahead of the page, not more; the four trades use the same.
func TestPeopleListsAhead(t *testing.T) {
	f := votedTMDB(t, 3000)
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "en-US")
	quiet := func() int {
		t.Helper()
		peopleSettled(t, d)
		return creditsAsked(t, f)
	}
	if p, err := d.People(context.Background(), c, "music", ""); err != nil || p.Title != "Composers" || len(p.People) < RowSize {
		t.Fatalf("%+v, %v", p, err)
	}
	if n := quiet(); n < 150 || n > 400 {
		t.Errorf("first part: %d credits asked", n)
	}
	if _, err := d.People(context.Background(), c, "acting", ""); err != nil {
		t.Fatal(err)
	}
	if n := quiet(); n != 0 {
		t.Errorf("another trade: %d credits asked", n)
	}
	people(t, d, c, "music", 200)
	d.mu.Lock()
	l := d.people
	d.mu.Unlock()
	quiet()
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.lists["music"].people); n < 200 || n > 200+peoplePart+peopleAhead+40 {
		t.Errorf("%d people read for a page that shows 200", n)
	}
}

// An error of TMDB loses nothing: the list goes on where it was. A page that is left
// waits for nothing.
func TestPeopleListsErrors(t *testing.T) {
	f := votedTMDB(t, 900)
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "en-US")
	var down, slow atomic.Bool
	f.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if slow.Load() {
			time.Sleep(300 * time.Millisecond)
		}
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
		}
		return down.Load()
	}
	down.Store(true)
	if p, err := d.People(context.Background(), c, "directing", ""); err == nil {
		t.Fatalf("TMDB down: %+v", p)
	}
	down.Store(false)
	var ids []int
	next, failures := "", 0
	for n := 0; ; n++ {
		down.Store(n%3 == 1)
		p, err := d.People(context.Background(), c, "directing", next)
		if err != nil {
			failures++
			continue
		}
		for _, x := range p.People {
			ids = append(ids, x.ID)
		}
		if next = p.Next; next == "" {
			break
		}
	}
	if want := wantPeople(f, "directing"); !slices.Equal(ids, want) || failures == 0 {
		t.Errorf("%d failures: %d people, want %d", failures, len(ids), len(want))
	}

	down.Store(false)
	d = openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c = New("key", "fr-FR")
	if _, err := d.People(context.Background(), c, "music", ""); err != nil {
		t.Fatal(err)
	}
	slow.Store(true)
	ctx, leave := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer leave()
	start := time.Now()
	if p, err := d.People(ctx, c, "music", "600"); err == nil || time.Since(start) > 250*time.Millisecond {
		t.Errorf("page left: %+v after %s", p, time.Since(start))
	}
	slow.Store(false)
}

// The lists start anew when the Popular row has changed, or with other settings.
func TestPeopleListsAnew(t *testing.T) {
	f := votedTMDB(t, 400)
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "en-US")
	first := people(t, d, c, "acting", 60)
	d.mu.Lock()
	was := d.people
	d.mu.Unlock()
	people(t, d, c, "acting", 60)
	if d.people != was {
		t.Error("read again for nothing")
	}
	peopleSettled(t, d)
	// a day later, the row is read again for the next visit; other films have the votes
	for i := range f.Films {
		f.Films[i].Votes = (i*104729)%400 + 1
	}
	f.Forget()
	d.now = func() time.Time { return wallClock().Add(25 * time.Hour) }
	if _, err := tabOf(context.Background(), d, c, Tab{"person", "popular"}); err != nil {
		t.Fatal(err)
	}
	settled(t, d)
	again := people(t, d, c, "acting", 60)
	if want := wantPeople(f, "acting"); !slices.Equal(again, want[:len(again)]) || slices.Equal(again, first) {
		t.Errorf("a day later: %s", apart(again, want))
	}
	shown := people(t, d, New("key", "en-US").ShowAdult(true), "acting", 1e6)
	if hidden := people(t, d, c, "acting", 1e6); len(shown) <= len(hidden) {
		t.Errorf("%d people with the films marked as adult, %d without", len(shown), len(hidden))
	}
}
