package store

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"

	"cinearr/internal/model"
)

// The films and series of the library.

// Movies returns copies of all movies, most recently added first.
func (s *Store) Movies() []model.Movie {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Movie, 0, len(s.movies))
	for _, m := range s.movies {
		out = append(out, cloneMovie(m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added.After(out[j].Added) })
	return out
}

// Movie returns a copy of one movie.
func (s *Store) Movie(id int) (model.Movie, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.movies[id]
	if !ok {
		return model.Movie{}, false
	}
	return cloneMovie(m), true
}

func (s *Store) saveMoviesLocked() error {
	list := make([]*model.Movie, 0, len(s.movies))
	for _, m := range s.movies {
		list = append(list, m)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].TmdbID < list[j].TmdbID })
	return writeJSON(filepath.Join(s.dir, "library.json"), list)
}

// PutMovie inserts or replaces a movie.
func (s *Store) PutMovie(m model.Movie) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.movies[m.TmdbID] = &m
	return s.saveMoviesLocked()
}

// UpdateMovie applies fn to a stored movie atomically.
func (s *Store) UpdateMovie(id int, fn func(*model.Movie)) (model.Movie, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.movies[id]
	if !ok {
		return model.Movie{}, false
	}
	if changed(m, fn) {
		_ = s.saveMoviesLocked()
	}
	return cloneMovie(m), true
}

// DeleteMovie removes a movie from the library.
func (s *Store) DeleteMovie(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.movies, id)
	return s.saveMoviesLocked()
}

// AllSeries returns copies of all series, most recently added first.
func (s *Store) AllSeries() []model.Series {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Series, 0, len(s.series))
	for _, x := range s.series {
		out = append(out, cloneSeries(x))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added.After(out[j].Added) })
	return out
}

// Series returns a copy of one series.
func (s *Store) Series(id int) (model.Series, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	x, ok := s.series[id]
	if !ok {
		return model.Series{}, false
	}
	return cloneSeries(x), true
}

// cloneSeries deep-copies a series (seasons and episodes are slices).
func cloneSeries(x *model.Series) model.Series {
	c := *x
	c.AlternativeTitles, c.Genres, c.Countries = slices.Clone(x.AlternativeTitles), slices.Clone(x.Genres), slices.Clone(x.Countries)
	c.GenreIDs = slices.Clone(x.GenreIDs)
	c.Seasons = make([]model.Season, len(x.Seasons))
	for i, se := range x.Seasons {
		se.Episodes = slices.Clone(se.Episodes)
		for j := range se.Episodes {
			e := &se.Episodes[j]
			e.File = cloneFile(e.File)
			e.Subtitles = slices.Clone(e.Subtitles)
		}
		c.Seasons[i] = se
	}
	c.Downloads = make([]model.SeriesDownload, len(x.Downloads))
	for i, d := range x.Downloads {
		d.Episodes, d.Placing = slices.Clone(d.Episodes), slices.Clone(d.Placing)
		c.Downloads[i] = d
	}
	return c
}

// cloneMovie deep-copies a movie: callers get data they can read while the
// monitoring updates the store.
func cloneMovie(m *model.Movie) model.Movie {
	c := *m
	c.AlternativeTitles, c.Genres, c.Subtitles = slices.Clone(m.AlternativeTitles), slices.Clone(m.Genres), slices.Clone(m.Subtitles)
	c.Countries = slices.Clone(m.Countries)
	c.File = cloneFile(m.File)
	if m.Download != nil {
		d := *m.Download
		d.Placing = slices.Clone(d.Placing)
		c.Download = &d
	}
	return c
}

func cloneFile(f *model.MovieFile) *model.MovieFile {
	if f == nil {
		return nil
	}
	c := *f
	c.Languages, c.Embedded = slices.Clone(f.Languages), slices.Clone(f.Embedded)
	return &c
}

// changed reports whether fn modified v (to skip writing unchanged files:
// a paused download is polled every five seconds).
func changed[T any](v *T, fn func(*T)) bool {
	before, _ := json.Marshal(v)
	fn(v)
	after, _ := json.Marshal(v)
	return string(before) != string(after)
}

func (s *Store) saveSeriesLocked() error {
	list := make([]*model.Series, 0, len(s.series))
	for _, x := range s.series {
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].TmdbID < list[j].TmdbID })
	return writeJSON(filepath.Join(s.dir, "series.json"), list)
}

// PutSeries inserts or replaces a series.
func (s *Store) PutSeries(x model.Series) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.series[x.TmdbID] = &x
	return s.saveSeriesLocked()
}

// UpdateSeries applies fn to a stored series atomically.
func (s *Store) UpdateSeries(id int, fn func(*model.Series)) (model.Series, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.series[id]
	if !ok {
		return model.Series{}, false
	}
	if changed(x, fn) {
		_ = s.saveSeriesLocked()
	}
	return cloneSeries(x), true
}

// DeleteSeries removes a series from the library.
func (s *Store) DeleteSeries(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.series, id)
	return s.saveSeriesLocked()
}
