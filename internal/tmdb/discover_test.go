package tmdb

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowTMDB is a TMDB whose lists have ten Japanese titles each and that
// takes its time to answer.
type slowTMDB struct {
	delay  time.Duration
	down   atomic.Bool  // answers nothing but errors
	series atomic.Int32 // added to the ids: other titles

	mu    sync.Mutex
	paths []string      // the requests, in order
	hold  chan struct{} // when set, the posters wait for its end
	held  string        // only those of this path, when set
	fail  func(r *http.Request) int
}

func (f *slowTMDB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	hold, held, fail := f.hold, f.held, f.fail
	f.mu.Unlock()
	time.Sleep(f.delay)
	images := strings.HasSuffix(r.URL.Path, "/images")
	if images && hold != nil && strings.HasPrefix(r.URL.Path, held) {
		<-hold
	}
	if fail != nil {
		if status := fail(r); status != 0 {
			w.WriteHeader(status)
			return
		}
	}
	switch {
	case f.down.Load():
		w.WriteHeader(http.StatusBadGateway)
	case strings.HasPrefix(r.URL.Path, "/genre/"):
		_, _ = w.Write([]byte(`{"genres":[{"id":16,"name":"Animation (` + r.URL.Query().Get("language") + `)"}]}`))
	case images:
		id := strings.Split(r.URL.Path, "/")[2]
		if strings.HasSuffix(id, "9") { // no poster of its language
			_, _ = w.Write([]byte(`{"posters":[]}`))
			return
		}
		fmt.Fprintf(w, `{"posters":[{"file_path":"/ja-%s.jpg","iso_639_1":"ja"}]}`, id)
	case strings.HasPrefix(r.URL.Path, "/person/"):
		id := strings.Split(r.URL.Path, "/")[2]
		k := film(1, "Known "+id, 10, fields{"department": "Sound", "job": "Original Music Composer"})
		_ = json.NewEncoder(w).Encode(fields{"id": 1, "name": "P", "combined_credits": fields{"cast": []fields{k}, "crew": []fields{k}}})
	case strings.HasPrefix(r.URL.Path, "/movie/"), strings.HasSuffix(r.URL.Path, "/aggregate_credits"): // one person of each trade
		id, _ := strconv.Atoi(strings.Split(r.URL.Path, "/")[2])
		person := func(n int, more fields) fields {
			more["id"], more["name"], more["profile_path"] = 10*id+n, fmt.Sprint("P", 10*id+n), "/p.jpg"
			return more
		}
		cast := []fields{person(1, fields{"known_for_department": "Acting"})}
		crew := []fields{person(2, fields{"job": "Director"}), person(3, fields{"job": "Original Music Composer"}), person(4, fields{"job": "Writer"})}
		_ = json.NewEncoder(w).Encode(fields{"credits": fields{"cast": cast, "crew": crew}, "cast": cast, "crew": crew})
	default:
		genre, _ := strconv.Atoi(strings.Split(r.URL.Query().Get("with_genres"), "|")[0])
		var res []map[string]any
		for i := range RowSize {
			id := 1000*(genre+1) + i + 100*int(f.series.Load())
			res = append(res, map[string]any{"id": id, "title": fmt.Sprint("T", id), "name": fmt.Sprint("T", id), "original_language": "ja",
				"release_date": "2001-01-01", "first_air_date": "2001-01-01", "poster_path": fmt.Sprintf("/fr-%d.jpg", id)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": res, "total_pages": 1})
	}
}

// asked counts the requests since the last call, posters apart.
func (f *slowTMDB) asked() (lists, images int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.paths {
		if strings.HasSuffix(p, "/images") {
			images++
		} else {
			lists++
		}
	}
	f.paths = nil
	return lists, images
}

func newSlowTMDB(t *testing.T) *slowTMDB {
	f := &slowTMDB{}
	useServer(t, httptest.NewServer(f))
	return f
}

// useServer sends the requests to srv until the end of the test, which closes
// it, with nothing in memory and as fast as it answers: the tests make many.
func useServer(t *testing.T, srv *httptest.Server) {
	old, rate, less := APIBase, maxRate, aheadRate
	APIBase, maxRate, aheadRate = srv.URL, 100000, 100000
	posters.m = nil
	requests.reset()
	t.Cleanup(func() { srv.Close(); APIBase, maxRate, aheadRate = old, rate, less; posters.m = nil; requests.reset() })
}

// reset forgets the requests of the last second.
func (g *gate) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.starts, g.pause = nil, time.Time{}
}

// openDiscover starts as Cinearr does, with nothing in memory.
func openDiscover(t *testing.T, file string) *Discover {
	t.Helper()
	posters.m = nil
	d := NewDiscover(file, t.Logf)
	t.Cleanup(d.Close)
	return d
}

// put adds to rows those that have just come, as the page does: each one
// after the others, or in the place that it has already.
func put(rows, news []Row) []Row {
	for _, r := range news {
		if i := slices.IndexFunc(rows, func(x Row) bool { return x.Key == r.Key }); i >= 0 {
			rows[i] = r
		} else {
			rows = append(rows, r)
		}
	}
	return rows
}

// readTab returns the rows of a tab read from TMDB, without keeping them.
func readTab(c *Client, t Tab, now time.Time) []Row {
	r := newReading(t.defs())
	c.fetchTab(context.Background(), t, t.defs(), now, nil, r)
	return r.rows
}

// tabOf returns the rows of a tab once they are all there.
func tabOf(ctx context.Context, d *Discover, c *Client, t Tab) (rows []Row, err error) {
	err = d.Rows(ctx, c, t, func(news []Row) { rows = put(rows, news) })
	return rows, err
}

func rowsOf(t *testing.T, d *Discover, c *Client, tv bool) []Row {
	t.Helper()
	rows, err := tabOf(context.Background(), d, c, Tab{kindOf(tv), "trending"})
	if err != nil || len(rows) != len(rowDefs(tv, "trending")) {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for _, r := range rows {
		if r.Title == "" || r.Error == "" && len(r.Items) != RowSize {
			t.Fatalf("%+v", r)
		}
	}
	return rows
}

// settled waits for the end of the loadings.
func settled(t *testing.T, d *Discover) {
	t.Helper()
	for range 500 {
		d.mu.Lock()
		n := len(d.loads)
		d.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still loading")
}

func filmPoster(c *Client, rows []Row) (string, bool) { return c.Poster(false, rows[1].Items[0]) }

// The first visit gives the titles without waiting for a poster; the posters
// are read even if the page is left; after a restart, everything is there
// without any request, whether or not TMDB answers.
func TestDiscoverKept(t *testing.T) {
	f := newSlowTMDB(t)
	file := filepath.Join(t.TempDir(), "cache", "discover.json")
	c := New("key", "fr-FR")
	d := openDiscover(t, file)

	f.hold = make(chan struct{})
	page, leave := context.WithCancel(context.Background())
	rows, err := tabOf(page, d, c, Tab{"movie", "trending"})
	leave()
	if err != nil || len(rows) != len(movieRowDefs) {
		t.Fatal(rows, err)
	}
	if p, known := filmPoster(c, rows); known || p != "/fr-29000.jpg" {
		t.Errorf("poster %q, known %v: it should be waited for", p, known)
	}
	close(f.hold)
	settled(t, d)
	if p, known := filmPoster(c, rows); !known || p != "/ja-29000.jpg" {
		t.Errorf("poster %q, known %v", p, known)
	}
	if p, known := c.Poster(false, rows[1].Items[9]); !known || p != "/fr-29009.jpg" { // none in Japanese
		t.Errorf("poster %q, known %v", p, known)
	}
	if lists, images := f.asked(); lists != 20 || images != 190 {
		t.Errorf("%d lists and %d posters asked", lists, images)
	}

	for _, down := range []bool{false, true} {
		f.down.Store(down)
		d = openDiscover(t, file)
		again := rowsOf(t, d, New("key", "fr-FR"), false)
		if p, known := filmPoster(c, again); !known || p != "/ja-29000.jpg" || again[2].Title != "Animation (fr-FR)" {
			t.Errorf("after a restart: poster %q, known %v, %q", p, known, again[2].Title)
		}
		settled(t, d)
		if lists, images := f.asked(); lists+images != 0 {
			t.Errorf("after a restart: %d lists and %d posters asked", lists, images)
		}
	}
}

// From six hours, the rows are shown and read again for the next visit; from
// seven days, they are not used any more.
func TestDiscoverAge(t *testing.T) {
	f := newSlowTMDB(t)
	file := filepath.Join(t.TempDir(), "discover.json")
	c := New("key", "fr-FR")
	d := openDiscover(t, file)
	first := rowsOf(t, d, c, false)[0].Items[0].ID
	settled(t, d)
	f.asked()
	f.series.Store(1) // TMDB has other titles from now on
	start := wallClock()
	at := func(age time.Duration) *Discover {
		c = New("key", "fr-FR")
		d := openDiscover(t, file)
		d.now = func() time.Time { return start.Add(age) }
		return d
	}

	d = at(5 * time.Hour)
	if id := rowsOf(t, d, c, false)[0].Items[0].ID; id != first {
		t.Errorf("5 hours: %d", id)
	}
	settled(t, d)
	if lists, _ := f.asked(); lists != 0 {
		t.Errorf("5 hours: %d lists asked", lists)
	}
	// TMDB does not answer: the last rows stay, up to seven days
	f.down.Store(true)
	for _, age := range []time.Duration{7 * time.Hour, 6 * 24 * time.Hour} {
		d = at(age)
		if id := rowsOf(t, d, c, false)[0].Items[0].ID; id != first {
			t.Errorf("%s, offline: %d", age, id)
		}
		settled(t, d)
		if id := rowsOf(t, d, c, false)[0].Items[0].ID; id != first {
			t.Errorf("%s, offline, next visit: %d", age, id)
		}
		settled(t, d)
	}
	d = at(8 * 24 * time.Hour)
	if rows, err := tabOf(context.Background(), d, c, Tab{"movie", "trending"}); err == nil || rows != nil {
		t.Errorf("8 days: %+v, %v", rows, err)
	}
	settled(t, d)
	f.down.Store(false)
	f.asked()

	// 7 hours: shown at once, the new ones at the next visit with their posters
	f.mu.Lock()
	f.hold = make(chan struct{})
	f.mu.Unlock()
	d = at(7 * time.Hour)
	for range 2 {
		if id := rowsOf(t, d, c, false)[0].Items[0].ID; id != first {
			t.Errorf("7 hours: %d before the posters of the new rows", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(f.hold)
	settled(t, d)
	if lists, _ := f.asked(); lists != 20 { // two visits, one loading
		t.Errorf("7 hours: %d lists asked", lists)
	}
	rows := rowsOf(t, d, c, false)
	if p, known := filmPoster(c, rows); rows[0].Items[0].ID != first+100 || !known || p != "/ja-29100.jpg" {
		t.Errorf("next visit: %d, poster %q, known %v", rows[0].Items[0].ID, p, known)
	}

	// 8 days after: read again before they are shown
	f.series.Store(2)
	d = at(8 * 24 * time.Hour)
	if id := rowsOf(t, d, c, false)[0].Items[0].ID; id != first+200 {
		t.Errorf("8 days: %d", id)
	}
}

// Another language, tab or choice of the adult content is another result.
func TestDiscoverSettings(t *testing.T) {
	f := newSlowTMDB(t)
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	rowsOf(t, d, New("key", "fr-FR"), false)
	settled(t, d)
	f.series.Store(1)
	for name, c := range map[string]*Client{"language": New("key", "en-US"), "adult content": New("key", "fr-FR").ShowAdult(true)} {
		rows := rowsOf(t, d, c, false)
		if rows[0].Items[0].ID != 1100 {
			t.Errorf("%s: the old result is shown", name)
		}
		if want := "Animation (" + c.language + ")"; rows[2].Title != want {
			t.Errorf("%s: %q, want %q", name, rows[2].Title, want)
		}
		settled(t, d)
	}
}

// Two pages opened together make one loading; a row in error is shown as
// such, and the tab is not kept.
func TestDiscoverOnce(t *testing.T) {
	f := newSlowTMDB(t)
	f.delay = 20 * time.Millisecond
	file := filepath.Join(t.TempDir(), "discover.json")
	d := openDiscover(t, file)
	c := New("key", "fr-FR")
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = tabOf(context.Background(), d, c, Tab{"movie", "trending"}) }()
	}
	wg.Wait()
	list := make([]Summary, 0, RowSize)
	for i := range RowSize { // the page asks for its posters while they are read
		list = append(list, Summary{ID: 1000 + i, OriginalLanguage: "ja"})
	}
	c.OriginalPosters(context.Background(), false, list)
	settled(t, d)
	if lists, images := f.asked(); lists != 20 || images != 190 || list[0].PosterPath != "/ja-1000.jpg" {
		t.Errorf("%d lists and %d posters asked, %q", lists, images, list[0].PosterPath)
	}

	f.mu.Lock()
	f.fail = func(r *http.Request) int {
		if r.URL.Query().Get("with_genres") == "35" {
			return http.StatusInternalServerError
		}
		return 0
	}
	f.mu.Unlock()
	rows := rowsOf(t, d, c, true)
	settled(t, d)
	d.mu.Lock()
	kept := len(d.tabs)
	d.mu.Unlock()
	if rows[3].Key != "comedy" || rows[3].Error == "" || rows[0].Error != "" || kept != 1 {
		t.Errorf("%d tabs kept, %+v", kept, rows[3])
	}

	// asked again, alone: still in error, then given, and the tab is kept
	again := func(keys ...string) (rows []Row, err error) {
		f.asked()
		err = d.Again(context.Background(), c, Tab{"tv", "trending"}, keys, func(news []Row) { rows = put(rows, news) })
		return rows, err
	}
	if rows, err := again("comedy"); err == nil || rows != nil {
		t.Errorf("still in error: %+v, %v", rows, err)
	}
	f.mu.Lock()
	f.fail = nil
	f.mu.Unlock()
	if rows, err := again("comedy"); err != nil || len(rows) != 1 || len(rows[0].Items) != RowSize || rows[0].Title != "Comedy" {
		t.Errorf("asked again: %+v, %v", rows, err)
	}
	settled(t, d)
	if lists, _ := f.asked(); lists != 1 { // the others are still in memory
		t.Errorf("asked again: %d lists", lists)
	}
	if again := rowsOf(t, openDiscover(t, file), c, true); again[3].Error != "" {
		t.Errorf("not kept: %+v", again[3])
	}
	for _, keys := range [][]string{nil, {""}, {"horror"}} { // not one of the series
		if rows, err := again(keys...); err == nil || rows != nil {
			t.Errorf("%q: %+v, %v", keys, rows, err)
		}
	}

	// TMDB does not answer at all: its error, and the other rows are not asked
	f.down.Store(true)
	f.asked()
	d = openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c = New("key", "fr-FR")
	if rows, err := tabOf(context.Background(), d, c, Tab{"tv", "popular"}); err == nil || rows != nil {
		t.Errorf("%+v, %v", rows, err)
	}
	settled(t, d)
	if lists, images := f.asked(); lists != firstRows+1 || images != 0 {
		t.Errorf("TMDB down: %d lists and %d posters asked", lists, images)
	}
}

// A poster that TMDB does not give is asked once by each loading, whether its
// row is on screen or below.
func TestDiscoverPosterError(t *testing.T) {
	f := newSlowTMDB(t)
	f.fail = func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "8/images") { // one title of each row
			return http.StatusInternalServerError
		}
		return 0
	}
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "fr-FR")
	for i, want := range [][2]int{{20, 190}, {0, 19}} {
		rowsOf(t, d, c, false)
		settled(t, d)
		if lists, images := f.asked(); lists != want[0] || images != want[1] {
			t.Errorf("visit %d: %d lists and %d posters asked", i+1, lists, images)
		}
	}
}

// The series are read after the films, posters included; opening them before
// makes them urgent.
func TestDiscoverAhead(t *testing.T) {
	f := newSlowTMDB(t)
	f.delay = 5 * time.Millisecond
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "fr-FR")
	rowsOf(t, d, c, false)
	rows, err := d.Ahead(context.Background(), c, Tab{"tv", "trending"})
	if err != nil || len(rows) != onScreen || !c.havePosters(true, rows) {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	f.mu.Lock()
	last, first := 0, 0
	for i, p := range f.paths {
		if strings.Contains(p, "movie") {
			last = i
		} else if first == 0 {
			first = i
		}
	}
	f.mu.Unlock()
	if first < last {
		t.Errorf("the series start at request %d, the films end at %d", first, last)
	}
	f.asked()
	start := time.Now()
	rowsOf(t, d, c, true)
	if lists, images := f.asked(); lists+images != 0 || time.Since(start) > 100*time.Millisecond {
		t.Errorf("series asked again: %d and %d, %s", lists, images, time.Since(start))
	}

	// the films are still loading when the series are opened
	d = openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c = New("key", "de-DE")
	hold := make(chan struct{})
	defer close(hold)
	f.mu.Lock()
	f.hold, f.held = hold, "/movie/"
	f.mu.Unlock()
	_, _ = tabOf(context.Background(), d, c, Tab{"movie", "trending"})
	go func() { _, _ = d.Ahead(context.Background(), c, Tab{"tv", "trending"}) }()
	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if rows, err := tabOf(ctx, d, c, Tab{"tv", "trending"}); err != nil || len(rows) != len(tvRowDefs) {
		t.Error(len(rows), err)
	}
}

// A file that is damaged, or of another version, is ignored and written again.
func TestDiscoverFile(t *testing.T) {
	newSlowTMDB(t)
	c := New("key", "fr-FR")
	key := tabKey(c, Tab{"movie", "trending"})
	now := time.Now().Format(time.RFC3339)
	for name, content := range map[string]string{
		"empty":           "",
		"cut":             `{"version":1,"tabs":{"` + key,
		"other version":   `{"version":2,"tabs":{}}`,
		"other shape":     `[1,2]`,
		"other rows":      `{"version":1,"tabs":{"` + key + `":{"at":"` + now + `","rows":[{"key":"old","items":null}]}}}`,
		"no row":          `{"version":1,"tabs":{"` + key + `":{"at":"` + now + `","rows":null}},"posters":null}`,
		"from the future": `{"version":1,"tabs":{"` + key + `":{"at":"2999-01-01T00:00:00Z","rows":null}}}`,
	} {
		file := filepath.Join(t.TempDir(), "discover.json")
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		d := openDiscover(t, file)
		rowsOf(t, d, c, false)
		settled(t, d)
		var f discoverFile
		data, _ := os.ReadFile(file)
		if err := json.Unmarshal(data, &f); err != nil || f.Version != fileVersion || len(f.Tabs[key].Rows) != 19 || len(f.Posters) != 190 {
			t.Errorf("%s: %d rows and %d posters written, %v", name, len(f.Tabs[key].Rows), len(f.Posters), err)
		}
	}
}

// A poster known for a week is asked again; it stays if TMDB cannot answer.
func TestPosterAge(t *testing.T) {
	f := newSlowTMDB(t)
	c := New("key", "fr-FR")
	s := Summary{ID: 1000, OriginalLanguage: "ja", PosterPath: "/fr.jpg"}
	put := func(age time.Duration) {
		posters.m = map[string]poster{"movie:1000": {"/old.jpg", time.Now().Add(-age)}}
	}
	look := func() string {
		return c.OriginalPoster(context.Background(), false, s.ID, s.OriginalLanguage, s.PosterPath)
	}
	put(6 * 24 * time.Hour)
	if p := look(); p != "/old.jpg" {
		t.Error(p)
	}
	f.down.Store(true)
	put(8 * 24 * time.Hour)
	if p := look(); p != "/old.jpg" {
		t.Error(p)
	}
	f.down.Store(false)
	if p := look(); p != "/ja-1000.jpg" {
		t.Error(p)
	}
	// the one who asked goes away: the other still gets the poster
	posters.m = nil
	c.cache = map[string]cached{}
	f.mu.Lock()
	f.hold = make(chan struct{})
	f.mu.Unlock()
	ctx, leave := context.WithCancel(context.Background())
	go func() { _, _ = c.LookupOriginalPoster(ctx, false, 1000, "ja") }()
	time.Sleep(30 * time.Millisecond)
	got := make(chan string)
	go func() { got <- look() }()
	time.Sleep(30 * time.Millisecond)
	leave()
	close(f.hold)
	if p := <-got; p != "/ja-1000.jpg" {
		t.Error(p)
	}
}

// Each row comes as soon as TMDB has given it, in its place: those above it that
// are still waiting are sent with it, and one that is slow or in error does
// not hold the others.
func TestDiscoverRowByRow(t *testing.T) {
	f := newSlowTMDB(t)
	c := New("key", "fr-FR")
	slow := map[string]chan struct{}{}
	f.fail = func(r *http.Request) int { // the slow answers come once their channel is closed
		key := r.URL.Query().Get("with_genres")
		if strings.HasPrefix(r.URL.Path, "/person/") {
			key = "person " + r.URL.Path[len(r.URL.Path)-1:]
		}
		f.mu.Lock()
		wait := cmp.Or(slow[key], slow["all"])
		f.mu.Unlock()
		if key == "35" { // the comedies
			return http.StatusInternalServerError
		}
		if wait != nil {
			<-wait
		}
		return 0
	}
	type page struct {
		rows []Row
		news chan []Row
		done chan error
	}
	open := func(ctx context.Context, d *Discover, tab Tab, waits ...string) *page {
		f.mu.Lock()
		clear(slow)
		for _, k := range waits {
			slow[k] = make(chan struct{})
		}
		f.mu.Unlock()
		p := &page{news: make(chan []Row, 100), done: make(chan error, 1)}
		go func() { p.done <- d.Rows(ctx, c, tab, func(rows []Row) { p.news <- rows }) }()
		return p
	}
	// until takes what comes, up to the row that is wanted
	until := func(p *page, tab Tab, want func() bool) (times int) {
		t.Helper()
		for ; !want(); times++ {
			select {
			case news := <-p.news:
				for _, r := range news {
					i := slices.IndexFunc(p.rows, func(x Row) bool { return x.Key == r.Key })
					if i < 0 && r.Key != tab.defs()[len(p.rows)].key || i >= 0 && (r.Waiting || !p.rows[i].Waiting) || r.Title == "" || r.Waiting != (r.Items == nil) {
						t.Fatalf("%+v comes after %d rows", r, len(p.rows))
					}
					p.rows = put(p.rows, []Row{r})
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("nothing more after %d rows", len(p.rows))
			}
		}
		return times
	}
	known := func(p *page) (n int) {
		for _, r := range p.rows {
			if !r.Waiting {
				n++
			}
		}
		return n
	}

	films := Tab{"movie", "trending"}
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	start := time.Now()
	p := open(context.Background(), d, films, "16", "37") // the animation, among the first rows, and the westerns
	until(p, films, func() bool { return known(p) == 17 })
	if len(p.rows) != 19 || !p.rows[2].Waiting || p.rows[2].Title != "Animation (fr-FR)" || p.rows[3].Error == "" || p.rows[15].Key != "western" || !p.rows[15].Waiting || time.Since(start) > 3*time.Second {
		t.Fatalf("after %s: %+v", time.Since(start), p.rows)
	}
	close(slow["16"])
	if n := until(p, films, func() bool { return !p.rows[2].Waiting }); n != 1 || known(p) != 18 || len(p.rows[2].Items) != RowSize {
		t.Errorf("the slow row: %d times, %+v", n, p.rows[2])
	}
	close(slow["37"])
	until(p, films, func() bool { return known(p) == 19 })
	if err := <-p.done; err != nil {
		t.Error(err)
	}
	settled(t, d)

	// an error waits for a row, since TMDB may not answer at all
	d = openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c = New("key", "fr-FR")
	p = open(context.Background(), d, films, "all")
	time.Sleep(100 * time.Millisecond)
	if len(p.news) != 0 {
		t.Errorf("the error comes alone: %+v", <-p.news)
	}
	close(slow["all"])
	until(p, films, func() bool { return known(p) == 19 })
	settled(t, d)

	// the page left, the rows are read to the end for the next visit
	d = openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c = New("key", "en-US")
	series := Tab{"tv", "popular"}
	ctx, leave := context.WithCancel(context.Background())
	p = open(ctx, d, series, "18")
	until(p, series, func() bool { return len(p.rows) > 0 })
	leave()
	if err := <-p.done; err == nil {
		t.Error("the page left is still served")
	}
	close(slow["18"])
	settled(t, d)

	// the directors wait for the titles of one of them
	people := Tab{"person", "trending"}
	p = open(context.Background(), d, people, "person 2")
	until(p, people, func() bool { return known(p) == 3 })
	if len(p.rows) != 4 || !p.rows[1].Waiting || p.rows[1].Title != "Directors" || len(p.rows[2].People) != RowSize {
		t.Errorf("%+v", p.rows)
	}
	close(slow["person 2"])
	until(p, people, func() bool { return known(p) == 4 })
}
