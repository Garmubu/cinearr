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
)

const (
	rowsTTL     = 6 * time.Hour      // then the rows are shown, and read again for the next visit
	rowsMaxAge  = 7 * 24 * time.Hour // then they are not shown any more
	loadLimit   = 5 * time.Minute    // of the loading of a tab, posters included
	posterTasks = 10                 // posters of a tab asked at the same time
	fileVersion = 1                  // of the file of Discover: another one is ignored
)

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
	ready   chan struct{} // closed once rows is known
	rows    []Row
	done    chan struct{} // closed at the end, posters included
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
func tabKey(c *Client, tv bool, mode string) string {
	return fmt.Sprintf("%s|%s|%s|%v", kindOf(tv), mode, c.language, c.adult)
}

// Rows returns the rows of a tab ("trending" or "popular"): at once when they
// are known, being read again for the next visit once they are old, else as
// soon as TMDB has given them, without their posters (Client.Poster). A row
// that TMDB could not give carries its error; the others are shown anyway
// (and the tab is not kept).
func (d *Discover) Rows(ctx context.Context, c *Client, tv bool, mode string) ([]Row, error) {
	if !c.Configured() {
		return labelled(c.fetchRows(ctx, tv, mode, d.now()), tv, mode), nil
	}
	rows, l := d.open(c, tv, mode, nil)
	if l != nil && (rows == nil || !c.havePosters(tv, rows)) {
		l.urgency.raise()
	}
	if rows == nil {
		select {
		case <-l.ready:
			rows = l.rows
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return labelled(rows, tv, mode), nil
}

// Ahead loads a tab that is likely to be opened next, posters included,
// after the one on screen (the same mode, of the films when tv is true). It
// returns its rows once everything is there.
func (d *Discover) Ahead(ctx context.Context, c *Client, tv bool, mode string) ([]Row, error) {
	if !c.Configured() {
		return nil, nil
	}
	d.mu.Lock()
	shown := d.loads[tabKey(c, !tv, mode)]
	d.mu.Unlock()
	rows, l := d.open(c, tv, mode, shown)
	if l != nil {
		select {
		case <-l.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		d.mu.Lock()
		rows = d.tabs[tabKey(c, tv, mode)].Rows // the new ones
		d.mu.Unlock()
	}
	return labelled(rows, tv, mode), nil
}

// open returns the rows kept for a tab (nil when there are none) and its
// loading, started if something is missing or old (nil when all is there).
// A loading started here waits for the end of after, and gives way to the
// other requests until somebody waits for it.
func (d *Discover) open(c *Client, tv bool, mode string, after *load) ([]Row, *load) {
	key := tabKey(c, tv, mode)
	d.mu.Lock()
	defer d.mu.Unlock()
	saved, ok := d.tabs[key]
	age := d.now().Sub(saved.At)
	if age >= rowsMaxAge || !complete(saved.Rows, tv, mode) {
		saved, ok = savedTab{}, false
	}
	old := !ok || age >= rowsTTL || age < 0 // the clock went back
	l := d.loads[key]
	if l == nil && (old || !c.havePosters(tv, saved.Rows)) && d.ctx.Err() == nil {
		l = &load{ready: make(chan struct{}), done: make(chan struct{})}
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
				l.give(nil)
				close(l.done)
			}()
			if after != nil {
				select {
				case <-after.done:
				case <-l.urgency.now:
				case <-ctx.Done():
				}
			}
			d.load(ctx, c, l, tv, mode, saved, old)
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
func (d *Discover) load(ctx context.Context, c *Client, l *load, tv bool, mode string, saved savedTab, old bool) {
	first := saved.Rows == nil
	if old {
		at := d.now()
		rows := c.fetchRows(ctx, tv, mode, at)
		failed := slices.ContainsFunc(rows, func(r Row) bool { return r.Error != "" })
		if !failed {
			saved = savedTab{at, rows}
		}
		if first {
			if !failed {
				d.keep(tabKey(c, tv, mode), saved)
			}
			l.give(rows)
		}
		if failed {
			return
		}
	}
	c.loadPosters(ctx, tv, saved.Rows)
	if d.ctx.Err() == nil {
		d.keep(tabKey(c, tv, mode), saved)
	}
}

// give hands the rows to those who wait for them, once.
func (l *load) give(rows []Row) {
	select {
	case <-l.ready:
	default:
		l.rows = rows
		close(l.ready)
	}
}

// complete reports whether rows are those a tab has in this version.
func complete(rows []Row, tv bool, mode string) bool {
	return slices.EqualFunc(rows, rowDefs(tv, mode), func(r Row, d rowDef) bool { return r.Key == d.key })
}

// labelled returns a copy of rows with a title for each: the name of the
// genre given by TMDB, else the label in the language of the interface.
func labelled(rows []Row, tv bool, mode string) []Row {
	out := copyRows(rows)
	for i, d := range rowDefs(tv, mode) {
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
		out[i].Items = slices.Clone(r.Items)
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

// writeFile replaces a JSON file: it is never seen half written.
func writeFile(file string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}
