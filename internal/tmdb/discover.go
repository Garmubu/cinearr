package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/safefile"
)

const (
	rowsTTL     = 6 * time.Hour      // then the rows are shown, and read again for the next visit
	peopleTTL   = 24 * time.Hour     // the same for those of the people, which take many more requests
	rowsMaxAge  = 7 * 24 * time.Hour // then they are not shown any more
	loadLimit   = 5 * time.Minute    // of the loading of a tab, posters included
	posterTasks = 10                 // posters of a tab asked at the same time
	fileVersion = 1                  // of the file of Discover: another one is ignored

	// The rows are asked from the top: the first ones, then the posters of
	// those on screen when the page opens, then the others.
	firstRows = 7
	onScreen  = 3
	firstWait = time.Second // at most, for one that takes too long (waitFor)
)

// Tab is a tab of the Discover page: its Kind ("movie", "tv" or "person") and its
// Mode ("trending" or "popular").
type Tab struct{ Kind, Mode string }

func (t Tab) tv() bool { return t.Kind == kindOf(true) }

// people reports whether the rows are of people, who have no poster to look for.
func (t Tab) people() bool { return t.Kind == "person" }

// before is the kind of the tab that is loaded before this one.
func (t Tab) before() string {
	return kindOf(!t.tv()) // the people come after the series
}

func (t Tab) defs() []rowDef {
	if t.people() {
		return peopleRowDefs
	}
	return rowDefs(t.tv(), t.Mode)
}

func (t Tab) ttl() time.Duration {
	if t.people() {
		return peopleTTL
	}
	return rowsTTL
}

// Discover gives the rows of the Discover page without waiting for TMDB: the
// last ones known are kept, in memory and in a file, with the posters chosen
// for them. A tab is loaded once at a time, and to its end whether or not
// the page that asked for it is still open.
type Discover struct {
	file string
	log  func(format string, args ...any)
	now  func() time.Time

	ctx  context.Context // ends with Close
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu     sync.Mutex
	tabs   map[string]savedTab // by tabKey
	loads  map[string]*load    // in progress, by tabKey
	people *peopleLists        // the last ones opened

	credits creditsMemo

	saving sync.Mutex // one writing of the file at a time
}

// savedTab is a tab read from TMDB without any error.
type savedTab struct {
	At   time.Time `json:"at"`
	Rows []Row     `json:"rows"`
}

// discoverFile is the content of the file.
type discoverFile struct {
	Version int                 `json:"version"`
	Tabs    map[string]savedTab `json:"tabs"`
	Posters map[string]poster   `json:"posters"` // by posterKey
}

// load is a tab being loaded.
type load struct {
	urgency *urgency
	reading *reading
	done    chan struct{} // closed at the end, posters included
}

// reading is the rows of a tab while TMDB gives them.
type reading struct {
	mu    sync.Mutex
	rows  []Row          // in the order of the page; they have no Items until they are known
	next  chan struct{}  // closed, and replaced, at each change
	tasks sync.WaitGroup // what goes on once they are all known: the posters of those on screen
}

func newReading(defs []rowDef) *reading {
	r := &reading{rows: make([]Row, len(defs)), next: make(chan struct{})}
	for i, d := range defs {
		r.rows[i].Key = d.key
	}
	return r
}

// change updates the rows, and wakes up those who wait for them.
func (r *reading) change(update func(rows []Row)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	update(r.rows)
	close(r.next)
	r.next = make(chan struct{})
}

// end gives an error to the rows still missing: nothing will give them.
func (r *reading) end(err error) {
	r.change(func(rows []Row) {
		for i := range rows {
			if !rows[i].known() {
				rows[i].Items, rows[i].Error = []Summary{}, err.Error()
			}
		}
	})
}

// follow sends the rows as soon as they are known, until the last one. One
// that comes before those above it is sent with them, Waiting: they keep
// their place on the page. Those that TMDB could not give are sent once it
// has given one: when it gives none, its error is returned.
func (r *reading) follow(ctx context.Context, send func([]Row)) error {
	sent := make([]Row, len(r.rows)) // as they were sent, without a Key until then
	for {
		r.mu.Lock()
		last, left, given := -1, false, false
		for _, x := range r.rows {
			left = left || !x.known()
			given = given || x.known() && x.Error == ""
		}
		ready := func(x Row) bool { return x.known() && (given || x.Error == "") }
		for i, x := range r.rows {
			if ready(x) {
				last = i
			}
		}
		var news []Row
		for i, x := range r.rows[:last+1] {
			x.Waiting = !ready(x)
			if sent[i].Key == "" || sent[i].Waiting && !x.Waiting {
				sent[i] = x
				news = append(news, x)
			}
		}
		first, next := r.rows[0].Error, r.next
		r.mu.Unlock()
		if len(news) > 0 {
			send(news)
		}
		if !left {
			if !given {
				return errors.New(first)
			}
			return nil
		}
		select {
		case <-next:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// NewDiscover opens the file that keeps the rows. A file that is missing,
// damaged or of another version is ignored, and written again later.
func NewDiscover(file string, log func(format string, args ...any)) *Discover {
	d := &Discover{file: file, log: log, now: wallClock, tabs: map[string]savedTab{}, loads: map[string]*load{}}
	d.ctx, d.stop = context.WithCancel(context.Background())
	d.credits = creditsMemo{file: filepath.Join(filepath.Dir(file), "credits.json"), log: log, now: func() time.Time { return d.now() }}
	data, err := os.ReadFile(file)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log("[discover] %v", err)
		}
		return d
	}
	var f discoverFile
	if err := json.Unmarshal(data, &f); err != nil || f.Version != fileVersion {
		log("[discover] rows kept by another version, or unreadable: ignored")
		return d
	}
	for k, v := range f.Tabs {
		d.tabs[k] = v
	}
	for k, v := range f.Posters {
		posters.put(k, v)
	}
	return d
}

// wallClock is the time without its monotonic part, which stops while the
// computer sleeps.
func wallClock() time.Time { return time.Now().Round(0) }

// Close stops the loadings in progress.
func (d *Discover) Close() {
	d.stop()
	d.wg.Wait()
	d.credits.flush()
}

// tabKey names what the rows of a tab depend on.
func tabKey(c *Client, t Tab) string {
	return fmt.Sprintf("%s|%s|%s|%v", t.Kind, t.Mode, c.language, c.adult)
}

// Rows sends the rows of a tab, in one or several times: all of them at once
// when they are kept, being read again for the next visit once they are old,
// else each one as soon as TMDB has given it (reading.follow). Their posters
// are asked apart (Client.Poster).
func (d *Discover) Rows(ctx context.Context, c *Client, t Tab, send func([]Row)) error {
	if !c.Configured() {
		return errNoKey()
	}
	rows, l := d.open(c, t, nil)
	if l != nil && (rows == nil || !c.havePosters(t.tv(), rows)) {
		l.urgency.raise()
	}
	if rows != nil {
		send(labelled(rows, t))
		return nil
	}
	return l.reading.follow(ctx, func(rows []Row) { send(labelled(rows, t)) })
}

// Again asks TMDB for the rows of a tab that it could not give, by their
// keys, and sends them like Rows.
func (d *Discover) Again(ctx context.Context, c *Client, t Tab, keys []string, send func([]Row)) error {
	defs := slices.DeleteFunc(slices.Clone(t.defs()), func(d rowDef) bool { return !slices.Contains(keys, d.key) })
	if len(defs) == 0 {
		return i18n.New("invalid request")
	}
	ctx, cancel := context.WithCancel(ctx)
	r, done := newReading(defs), make(chan struct{})
	go func() {
		defer close(done)
		c.fetchTab(ctx, t, defs, d.now(), &d.credits, r)
		r.tasks.Wait()
	}()
	err := r.follow(ctx, func(rows []Row) { send(labelled(rows, t)) })
	cancel()
	<-done
	if err == nil && !failed(r.rows) {
		d.open(c, t, nil) // the tab may be complete now, and kept
	}
	return err
}

// Ahead loads a tab that is likely to be opened next, posters included,
// after the one that comes before it, of the same mode. It returns the rows
// on screen when it opens, once everything is there.
func (d *Discover) Ahead(ctx context.Context, c *Client, t Tab) ([]Row, error) {
	if !c.Configured() {
		return nil, nil
	}
	d.mu.Lock()
	shown := d.loads[tabKey(c, Tab{t.before(), t.Mode})]
	d.mu.Unlock()
	rows, l := d.open(c, t, shown)
	if l != nil {
		select {
		case <-l.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		d.mu.Lock()
		rows = d.tabs[tabKey(c, t)].Rows // the new ones
		d.mu.Unlock()
	}
	return labelled(rows[:min(onScreen, len(rows))], t), nil
}

// open returns the rows kept for a tab (nil when there are none) and its
// loading, started if something is missing or old (nil when all is there).
// A loading started here waits for the end of after, and gives way to the
// other requests until somebody waits for it.
func (d *Discover) open(c *Client, t Tab, after *load) ([]Row, *load) {
	key := tabKey(c, t)
	d.mu.Lock()
	defer d.mu.Unlock()
	saved, ok := d.tabs[key]
	age := d.now().Sub(saved.At)
	if age >= rowsMaxAge || !complete(saved.Rows, t) {
		saved, ok = savedTab{}, false
	}
	old := !ok || age >= t.ttl() || age < 0 // the clock went back
	l := d.loads[key]
	if l == nil && (old || !c.havePosters(t.tv(), saved.Rows)) && d.ctx.Err() == nil {
		l = &load{reading: newReading(t.defs()), done: make(chan struct{})}
		ctx, cancel := context.WithTimeout(d.ctx, loadLimit)
		ctx, l.urgency = ahead(ctx)
		d.loads[key] = l
		d.wg.Add(1)
		diag.Go("discover", func() {
			defer d.wg.Done()
			defer cancel()
			defer func() {
				l.reading.end(i18n.New("internal error (details in the log, Activity › Log)"))
				l.reading.tasks.Wait()
				d.mu.Lock()
				delete(d.loads, key)
				d.mu.Unlock()
				close(l.done)
			}()
			if after != nil {
				select {
				case <-after.done:
				case <-l.urgency.now:
				case <-ctx.Done():
				}
			}
			d.load(ctx, c, l, t, saved, old)
		})
	}
	switch {
	case ok:
		return saved.Rows, l // never changed: copied by labelled
	case l == nil: // Cinearr is closing
		return []Row{}, nil
	}
	return nil, l
}

// load reads the rows of a tab when they are old, then their posters. New
// rows take the place of those kept once their posters are there: what is on
// screen does not change, and the next visit finds everything.
func (d *Discover) load(ctx context.Context, c *Client, l *load, t Tab, saved savedTab, old bool) {
	rows := saved.Rows // whose posters are still to be asked
	if old {
		shown := saved.Rows != nil
		saved = savedTab{At: d.now(), Rows: l.reading.rows}
		c.fetchTab(ctx, t, t.defs(), saved.At, &d.credits, l.reading)
		if failed(saved.Rows) {
			return
		}
		if !shown {
			d.keep(tabKey(c, t), saved)
		}
		l.reading.tasks.Wait() // the posters of those on screen
		rows = saved.Rows[min(onScreen, len(saved.Rows)):]
	}
	c.loadPosters(ctx, t.tv(), rows)
	if d.ctx.Err() == nil {
		d.keep(tabKey(c, t), saved)
	}
}

// failed reports whether TMDB could not give some of the rows.
func failed(rows []Row) bool {
	return slices.ContainsFunc(rows, func(r Row) bool { return r.Error != "" })
}

// complete reports whether rows are those a tab has in this version.
func complete(rows []Row, t Tab) bool {
	return slices.EqualFunc(rows, t.defs(), func(r Row, d rowDef) bool { return r.Key == d.key && (!t.people() || len(r.People) > 0) })
}

// fetchTab asks TMDB for rows of a tab, those of defs, and gives each of them
// to r as soon as it is known. They are all known at the end.
func (c *Client) fetchTab(ctx context.Context, t Tab, defs []rowDef, now time.Time, kept *creditsMemo, r *reading) {
	if t.people() {
		c.fetchPeople(ctx, t.Mode, kept, r)
	} else {
		c.fetchRows(ctx, t.tv(), t.Mode, defs, now, r)
	}
}

// labelled returns a copy of rows with a title for each: the name of the
// genre given by TMDB, else the label in the language of the interface.
func labelled(rows []Row, t Tab) []Row {
	out := copyRows(rows)
	for _, d := range t.defs() {
		for i := range out {
			if out[i].Key == d.key && out[i].Title == "" {
				out[i].Title = i18n.T(d.label)
			}
		}
	}
	return out
}

func copyRows(rows []Row) []Row {
	out := make([]Row, len(rows))
	for i, r := range rows {
		out[i] = r
		out[i].Items, out[i].People = slices.Clone(r.Items), slices.Clone(r.People)
	}
	return out
}

// havePosters reports whether the posters of all the titles are known.
func (c *Client) havePosters(tv bool, rows []Row) bool {
	for _, r := range rows {
		for _, s := range r.Items {
			if _, known := c.Poster(tv, s); !known {
				return false
			}
		}
	}
	return true
}

// loadPosters asks for the posters of the titles, row after row, that are
// not known or too old.
func (c *Client) loadPosters(ctx context.Context, tv bool, rows []Row) {
	sem := make(chan struct{}, posterTasks)
	var wg sync.WaitGroup
	seen := map[int]bool{}
	for _, r := range rows {
		for _, s := range r.Items {
			if seen[s.ID] || c.localPoster(s.OriginalLanguage) {
				continue
			}
			seen[s.ID] = true
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer func() { <-sem; wg.Done() }()
				_, _ = c.LookupOriginalPoster(ctx, tv, s.ID, s.OriginalLanguage)
			}()
		}
	}
	wg.Wait()
}

// keep remembers a tab and writes the file, without the tabs too old to be
// shown again.
func (d *Discover) keep(key string, tab savedTab) {
	d.saving.Lock()
	defer d.saving.Unlock()
	f := discoverFile{Version: fileVersion, Tabs: map[string]savedTab{}, Posters: map[string]poster{}}
	d.mu.Lock()
	d.tabs[key] = tab
	for k, t := range d.tabs {
		if d.now().Sub(t.At) >= rowsMaxAge {
			delete(d.tabs, k)
			continue
		}
		f.Tabs[k] = t // its rows are never changed
	}
	d.mu.Unlock()
	for k, t := range f.Tabs {
		tv := strings.HasPrefix(k, kindOf(true)+"|")
		for _, r := range t.Rows {
			for _, s := range r.Items {
				if p, ok := posters.get(posterKey(tv, s.ID)); ok {
					f.Posters[posterKey(tv, s.ID)] = p
				}
			}
		}
	}
	if err := writeFile(d.file, f); err != nil {
		d.log("[discover] rows not kept: %v", err)
	}
}

// writeFile replaces a JSON file of the cache.
func writeFile(file string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return safefile.Write(file, data)
}
