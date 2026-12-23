// Package store persists settings and the library as JSON files in the
// data folder (atomic writes, no database to install).
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/model"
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
	recovered []Recovery                 // data files that could not be read at startup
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
	s := &Store{dir: dir, settings: Defaults(), movies: map[int]*model.Movie{}, series: map[int]*model.Series{}}
	if err := readJSON(filepath.Join(dir, "settings.json"), &s.settings); errors.Is(err, os.ErrNotExist) {
		s.settings = FirstRun() // new installation
	} else if err != nil {
		return nil, err
	}
	s.settings.migrate()
	if s.settings.Profile.Allowed == nil {
		s.settings.Profile = decision.DefaultProfile()
	}
	// an unreadable library does not stop Cinearr: the damaged file is set
	// aside, the entries still readable are kept and the scan of the
	// launch rebuilds the rest from the films and series folders
	var movies []*model.Movie
	s.note(readList(dir, "library.json", &movies))
	for _, m := range movies {
		if m != nil && m.TmdbID != 0 {
			s.movies[m.TmdbID] = m
		}
	}
	var series []*model.Series
	s.note(readList(dir, "series.json", &series))
	for _, x := range series {
		if x != nil && x.TmdbID != 0 {
			s.series[x.TmdbID] = x
		}
	}
	s.note(readList(dir, "blocklist.json", &s.blocklist))
	s.note(readList(dir, "history.json", &s.history))
	// the state of the import lists is only a memory of the syncs: a file
	// that cannot be read starts again empty
	if err := readJSON(filepath.Join(dir, "lists.json"), &s.lists); err != nil || s.lists == nil {
		s.lists = map[string]model.ListState{}
	}
	return s, nil
}

// Recovery describes a data file that could not be read at startup.
type Recovery struct {
	File  string // "library.json", "series.json", …
	Err   string // why it could not be read
	Kept  int    // entries still readable, kept
	Aside string // name of the damaged copy kept in the data folder ("" if none)
}

// Recovered lists the data files that could not be read at startup.
func (s *Store) Recovered() []Recovery {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.recovered)
}

func (s *Store) note(r *Recovery) {
	if r != nil {
		s.recovered = append(s.recovered, *r)
	}
}

// readList reads a JSON array. A file that cannot be read or decoded is
// set aside ("<name>.unreadable-<date>") and the elements decoded before
// the damaged part are kept.
func readList[T any](dir, name string, out *[]T) *Recovery {
	path := filepath.Join(dir, name)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		if err = json.Unmarshal(b, out); err == nil {
			return nil
		}
		*out = salvage[T](b)
	}
	r := &Recovery{File: name, Err: err.Error(), Kept: len(*out)}
	aside := path + ".unreadable-" + time.Now().Format("20060102-150405")
	if os.Rename(path, aside) == nil || (b != nil && os.WriteFile(aside, b, 0o600) == nil) {
		r.Aside = filepath.Base(aside)
	}
	return r
}

// salvage decodes the elements of a damaged JSON array up to the first
// one that cannot be read.
func salvage[T any](b []byte) []T {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil
	}
	var out []T
	for dec.More() {
		var v T
		if dec.Decode(&v) != nil {
			break
		}
		out = append(out, v)
	}
	return out
}

// Dir returns the data folder.
func (s *Store) Dir() string { return s.dir }

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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
	return writeJSON(filepath.Join(s.dir, "settings.json"), v)
}

// Reset returns to a first-run state: default settings (the setup wizard
// starts again), no indexers, empty history and blocklist, and empty lists
// of films and series. No file on disk is touched: the films and series
// of the folders chosen in the wizard are read again afterwards.
func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = FirstRun()
	if err := writeJSON(filepath.Join(s.dir, "settings.json"), s.settings); err != nil {
		return err
	}
	s.history, s.blocklist, s.lists = nil, nil, map[string]model.ListState{}
	_ = writeJSON(filepath.Join(s.dir, "history.json"), []model.HistoryEvent{})
	_ = writeJSON(filepath.Join(s.dir, "lists.json"), s.lists)
	_ = writeJSON(filepath.Join(s.dir, "blocklist.json"), []model.BlocklistEntry{})
	s.movies = map[int]*model.Movie{}
	s.series = map[int]*model.Series{}
	if err := s.saveMoviesLocked(); err != nil {
		return err
	}
	return s.saveSeriesLocked()
}
