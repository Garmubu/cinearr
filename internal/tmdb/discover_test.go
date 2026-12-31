package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	fail  func(r *http.Request) int
}

func (f *slowTMDB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	hold, fail := f.hold, f.fail
	f.mu.Unlock()
	time.Sleep(f.delay)
	images := strings.HasSuffix(r.URL.Path, "/images")
	if images && hold != nil {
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
	case strings.HasPrefix(r.URL.Path, "/movie/"), strings.HasSuffix(r.URL.Path, "/aggregate_credits"): // an actor, a director and a composer
		id, _ := strconv.Atoi(strings.Split(r.URL.Path, "/")[2])
		person := func(n int, more fields) fields {
			more["id"], more["name"], more["profile_path"] = 10*id+n, fmt.Sprint("P", 10*id+n), "/p.jpg"
			return more
		}
		cast := []fields{person(1, fields{"known_for_department": "Acting"})}
		crew := []fields{person(2, fields{"job": "Director"}), person(3, fields{"job": "Original Music Composer"})}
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

func rowsOf(t *testing.T, d *Discover, c *Client, tv bool) []Row {
	t.Helper()
	tab := Tab{kindOf(tv), "trending"}
	rows, _, err := d.Rows(context.Background(), c, tab)
	if err == nil {
		var others []Row
		others, err = d.Rest(context.Background(), c, tab)
		rows = append(rows, others...)
	}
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
	rows, more, err := d.Rows(page, c, Tab{"movie", "trending"})
	leave()
	if err != nil || !more || len(rows) != firstRows {
		t.Fatal(rows, more, err)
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
	if rows, _, err := d.Rows(context.Background(), c, Tab{"movie", "trending"}); err != nil || rows[0].Error == "" {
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
		go func() { defer wg.Done(); _, _, _ = d.Rows(context.Background(), c, Tab{"movie", "trending"}) }()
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

	// asked again while the other rows are still loading: not the same error again
	first := func() string {
		rows, _, err := d.Rows(context.Background(), c, Tab{"tv", "popular"})
		if err != nil || len(rows) != firstRows || rows[2].Key != "comedy" {
			t.Fatalf("%+v, %v", rows, err)
		}
		return rows[2].Error
	}
	if first() == "" {
		t.Error("no error")
	}
	f.mu.Lock()
	f.fail = nil
	f.mu.Unlock()
	if err := first(); err != "" {
		t.Errorf("the error stays: %s", err)
	}
	settled(t, d)

	// TMDB does not answer at all: the other rows are not asked
	f.down.Store(true)
	f.asked()
	d = openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c = New("key", "fr-FR")
	if rows, _, err := d.Rows(context.Background(), c, Tab{"tv", "popular"}); err != nil || rows[0].Error == "" {
		t.Errorf("%+v, %v", rows, err)
	}
	settled(t, d)
	if lists, images := f.asked(); lists != firstRows+1 || images != 0 {
		t.Errorf("TMDB down: %d lists and %d posters asked", lists, images)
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
	if err != nil || len(rows) != firstRows || !c.havePosters(true, rows) {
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
	f.hold = hold
	f.mu.Unlock()
	_, _, _ = d.Rows(context.Background(), c, Tab{"movie", "trending"})
	go func() { _, _ = d.Ahead(context.Background(), c, Tab{"tv", "trending"}) }()
	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if rows, _, err := d.Rows(ctx, c, Tab{"tv", "trending"}); err != nil || len(rows) != firstRows {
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
