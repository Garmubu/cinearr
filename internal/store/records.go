package store

import (
	"slices"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/model"
)

// What Cinearr remembers beside the library: the import lists, the blocklist
// and the history.

// ListState returns the state of an import list (a copy).
func (s *Store) ListState(id string) model.ListState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneListState(s.lists[id])
}

func cloneListState(x model.ListState) model.ListState {
	x.NotFound = slices.Clone(x.NotFound)
	x.Seen = slices.Clone(x.Seen)
	if x.Memo != nil {
		m := make(map[string]string, len(x.Memo))
		for k, v := range x.Memo {
			m[k] = v
		}
		x.Memo = m
	}
	return x
}

// SetListState saves the state of an import list.
func (s *Store) SetListState(id string, x model.ListState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lists[id] = cloneListState(x)
	return s.save("lists.json", s.lists)
}

// KeepListStates forgets the state of the lists that are no longer in the
// settings.
func (s *Store) KeepListStates(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id := range s.lists {
		if !slices.Contains(ids, id) {
			delete(s.lists, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.save("lists.json", s.lists)
}

// Blocklist returns the blocklist.
func (s *Store) Blocklist() []model.BlocklistEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.BlocklistEntry{}, s.blocklist...)
}

// AddBlocklist appends an entry.
func (s *Store) AddBlocklist(e model.BlocklistEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Date.IsZero() {
		e.Date = time.Now()
	}
	s.blocklist = append(s.blocklist, e)
	return s.save("blocklist.json", s.blocklist)
}

// RemoveBlocklist deletes entry i.
func (s *Store) RemoveBlocklist(i int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i < 0 || i >= len(s.blocklist) {
		return i18n.New("blocklist entry not found")
	}
	s.blocklist = append(s.blocklist[:i], s.blocklist[i+1:]...)
	return s.save("blocklist.json", s.blocklist)
}

// AddHistory records an event (the last 500 are kept).
func (s *Store) AddHistory(e model.HistoryEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addHistory(e)
	_ = s.saveHistory()
}

// AddHistory is Store.AddHistory, written later.
func (s Later) AddHistory(e model.HistoryEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addHistory(e)
	s.later("history.json", s.saveHistory)
}

func (s *Store) addHistory(e model.HistoryEvent) {
	if e.Date.IsZero() {
		e.Date = time.Now()
	}
	s.history = append(s.history, e)
	if len(s.history) > 500 {
		s.history = s.history[len(s.history)-500:]
	}
}

func (s *Store) saveHistory() error { return s.save("history.json", s.history) }

// History returns events, newest first.
func (s *Store) History() []model.HistoryEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.HistoryEvent, len(s.history))
	for i, e := range s.history {
		out[len(s.history)-1-i] = e
	}
	return out
}
