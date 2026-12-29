package store

import (
	"os"
	"slices"
	"testing"
	"time"

	"cinearr/internal/model"
)

// writes counts the writes of a data file while fn runs, which calls count after each
// change that could be one.
func (s *Store) writes(name string, fn func(count func())) (n int) {
	last := s.written[name]
	for !time.Now().After(last) { // the clock of Windows does not move between two close writes
		time.Sleep(time.Millisecond)
	}
	count := func() {
		if at := s.written[name]; !at.Equal(last) {
			n, last = n+1, at
		}
	}
	fn(count)
	count()
	return n
}

func ptr[T any](v T) *T { return &v }

// moving changes all that changes all the time while a download runs.
func moving(d *model.Download, i int) {
	d.Progress, d.ETA, d.DlSpeed, d.Seeds = float64(i)/1000, int64(1000-i), int64(i), i
	d.Peers, d.SwarmSeeds, d.SwarmPeers = ptr(i), ptr(i), ptr(i)
	d.UpSpeed, d.Uploaded, d.Ratio = ptr(int64(i)), ptr(int64(i)), ptr(float64(i))
}

// TestProgressNotWritten: the progress of a download stays in memory until something
// else is written, or until Cinearr is closed.
func TestProgressNotWritten(t *testing.T) {
	const hash = "ABCD"
	for name, c := range map[string]struct {
		put    func(*Store) error
		update func(*Store, func(*model.Download))
		read   func(*Store) model.Download
	}{
		"library.json": {
			func(s *Store) error { return s.PutMovie(model.Movie{TmdbID: 1, Download: &model.Download{Hash: hash}}) },
			func(s *Store, fn func(*model.Download)) {
				s.UpdateMovie(1, func(m *model.Movie) { fn(m.Download) })
			},
			func(s *Store) model.Download { m, _ := s.Movie(1); return *m.Download },
		},
		"series.json": {
			func(s *Store) error {
				return s.PutSeries(model.Series{TmdbID: 1, Downloads: []model.SeriesDownload{{Label: "S01"}, {Download: model.Download{Hash: hash}}}})
			},
			func(s *Store, fn func(*model.Download)) {
				s.UpdateSeries(1, func(x *model.Series) { fn(&x.DownloadByHash(hash).Download) })
			},
			func(s *Store) model.Download { x, _ := s.Series(1); return x.DownloadByHash(hash).Download },
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			st, err := Open(dir)
			if err != nil || c.put(st) != nil {
				t.Fatal(err)
			}
			onDisk := func() model.Download { // what a sudden stop leaves
				again, err := Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				return c.read(again)
			}
			i := 0
			poll := func() { i++; c.update(st, func(d *model.Download) { moving(d, i) }) }
			if n := st.writes(name, func(count func()) {
				for range 100 {
					poll()
					count()
				}
			}); n != 0 {
				t.Errorf("%d writes for the progress alone", n)
			}
			if d := c.read(st); d.Progress != .1 || *d.Uploaded != 100 {
				t.Errorf("in memory: %+v", d)
			}
			if d := onDisk(); d.Progress != 0 {
				t.Errorf("on the disk: %+v", d)
			}

			// anything else is written at once, with the progress
			for what, change := range map[string]func(*model.Download){
				"state":      func(d *model.Download) { d.State = "paused" },
				"size":       func(d *model.Download) { d.Size = 5 },
				"checked":    func(d *model.Download) { d.Checked = true },
				"archived":   func(d *model.Download) { d.Archived = true },
				"extracting": func(d *model.Download) { d.Extracting = true },
				"placing":    func(d *model.Download) { d.Placing = append(d.Placing, model.Placement{From: "a", To: "b"}) },
			} {
				poll()
				if n := st.writes(name, func(func()) { c.update(st, change) }); n != 1 {
					t.Errorf("%s: %d writes", what, n)
				}
				if d := onDisk(); d.Progress != float64(i)/1000 || *d.Ratio != float64(i) {
					t.Errorf("%s: progress %v on the disk after %d", what, d.Progress, i)
				}
			}

			// what is left is written once when Cinearr is closed
			poll()
			for want := 1; want >= 0; want-- {
				if n := st.writes(name, func(func()) { err = st.Flush() }); n != want || err != nil {
					t.Errorf("at the end: %d writes, %v", n, err)
				}
			}
			if d := onDisk(); d.Progress != float64(i)/1000 {
				t.Errorf("after the end: %v", d.Progress)
			}
			if n := st.writes(name, func(func()) { c.update(st, func(*model.Download) {}); _ = st.Flush() }); n != 0 {
				t.Errorf("%d writes for a download that does not move", n)
			}

			// a change that could not be written is, as soon as the disk is back
			away := dir + "-gone"
			if err := os.Rename(dir, away); err != nil {
				t.Fatal(err)
			}
			c.update(st, func(d *model.Download) { d.State = "stalled" })
			if st.Flush() == nil {
				t.Error("no error without the disk")
			}
			if err := os.Rename(away, dir); err != nil {
				t.Fatal(err)
			}
			poll()
			if d := onDisk(); d.State != "stalled" || d.Progress != float64(i)/1000 {
				t.Errorf("after the return of the disk: %+v", d)
			}
		})
	}
}

// TestLater: the changes of a scan are written together, and those that matter are not
// kept waiting by them.
func TestLater(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	later := Later{st}
	scan := func(from int) func(func()) {
		return func(count func()) {
			for id := from; id < from+100; id++ {
				later.PutMovie(model.Movie{TmdbID: id})
				count()
				later.UpdateMovie(id, func(m *model.Movie) { m.Title = "found" })
				count()
				later.PutSeries(model.Series{TmdbID: id})
				count()
				later.UpdateSeries(id, func(x *model.Series) { x.Title = "found" })
				count()
				later.AddHistory(model.HistoryEvent{TmdbID: id})
				count()
			}
			later.DeleteMovie(from)
		}
	}
	names := []string{"library.json", "series.json", "history.json"}
	for _, name := range names {
		// the first change is written: nothing was for ten seconds
		if n := st.writes(name, scan(1)); n != 1 && name == names[0] || n != 0 && name != names[0] {
			t.Errorf("%s: %d writes", name, n)
		}
	}
	for _, name := range names {
		st.written[name] = time.Now().Add(-2 * together)
		if n := st.writes(name, scan(101)); n != 1 {
			t.Errorf("%s: %d writes ten seconds later", name, n)
		}
	}
	if n := st.writes("library.json", func(func()) { st.UpdateMovie(5, func(m *model.Movie) { m.Status = "importing" }) }); n != 1 {
		t.Errorf("%d writes for an import during a scan", n)
	}
	later.DeleteMovie(7)
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := again.Movie(5); m.Status != "importing" || m.Title != "found" || len(again.Movies()) != 197 || len(again.AllSeries()) != 200 || len(again.History()) != 500 {
		t.Errorf("read again: %+v, %d films, %d series, %d events", m, len(again.Movies()), len(again.AllSeries()), len(again.History()))
	}
}

// TestUpdateAll: a change of all the films or of all the series is one write.
func TestUpdateAll(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for id := range 20 {
		_ = st.PutMovie(model.Movie{TmdbID: id + 1})
		_ = st.PutSeries(model.Series{TmdbID: id + 1})
	}
	for name, change := range map[string]func(count func()) int{
		"library.json": func(count func()) int {
			return st.UpdateMovies(func(m *model.Movie) {
				count()
				if m.TmdbID > 5 {
					m.Title = "new"
				}
			})
		},
		"series.json": func(count func()) int {
			return st.UpdateAllSeries(func(x *model.Series) {
				count()
				if x.TmdbID > 5 {
					x.Title = "new"
				}
			})
		},
	} {
		for _, want := range []int{15, 0} {
			var changed int
			if n := st.writes(name, func(count func()) { changed = change(count) }); changed != want || n != min(1, want) {
				t.Errorf("%s: %d changed, %d writes", name, changed, n)
			}
		}
	}
	again, _ := Open(dir)
	if n := len(slices.DeleteFunc(again.Movies(), func(m model.Movie) bool { return m.Title != "new" })); n != 15 {
		t.Errorf("%d films read again", n)
	}
}
