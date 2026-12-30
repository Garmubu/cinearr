package store

import (
	"encoding/json"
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

func (s *Store) saveMovies() error {
	list := make([]*model.Movie, 0, len(s.movies))
	for _, m := range s.movies {
		list = append(list, m)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].TmdbID < list[j].TmdbID })
	return s.save("library.json", list)
}

// PutMovie inserts or replaces a movie.
func (s *Store) PutMovie(m model.Movie) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.movies[m.TmdbID] = &m
	return s.saveMovies()
}

// UpdateMovie applies fn to a stored movie atomically. The change is written at once,
// unless it is only the progress of the download: see Flush.
func (s *Store) UpdateMovie(id int, fn func(*model.Movie)) (model.Movie, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.movies[id]
	if !ok {
		return model.Movie{}, false
	}
	if update(s, "library.json", m, fn, movieParts) {
		_ = s.saveMovies()
	}
	return cloneMovie(m), true
}

// UpdateMovies applies fn to all the movies, which are written together, and returns how
// many of them it changed.
func (s *Store) UpdateMovies(fn func(*model.Movie)) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.movies {
		if update(s, "library.json", m, fn, movieParts) {
			n++
		}
	}
	if n > 0 {
		_ = s.saveMovies()
	}
	return n
}

// PutMovie is Store.PutMovie, written later.
func (s Later) PutMovie(m model.Movie) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.movies[m.TmdbID] = &m
	s.later("library.json", s.saveMovies)
}

// UpdateMovie is Store.UpdateMovie, written later.
func (s Later) UpdateMovie(id int, fn func(*model.Movie)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.movies[id]; ok && update(s.Store, "library.json", m, fn, movieParts) {
		s.later("library.json", s.saveMovies)
	}
}

// DeleteMovie is Store.DeleteMovie, written later.
func (s Later) DeleteMovie(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.movies, id)
	s.later("library.json", s.saveMovies)
}

// DeleteMovie removes a movie from the library.
func (s *Store) DeleteMovie(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.movies, id)
	return s.saveMovies()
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
	c.Languages, c.Embedded, c.HDR = slices.Clone(f.Languages), slices.Clone(f.Embedded), slices.Clone(f.HDR)
	return &c
}

// update applies fn to v, a film or a series of the file name, and reports whether the
// file is to be written. A download is polled every five seconds: the library is not
// written when nothing changed, nor when only its progress did (the second of the parts
// of v), which waits for the next write. It does not when the last one failed.
func update[T any](s *Store, name string, v *T, fn func(*T), parts func(*T) (kept, progress any)) bool {
	read := func() (string, string) {
		kept, progress := parts(v)
		k, _ := json.Marshal(kept)
		p, _ := json.Marshal(progress)
		return string(k), string(p)
	}
	kept, progress := read()
	fn(v)
	keptNow, progressNow := read()
	if progress != progressNow {
		s.pending[name] = true
	}
	return kept != keptNow || progress != progressNow && s.unsaved[name]
}

func movieParts(m *model.Movie) (kept, progress any) {
	c := *m
	if m.Download != nil {
		still := m.Download.Still()
		c.Download = &still
	}
	return c, m.Download
}

func seriesParts(x *model.Series) (kept, progress any) {
	c := *x
	c.Downloads = slices.Clone(x.Downloads)
	for i := range c.Downloads {
		c.Downloads[i].Download = c.Downloads[i].Still()
	}
	return c, x.Downloads
}

func (s *Store) saveSeries() error {
	list := make([]*model.Series, 0, len(s.series))
	for _, x := range s.series {
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].TmdbID < list[j].TmdbID })
	return s.save("series.json", list)
}

// PutSeries inserts or replaces a series.
func (s *Store) PutSeries(x model.Series) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.series[x.TmdbID] = &x
	return s.saveSeries()
}

// UpdateSeries is UpdateMovie for a series.
func (s *Store) UpdateSeries(id int, fn func(*model.Series)) (model.Series, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.series[id]
	if !ok {
		return model.Series{}, false
	}
	if update(s, "series.json", x, fn, seriesParts) {
		_ = s.saveSeries()
	}
	return cloneSeries(x), true
}

// UpdateAllSeries is UpdateMovies for the series.
func (s *Store) UpdateAllSeries(fn func(*model.Series)) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.series {
		if update(s, "series.json", x, fn, seriesParts) {
			n++
		}
	}
	if n > 0 {
		_ = s.saveSeries()
	}
	return n
}

// PutSeries is Store.PutSeries, written later.
func (s Later) PutSeries(x model.Series) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.series[x.TmdbID] = &x
	s.later("series.json", s.saveSeries)
}

// UpdateSeries is Store.UpdateSeries, written later.
func (s Later) UpdateSeries(id int, fn func(*model.Series)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x, ok := s.series[id]; ok && update(s.Store, "series.json", x, fn, seriesParts) {
		s.later("series.json", s.saveSeries)
	}
}

// DeleteSeries removes a series from the library.
func (s *Store) DeleteSeries(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.series, id)
	return s.saveSeries()
}
