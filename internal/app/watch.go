package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/quality"
	"cinearr/internal/store"
	"cinearr/internal/watch"
)

// The films and series folders are watched while Cinearr runs (internal/watch): what
// the user adds, renames or deletes there is taken into account once it is finished,
// by the scan (scan.go) of that film or that series only. What Cinearr itself writes
// is left out.

// In seconds: a film or a series is read once nothing changed there for watchQuiet, and
// it was the same twice, watchAgain apart. watchCheck is the time between two checks
// that the folder is still there, and watchAll between two readings of all of it: a
// network folder may come and go.
const watchQuiet, watchAgain, watchCheck, watchAll = 4, 2, 10, 300

// seconds is n seconds; the tests make them shorter.
func (a *App) seconds(n int) time.Duration { return time.Duration(n) * a.second }

// ownFiles are the files of the library that Cinearr itself writes, renames or
// deletes: what the system tells of them is no news.
type ownFiles struct {
	mu   sync.Mutex
	list map[string]*ownFile // by their path without extension
}

type ownFile struct {
	users int       // at work on it now
	until time.Time // the system tells the last changes a little later
}

// mine says that Cinearr changes the file p, those named after it (its subtitles) and
// the folders that hold it, until the function returned is called.
func (a *App) mine(p string) (done func()) {
	key := pathKey(strings.TrimSuffix(p, filepath.Ext(p)))
	a.own.mu.Lock()
	defer a.own.mu.Unlock()
	if a.own.list == nil {
		a.own.list = map[string]*ownFile{}
	}
	o := a.own.list[key]
	if o == nil {
		o = &ownFile{}
		a.own.list[key] = o
	}
	o.users++
	return func() {
		a.own.mu.Lock()
		defer a.own.mu.Unlock()
		o.users--
		o.until = time.Now().Add(a.seconds(5))
	}
}

// isMine reports a change that Cinearr made.
func (a *App) isMine(p string) bool {
	p = pathKey(p)
	a.own.mu.Lock()
	defer a.own.mu.Unlock()
	for key, o := range a.own.list {
		if o.users == 0 && time.Now().After(o.until) {
			delete(a.own.list, key)
			continue
		}
		if rest, ok := strings.CutPrefix(p, key); ok && (rest == "" || rest[0] == '.') || strings.HasPrefix(key, p+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// folderWatch follows one of the two folders of the library.
type folderWatch struct {
	*App
	path func(store.Settings) string
	read func(ctx context.Context, root string, only entries, r *ScanReport)

	root    string
	watcher *watch.Watcher       // nil while the folder is not there
	folder  os.FileInfo          // the one that is watched
	changes map[string]*changing // by the name of the film or of the series in it
	missed  bool                 // some changes are not known: all of it is to be read
	allRead time.Time            // when it was, the last time
	check   time.Time            // the next one
	said    string               // the last thing told in the log
}

// changing is a film or a series that changes.
type changing struct {
	last  time.Time // it is looked at watchQuiet later
	state string    // at the last look
}

func (a *App) folderWatches() []*folderWatch {
	return []*folderWatch{
		{App: a, path: func(s store.Settings) string { return s.LibraryPath }, read: a.scanFilms},
		{App: a, path: func(s store.Settings) string { return s.SeriesPath }, read: a.scanSeries},
	}
}

// watchLibrary watches the folders until ctx ends.
func watchLibrary(ctx context.Context, folders []*folderWatch) {
	var wg sync.WaitGroup
	for _, f := range folders {
		wg.Go(func() {
			defer diag.Recover("watch of the library")
			f.run(ctx)
		})
	}
	wg.Wait()
}

func (f *folderWatch) run(ctx context.Context) {
	defer f.stop()
	for {
		f.step(ctx, time.Now())
		if len(f.changes) == 0 { // nothing to follow: until something changes
			var ready chan struct{}
			if f.watcher != nil {
				ready = f.watcher.Ready
			}
			select {
			case <-ctx.Done():
			case <-ready:
			case <-time.After(f.seconds(watchCheck)):
			}
		}
		// what changes at the same moment is taken together: a folder that is renamed
		// changes two names
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.seconds(1)):
		}
	}
}

func (f *folderWatch) step(ctx context.Context, now time.Time) {
	s := f.Store.Settings()
	root := ""
	if s.SetupDone {
		root = f.path(s)
	}
	if root != f.root {
		f.stop()
		f.root, f.missed, f.allRead, f.check, f.said = root, false, time.Time{}, time.Time{}, ""
	}
	if root == "" {
		return
	}
	f.take(now)
	if !now.Before(f.check) {
		if f.watcher != nil && !f.present() {
			f.lose()
		}
		if f.watcher == nil {
			f.start()
		}
		f.check = now.Add(f.seconds(watchCheck))
	}
	if f.missed && f.watcher != nil && now.Sub(f.allRead) >= f.seconds(watchAll) {
		f.missed, f.allRead = false, now
		f.changedAll(now)
	}
	if len(f.changes) > 0 {
		f.readChanges(ctx, now)
	}
}

func (f *folderWatch) start() {
	folder, err := os.Stat(f.root)
	if err == nil && f.unplugged(f.root) {
		err = errors.New("the folder is empty, its disk may not be connected")
	}
	if err == nil {
		f.watcher, err = watch.New(f.root, func(name string) bool { return skipDir(name, false) }, isLibraryFile)
	}
	if err != nil {
		f.missed = true
		f.say("not watched, the library is left as it is: " + err.Error())
		return
	}
	f.folder = folder
	f.present()
	if f.missed {
		f.say("watched again")
	}
}

// stop ends the watch, and forgets what was not read yet.
func (f *folderWatch) stop() {
	if f.watcher != nil {
		f.watcher.Close()
	}
	f.watcher, f.changes = nil, map[string]*changing{}
}

// lose is for a folder that is no longer there: nothing changes in the library, and
// start looks for it.
func (f *folderWatch) lose() {
	f.stop()
	f.missed, f.check = true, time.Time{}
}

// say writes in the log what happens to the folder, once.
func (f *folderWatch) say(what string) {
	if what != f.said {
		f.said = what
		f.Log.Printf("[watch] %s: %s", f.root, what)
	}
}

// present reports whether the folder is still the one that is watched: that of a disk
// that is unplugged is gone, or it is another one, empty.
func (f *folderWatch) present() bool {
	now, err := os.Stat(f.root)
	if err != nil || !os.SameFile(f.folder, now) {
		return false
	}
	if !f.seenFull(f.root) && !emptyFolder(f.root) {
		f.mu.Lock()
		f.folders[f.root] = now
		f.mu.Unlock()
	}
	return true
}

// take notes the changes told by the system.
func (f *folderWatch) take(now time.Time) {
	if f.watcher == nil {
		return
	}
	paths, problem := f.watcher.Take()
	switch {
	case errors.Is(problem, watch.ErrEnded):
		f.lose()
		return
	case errors.Is(problem, watch.ErrMissed):
		f.missed = true
	case errors.Is(problem, watch.ErrLimit):
		f.say(problem.Error() + ", some folders are only read by the scan")
	}
	for _, p := range paths {
		if name := f.about(p); name != "" && !f.isMine(p) {
			f.changed(name, now)
		}
	}
}

func (f *folderWatch) changed(name string, now time.Time) {
	if f.changes[name] == nil {
		f.changes[name] = &changing{}
	}
	f.changes[name].last = now
}

// changedAll is for changes that are not known: any film or series of the folder may be
// one of them, and any of the library that is no longer there.
func (f *folderWatch) changedAll(now time.Time) {
	list, _ := os.ReadDir(f.root)
	for _, e := range list {
		if !skipDir(e.Name(), false) {
			f.changed(e.Name(), now)
		}
	}
	files, _, _ := f.libraryFiles()
	for _, p := range files {
		if p, ok := rebase(p, f.root, f.root); ok && f.about(p) != "" {
			f.changed(f.about(p), now)
		}
	}
}

// about gives the film or the series that the file or the folder p belongs to, by the
// name of its entry in the folder; "" when the scan does not read p.
func (f *folderWatch) about(p string) string {
	rel, err := filepath.Rel(f.root, p)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return ""
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i, name := range parts {
		if skipDir(name, i > 0) {
			return ""
		}
	}
	if !isLibraryFile(p) {
		// a folder, or what is no longer there; any other file means nothing
		if fi, err := os.Lstat(p); err == nil && !fi.IsDir() {
			return ""
		}
	}
	return parts[0]
}

// isLibraryFile reports a video or a subtitle, by its name.
func isLibraryFile(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return quality.IsMediaExtension(ext) || subtitleExts[ext]
}

// readChanges reads the films or the series that no longer change.
func (f *folderWatch) readChanges(ctx context.Context, now time.Time) {
	if !f.scanning.TryLock() { // a scan is running: after it
		return
	}
	defer f.scanning.Unlock()
	known := sync.OnceValue(f.librarySizes)
	settled := entries{}
	for name, c := range f.changes {
		if now.Sub(c.last) < f.seconds(watchQuiet) {
			continue
		}
		state, files := f.look(name)
		if state != c.state {
			c.state, c.last = state, now.Add(f.seconds(watchAgain-watchQuiet))
		} else if beingWritten(files, known) {
			c.last = now
		} else {
			settled[pathKey(name)] = true
		}
	}
	if len(settled) == 0 {
		return
	}
	if !f.present() {
		f.lose()
		return
	}
	maps.DeleteFunc(f.changes, func(name string, _ *changing) bool { return settled[pathKey(name)] })
	var r ScanReport
	f.read(ctx, f.root, settled, &r)
	if len(r.Added)+r.Linked+len(r.Missing)+r.Subtitles > 0 {
		f.Log.Printf("[watch] %s: %d added, %d files found, %d missing, %d subtitles", f.root, len(r.Added), r.Linked, len(r.Missing), r.Subtitles)
	}
	for _, problem := range slices.Concat(r.Errors, r.Notes, r.Unknown) {
		f.Log.Printf("[watch] %s", problem)
	}
}

// look gives the videos and the subtitles of a film or a series with their sizes, and
// what tells one state of them from another.
func (f *folderWatch) look(name string) (state string, files map[string]int64) {
	var b strings.Builder
	b.WriteString("files:")
	files = map[string]int64{}
	top := filepath.Join(f.root, name)
	_ = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case d.IsDir() && p != top && skipDir(d.Name(), true):
			return filepath.SkipDir
		case d.IsDir() || !isLibraryFile(p):
			return nil
		}
		if fi, err := d.Info(); err == nil {
			fmt.Fprintf(&b, "\n%s %d %d", p, fi.Size(), fi.ModTime().UnixNano())
			files[p] = fi.Size()
		}
		return nil
	})
	return b.String(), files
}

// beingWritten reports whether a program is writing one of the files, those that the
// library knows excepted: a copy has its final size from the start on Windows.
func beingWritten(files map[string]int64, known func() map[string]int64) bool {
	for p, size := range files {
		if at, ok := known()[pathKey(p)]; (!ok || at != size) && watch.Busy(p) {
			return true
		}
	}
	return false
}

// librarySizes are the videos of the library, by their path, with their size.
func (a *App) librarySizes() map[string]int64 {
	out := map[string]int64{}
	for _, m := range a.Store.Movies() {
		if m.File != nil {
			out[pathKey(m.File.Path)] = m.File.Size
		}
	}
	for _, s := range a.Store.AllSeries() {
		for e := range s.AllEpisodes() {
			if e.File != nil {
				out[pathKey(e.File.Path)] = e.File.Size
			}
		}
	}
	return out
}
