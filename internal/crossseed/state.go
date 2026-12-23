package crossseed

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// FileName is the file of the cross-seed in the data folder. It is created
// only when the cross-seed runs, never for a user who does not turn it on.
const FileName = "crossseeds.json"

// SearchAgain is how long a search of a source on an indexer is not made
// again, except with the button of the film or the season.
const SearchAgain = 30 * 24 * time.Hour

// BackfillPerDay bounds the sources of the library searched each day by
// the catch-up of the existing downloads.
const BackfillPerDay = 50

// Seed is a cross-seed added to the torrent client.
type Seed struct {
	Hash      string    `json:"hash"`   // info-hash of the cross-seed
	Source    string    `json:"source"` // info-hash of the torrent whose data it shares
	IndexerID string    `json:"indexerId"`
	Indexer   string    `json:"indexer"`
	Name      string    `json:"name"`
	Movie     int       `json:"movie,omitempty"`
	Series    int       `json:"series,omitempty"`
	Added     time.Time `json:"added"`
	// LinkDir and Links are the hard links made for it (local paths),
	// removed with it; empty when it shares the folder of the source.
	LinkDir string   `json:"linkDir,omitempty"`
	Links   []string `json:"links,omitempty"`
}

// State is the content of crossseeds.json.
type State struct {
	mu   sync.Mutex
	path string
	data stateFile
}

type stateFile struct {
	Seeds         []Seed               `json:"seeds"`
	Searched      map[string]time.Time `json:"searched,omitempty"` // "SOURCE|indexer" → last search
	BackfillDay   string               `json:"backfillDay,omitempty"`
	BackfillCount int                  `json:"backfillCount,omitempty"`
}

// Open reads the state of the data folder dir; a missing file is an empty
// state, and nothing is written until Save.
func Open(dir string) (*State, error) {
	s := &State{path: filepath.Join(dir, FileName)}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return s, err
	}
	return s, nil
}

// Save writes the state atomically.
func (s *State) Save() error {
	s.mu.Lock()
	for k, at := range s.data.Searched {
		if time.Since(at) > SearchAgain {
			delete(s.data.Searched, k)
		}
	}
	b, err := json.MarshalIndent(s.data, "", " ")
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return writeAtomic(s.path, b)
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Seeds returns a copy of the cross-seeds.
func (s *State) Seeds() []Seed {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.data.Seeds)
}

// Has reports a cross-seed with this info-hash.
func (s *State) Has(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.data.Seeds {
		if strings.EqualFold(x.Hash, hash) {
			return true
		}
	}
	return false
}

// Add records a cross-seed.
func (s *State) Add(x Seed) {
	s.mu.Lock()
	s.data.Seeds = append(s.data.Seeds, x)
	s.mu.Unlock()
}

// Remove forgets a cross-seed and returns it.
func (s *State) Remove(hash string) (Seed, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, x := range s.data.Seeds {
		if strings.EqualFold(x.Hash, hash) {
			s.data.Seeds = slices.Delete(s.data.Seeds, i, i+1)
			return x, true
		}
	}
	return Seed{}, false
}

func key(source, indexer string) string { return strings.ToUpper(source) + "|" + indexer }

// Searched reports that source was searched on indexer less than
// SearchAgain ago.
func (s *State) Searched(source, indexer string, now time.Time) bool {
	return !s.SearchedAt(source, indexer, now).IsZero()
}

// SearchedAt is the time of the search of source on indexer made less than
// SearchAgain ago (zero: none).
func (s *State) SearchedAt(source, indexer string, now time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at := s.data.Searched[key(source, indexer)]; now.Sub(at) < SearchAgain {
		return at
	}
	return time.Time{}
}

// MarkSearched records a search of source on indexer.
func (s *State) MarkSearched(source, indexer string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Searched == nil {
		s.data.Searched = map[string]time.Time{}
	}
	s.data.Searched[key(source, indexer)] = now
}

// TakeBackfill counts up to n sources for the catch-up of the day and
// returns how many may be searched (BackfillPerDay a day).
func (s *State) TakeBackfill(n int, now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	day := now.Format("2006-01-02")
	if s.data.BackfillDay != day {
		s.data.BackfillDay, s.data.BackfillCount = day, 0
	}
	n = min(n, BackfillPerDay-s.data.BackfillCount)
	if n < 0 {
		n = 0
	}
	s.data.BackfillCount += n
	return n
}
