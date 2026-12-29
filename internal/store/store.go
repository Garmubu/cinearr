// Package store persists settings and the library as JSON files in the
// data folder (atomic writes, no database to install).
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/model"
	"cinearr/internal/safefile"
)

// Store holds the persisted state.
type Store struct {
	dir       string
	mu        sync.RWMutex
	settings  Settings
	movies    map[int]*model.Movie
	series    map[int]*model.Series
	blocklist []model.BlocklistEntry
	history   []model.HistoryEvent
	lists     map[string]model.ListState // import lists, by id
	files     map[string]*safefile.File  // the data files, by name
	unsaved   map[string]bool            // those whose last change could not be written
	pending   map[string]bool            // those that Flush has to write
	written   map[string]time.Time       // last time they were, for Later
	recovered []safefile.Recovery        // those that could not be read at startup
}

// DataDir returns the data folder: "data" next to the executable when it
// exists (portable mode), otherwise the per-user configuration folder.
func DataDir() string {
	if exe, err := os.Executable(); err == nil {
		portable := filepath.Join(filepath.Dir(exe), "data")
		if st, err := os.Stat(portable); err == nil && st.IsDir() {
			return portable
		}
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	name := "Cinearr"
	if runtime.GOOS == "linux" {
		name = "cinearr"
	}
	return filepath.Join(base, name)
}

// Open loads (or initialises) the store in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, movies: map[int]*model.Movie{}, series: map[int]*model.Series{}, files: map[string]*safefile.File{},
		unsaved: map[string]bool{}, pending: map[string]bool{}, written: map[string]time.Time{}}
	r, err := s.file("settings.json").Read(func(b []byte) error {
		v := Defaults()
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		s.settings = v
		return nil
	})
	var unreachable *fs.PathError
	switch {
	case errors.As(err, &unreachable) && r != nil:
		return nil, err // no right to read them: they are perhaps not damaged
	case err != nil:
		s.settings = FirstRun() // new installation, or damaged settings
	}
	s.settings.migrate()
	if s.settings.Profile.Allowed == nil {
		s.settings.Profile = decision.DefaultProfile()
	}
	s.note("settings.json", r, err, func() any { return s.settings })
	// an unreadable library does not stop Cinearr: without a previous version,
	// the entries still readable are kept and the scan of the launch rebuilds
	// the rest from the films and series folders
	for _, m := range readList[*model.Movie](s, "library.json") {
		if m != nil && m.TmdbID != 0 {
			s.movies[m.TmdbID] = m
		}
	}
	for _, x := range readList[*model.Series](s, "series.json") {
		if x != nil && x.TmdbID != 0 {
			s.series[x.TmdbID] = x
		}
	}
	s.blocklist = readList[model.BlocklistEntry](s, "blocklist.json")
	s.history = readList[model.HistoryEvent](s, "history.json")
	// the state of the import lists is only a memory of the syncs: a file
	// that cannot be read starts again empty
	r, err = safefile.ReadJSON(s.file("lists.json"), &s.lists)
	if s.lists == nil {
		s.lists = map[string]model.ListState{}
	}
	s.note("lists.json", r, err, func() any { return s.lists })
	return s, nil
}

// Recovered lists the data files that could not be read at startup.
func (s *Store) Recovered() []safefile.Recovery {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.recovered)
}

// readList reads a data file that is a list. Damaged, without a previous version,
// it goes on with the entries that can still be read.
func readList[T any](s *Store, name string) []T {
	list, r, err := safefile.ReadList[T](s.file(name))
	s.note(name, r, err, func() any { return append([]T{}, list...) })
	return list
}

// note remembers that the data file name could not be read. Without a previous
// version, it is set aside and replaced by what the store goes on with.
func (s *Store) note(name string, r *safefile.Recovery, err error, now func() any) {
	if r == nil {
		return
	}
	if err != nil {
		r.Aside = s.file(name).SetAside()
		_ = s.save(name, now())
	}
	s.recovered = append(s.recovered, *r)
}

// Dir returns the data folder.
func (s *Store) Dir() string { return s.dir }

func (s *Store) file(name string) *safefile.File {
	f := s.files[name]
	if f == nil {
		f = safefile.New(filepath.Join(s.dir, name))
		s.files[name] = f
	}
	return f
}

// save writes a data file. What could not be written stays in memory, and is
// written with the next change: the log tells it, once.
func (s *Store) save(name string, v any) error {
	return s.write(name, v, (*safefile.File).Write)
}

func (s *Store) write(name string, v any, write func(*safefile.File, []byte) error) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		err = write(s.file(name), b)
	}
	if (err != nil) != s.unsaved[name] {
		if s.unsaved[name] = err != nil; err != nil {
			diag.Printf("[store] %s not saved: %v", name, err)
		} else {
			diag.Printf("[store] %s saved again", name)
		}
	}
	s.pending[name], s.written[name] = err != nil, time.Now()
	return err
}

// Flush writes what is only in memory: the progress of the downloads, the last changes of
// a scan (Later), and what could not be written before.
func (s *Store) Flush() (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, save := range map[string]func() error{"library.json": s.saveMovies, "series.json": s.saveSeries, "history.json": s.saveHistory} {
		if s.pending[name] {
			err = errors.Join(err, save())
		}
	}
	return err
}

// together is the time between two writes of the changes made through Later.
const together = 10 * time.Second

// Later is the store for changes that are found again when they are lost, those of a
// scan: a file is written once for many of them, now and then, and by Flush at the end.
// The other changes are still written at once, with these.
type Later struct{ *Store }

// later writes the file name now, or leaves it to the next change or to Flush.
func (s *Store) later(name string, save func() error) {
	if s.pending[name] = true; time.Since(s.written[name]) >= together {
		_ = save()
	}
}

// Settings returns a copy of the settings.
func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, _ := json.Marshal(s.settings)
	var c Settings
	_ = json.Unmarshal(b, &c)
	return c
}

// SaveSettings replaces the settings.
func (s *Store) SaveSettings(v Settings) error {
	v.migrate()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = v
	return s.save("settings.json", v)
}

// Reset returns to a first-run state: default settings (the setup wizard
// starts again), no indexers, empty history and blocklist, and empty lists
// of films and series. No file on disk is touched: the films and series
// of the folders chosen in the wizard are read again afterwards. Nothing is
// left of the settings, their previous version included.
func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = FirstRun()
	s.history, s.blocklist, s.lists = nil, nil, map[string]model.ListState{}
	s.movies, s.series = map[int]*model.Movie{}, map[int]*model.Series{}
	if err := s.write("settings.json", s.settings, (*safefile.File).WriteBoth); err != nil {
		return err
	}
	damaged, _ := filepath.Glob(filepath.Join(s.dir, "settings.json"+safefile.Aside+"*"))
	for _, p := range damaged {
		_ = os.Remove(p)
	}
	var failed error
	for name, empty := range map[string]any{"history.json": []any{}, "blocklist.json": []any{}, "lists.json": s.lists, "library.json": []any{}, "series.json": []any{}} {
		if err := s.write(name, empty, (*safefile.File).WriteBoth); err != nil {
			failed = err
		}
	}
	return failed
}
