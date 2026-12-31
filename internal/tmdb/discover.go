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

	// firstRows is the number of rows given first, more than a screen shows.
	// The others come behind them and their posters (Rest).
	firstRows = 7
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

	mu    sync.Mutex
	tabs  map[string]savedTab // by tabKey
	loads map[string]*load    // in progress, by tabKey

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
	first   reply
	all     reply
	done    chan struct{} // closed at the end, posters included
}

// reply is some rows, once they are known.
type reply struct {
	ready chan struct{} // closed then
	rows  []Row
}

// give hands the rows to those who wait for them, once.
func (r *reply) give(rows []Row) {
	if !r.given() {
		r.rows = rows
		close(r.ready)
	}
}

func (r *reply) given() bool {
	select {
	case <-r.ready:
		return true
	default:
		return false
	}
}

func (r *reply) wait(ctx context.Context) ([]Row, error) {
	select {
	case <-r.ready:
		return r.rows, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// NewDiscover opens the file that keeps the rows. A file that is missing,
// damaged or of another version is ignored, and written again later.
func NewDiscover(file string, log func(format string, args ...any)) *Discover {
	d := &Discover{file: file, log: log, now: wallClock, tabs: map[string]savedTab{}, loads: map[string]*load{}}
	d.ctx, d.stop = context.WithCancel(context.Background())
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
}

// tabKey names what the rows of a tab depend on.
func tabKey(c *Client, t Tab) string {
	return fmt.Sprintf("%s|%s|%s|%v", t.Kind, t.Mode, c.language, c.adult)
}

// Rows returns the first rows of a tab: at once when they are known, being
// read again for the next visit once they are old, else as soon as TMDB has
// given them, without their posters (Client.Poster). When more is true, Rest
// gives the others. A row that TMDB could not give carries its error; the
// others are shown anyway (and the tab is not kept).
func (d *Discover) Rows(ctx context.Context, c *Client, t Tab) (rows []Row, more bool, err error) {
	defs := t.defs()
	n := min(firstRows, len(defs))
	if !c.Configured() {
		return labelled(c.fetchTab(ctx, t, defs[:n], d.now()), t), false, nil
	}
	rows, l := d.open(c, t, nil)
	if rows == nil && l.first.given() && failed(l.first.rows) {
		// shown already, with their errors: TMDB is asked again
		select {
		case <-l.done:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
		rows, l = d.open(c, t, nil)
	}
	if l != nil && (rows == nil || !c.havePosters(t.tv(), rows)) {
		l.urgency.raise()
	}
	if rows == nil {
		if rows, err = l.first.wait(ctx); err != nil {
			return nil, false, err
		}
	}
	return labelled(rows[:min(n, len(rows))], t), n < len(defs), nil
}

// Rest returns the rows of a tab that come after the first ones, once they
// are known.
func (d *Discover) Rest(ctx context.Context, c *Client, t Tab) ([]Row, error) {
	if !c.Configured() {
		return nil, nil
	}
	rows, l := d.open(c, t, nil)
	if rows == nil {
		var err error
		if rows, err = l.all.wait(ctx); err != nil {
			return nil, err
		}
	}
	return labelled(rows, t)[min(firstRows, len(rows)):], nil
}

// Ahead loads a tab that is likely to be opened next, posters included,
// after the one that comes before it, of the same mode. It returns its first
// rows once everything is there.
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
	return labelled(rows[:min(firstRows, len(rows))], t), nil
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
		l = &load{first: reply{ready: make(chan struct{})}, all: reply{ready: make(chan struct{})}, done: make(chan struct{})}
		ctx, cancel := context.WithTimeout(d.ctx, loadLimit)
		ctx, l.urgency = ahead(ctx)
		d.loads[key] = l
		d.wg.Add(1)
		diag.Go("discover", func() {
			defer d.wg.Done()
			defer cancel()
			defer func() {
				d.mu.Lock()
				delete(d.loads, key)
				d.mu.Unlock()
				l.first.give(nil)
				l.all.give(nil)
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
//
// The first rows come first, with their posters. The others, which are seen
// only by scrolling, give way to whatever else is asked to TMDB.
func (d *Discover) load(ctx context.Context, c *Client, l *load, t Tab, saved savedTab, old bool) {
	defs, shown := t.defs(), saved.Rows != nil
	n := min(firstRows, len(defs))
	behind, _ := ahead(ctx)
	if old {
		saved.At = d.now()
		saved.Rows = c.fetchTab(ctx, t, defs[:n], saved.At)
		l.first.give(saved.Rows)
		if !slices.ContainsFunc(saved.Rows, func(r Row) bool { return r.Error == "" }) {
			return // TMDB does not answer
		}
	}
	c.loadPosters(ctx, t.tv(), saved.Rows[:n])
	if old {
		if n < len(defs) {
			saved.Rows = slices.Concat(saved.Rows, c.fetchTab(behind, t, defs[n:], saved.At))
		}
		if !failed(saved.Rows) && !shown {
			d.keep(tabKey(c, t), saved)
		}
		l.all.give(saved.Rows)
		if failed(saved.Rows) {
			return
		}
	}
	c.loadPosters(behind, t.tv(), saved.Rows[n:])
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

// fetchTab asks TMDB for rows of a tab: those of defs, or all those of the
// people, who are read together.
func (c *Client) fetchTab(ctx context.Context, t Tab, defs []rowDef, now time.Time) []Row {
	if t.people() {
		return c.fetchPeople(ctx, t.Mode)
	}
	return c.fetchRows(ctx, t.tv(), t.Mode, defs, now)
}

// labelled returns a copy of rows with a title for each: the name of the
// genre given by TMDB, else the label in the language of the interface.
func labelled(rows []Row, t Tab) []Row {
	out := copyRows(rows)
	for i, d := range t.defs() {
		if i < len(out) && out[i].Title == "" {
			out[i].Title = i18n.T(d.label)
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
