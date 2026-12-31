package tmdb

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"sync"
	"time"
)

// The people of a film take a request each. Those already read are kept in memory
// and in a file: the lists of people read hundreds of films.

const (
	creditsTTL     = 30 * 24 * time.Hour // then a film is read again
	creditsDelay   = 10 * time.Second    // between two writings of the file, while the lists are read
	creditsVersion = 1                   // of the file: another one is ignored
)

// filmCredits is what the lists of people take of a film.
type filmCredits struct {
	At     time.Time              `json:"at"`
	Saga   int                    `json:"saga"` // the film itself when it is alone
	People map[string][]keptMaker `json:"people"`
}

// keptMaker is a personItem in the file.
type keptMaker struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	ProfilePath string `json:"photo,omitempty"`
	Department  string `json:"dept,omitempty"`
}

type creditsFile struct {
	Version int                    `json:"version"`
	Films   map[string]filmCredits `json:"films"` // by creditsKey
}

// creditsMemo holds the credits already read. A file that is missing or damaged is
// ignored, and written again later.
type creditsMemo struct {
	file string
	log  func(format string, args ...any)
	now  func() time.Time

	mu    sync.Mutex
	films map[string]filmCredits // nil until the file is read, at the first use
	timer *time.Timer            // of the next writing, when something is new
	save  sync.Mutex             // one writing at a time
}

func creditsKey(c *Client, id int) string {
	return fmt.Sprintf("%s|%v|%d", c.language, c.adult, id)
}

// open reads the file. The memo is locked.
func (m *creditsMemo) open() {
	if m.films != nil {
		return
	}
	m.films = map[string]filmCredits{}
	data, err := os.ReadFile(m.file)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			m.log("[discover] %v", err)
		}
		return
	}
	var f creditsFile
	if err := json.Unmarshal(data, &f); err != nil || f.Version != creditsVersion {
		m.log("[discover] credits kept by another version, or unreadable: ignored")
		return
	}
	maps.Copy(m.films, f.Films)
}

// get gives b the people of its film, and reports whether they are known.
func (m *creditsMemo) get(key string, b *billing) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open()
	f, ok := m.films[key]
	if age := m.now().Sub(f.At); !ok || age >= creditsTTL || age < 0 {
		return false
	}
	b.saga, b.people = f.Saga, map[string][]personItem{}
	for _, d := range peopleRowDefs {
		list, ok := f.People[d.key]
		if !ok { // kept by a version that had not this trade
			return false
		}
		for _, p := range list {
			b.people[d.key] = append(b.people[d.key], personItem{ID: p.ID, Name: p.Name, ProfilePath: p.ProfilePath, Department: p.Department})
		}
	}
	return true
}

// put keeps the people of a film; the file is written a little later, once for
// many of them.
func (m *creditsMemo) put(key string, b *billing) {
	f := filmCredits{At: m.now(), Saga: b.saga, People: map[string][]keptMaker{}}
	for _, d := range peopleRowDefs {
		list := []keptMaker{}
		for _, p := range b.people[d.key] {
			list = append(list, keptMaker{p.ID, p.Name, p.ProfilePath, p.Department})
		}
		f.People[d.key] = list
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open()
	m.films[key] = f
	if m.timer == nil {
		m.timer = time.AfterFunc(creditsDelay, m.flush)
	}
}

// flush writes the file when something is new, without the credits that are old.
func (m *creditsMemo) flush() {
	m.save.Lock()
	defer m.save.Unlock()
	m.mu.Lock()
	if m.timer == nil {
		m.mu.Unlock()
		return
	}
	m.timer.Stop()
	m.timer = nil
	maps.DeleteFunc(m.films, func(_ string, f filmCredits) bool { return m.now().Sub(f.At) >= creditsTTL })
	films := maps.Clone(m.films) // each one is never changed
	m.mu.Unlock()
	if err := writeFile(m.file, creditsFile{creditsVersion, films}); err != nil {
		m.log("[discover] credits not kept: %v", err)
	}
}
