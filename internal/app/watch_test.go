package app

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/model"
)

// watchedLibrary is an application whose folders are watched.
type watchedLibrary struct {
	*App
	films, series string

	mu   sync.Mutex
	read []string // the films and the series read because they changed
}

// watched is the application a, that has a library, with the watch of its folders. A
// second of the watch lasts second.
func watched(t *testing.T, a *App, second time.Duration) *watchedLibrary {
	t.Helper()
	s := a.Store.Settings()
	w := &watchedLibrary{App: a, films: s.LibraryPath, series: s.SeriesPath}
	a.second = second
	folders := a.folderWatches()
	for _, f := range folders {
		read := f.read
		f.read = func(ctx context.Context, root string, only entries, r *ScanReport) {
			w.mu.Lock()
			w.read = append(w.read, slices.Sorted(maps.Keys(only))...)
			w.mu.Unlock()
			read(ctx, root, only, r)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { watchLibrary(ctx, folders); close(ended) }()
	t.Cleanup(func() { cancel(); <-ended })
	eventually(t, "the watch", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.folders[w.films] != nil && a.folders[w.series] != nil
	})
	return w
}

// newLibrary is an application with Inception and the first episode of Twin Peaks in
// its folders and in its library.
func newLibrary(t *testing.T) *App {
	t.Helper()
	useTMDB(t, fakeTMDB())
	dir := t.TempDir()
	a := testApp(t)
	s := a.Store.Settings()
	s.SetupDone, s.TMDBKey, s.LibraryPath, s.SeriesPath = true, "k", filepath.Join(dir, "Films"), filepath.Join(dir, "Series")
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(s.LibraryPath, "Inception (2010)", "Inception (2010) [Bluray-1080p].mkv"))
	touch(t, filepath.Join(s.SeriesPath, "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E01.mkv"))
	if r := a.scanLibrary(context.Background()); len(r.Added) != 2 {
		t.Fatalf("report %+v", r)
	}
	return a
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not seen: %s", what)
		}
	}
}

func (w *watchedLibrary) film(id int) model.Movie {
	m, _ := w.Store.Movie(id)
	return m
}

func (w *watchedLibrary) episode(n int) model.Episode {
	s, _ := w.Store.Series(1920)
	if e := s.Episode(2, n); e != nil {
		return *e
	}
	return model.Episode{}
}

// has tells whether f is the file p.
func has(f *model.MovieFile, p string) bool { return f != nil && f.Path == p }

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, p string) {
	t.Helper()
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
}

// TestWatchFilms: the films and their subtitles that the user adds, renames or deletes
// are taken into account by themselves, and only them.
func TestWatchFilms(t *testing.T) {
	w := watched(t, newLibrary(t), 50*time.Millisecond)

	// in a folder, then its subtitle
	matrix := filepath.Join(w.films, "The Matrix (1999)", "The Matrix.mkv")
	touch(t, matrix)
	eventually(t, "a film", func() bool { return has(w.film(603).File, matrix) && w.film(603).Status == model.StatusAvailable })
	w.mu.Lock()
	if want := []string{pathKey("The Matrix (1999)")}; !slices.Equal(slices.Compact(slices.Clone(w.read)), want) {
		t.Errorf("read: %q", w.read)
	}
	w.mu.Unlock()
	sub := filepath.Join(w.films, "The Matrix (1999)", "The Matrix.fr.srt")
	touch(t, sub)
	eventually(t, "its subtitle", func() bool {
		s := w.film(603).Subtitles
		return len(s) == 1 && s[0].Path == sub && s[0].Language == "fr"
	})
	english := filepath.Join(w.films, "The Matrix (1999)", "The Matrix.en.srt")
	rename(t, sub, english)
	eventually(t, "the subtitle renamed", func() bool {
		s := w.film(603).Subtitles
		return len(s) == 1 && s[0].Path == english && s[0].Language == "en"
	})
	remove(t, english)
	eventually(t, "the subtitle deleted", func() bool { return len(w.film(603).Subtitles) == 0 })

	// renamed, with its folder: the file is the same one
	w.Store.UpdateMovie(603, func(m *model.Movie) { m.File.TorrentHash = "AA" })
	renamed := filepath.Join(w.films, "Matrix (1999)", "The Matrix.mkv")
	rename(t, filepath.Dir(matrix), filepath.Dir(renamed))
	eventually(t, "the folder renamed", func() bool { return has(w.film(603).File, renamed) })
	if got := w.film(603).File.TorrentHash; got != "AA" {
		t.Errorf("the file is another one for the library: %q", got)
	}
	named := filepath.Join(w.films, "Matrix (1999)", "Matrix.1999.1080p.BluRay.x264-GRP.mkv")
	rename(t, renamed, named)
	eventually(t, "the film renamed", func() bool { return has(w.film(603).File, named) && w.film(603).File.QualityName == "Bluray-1080p" })

	// another file of the same name
	touchSize(t, named, 5000)
	eventually(t, "the film replaced", func() bool { return w.film(603).File.Size == 5000 })

	remove(t, filepath.Dir(named))
	eventually(t, "the film deleted", func() bool { return w.film(603).File == nil && w.film(603).Status == model.StatusWanted })

	// without a folder
	matrix = filepath.Join(w.films, "The.Matrix.1999.1080p.BluRay.x264-GRP.mkv")
	touch(t, matrix)
	eventually(t, "a film without a folder", func() bool { return has(w.film(603).File, matrix) })
	touch(t, filepath.Join(w.films, "The.Matrix.1999.1080p.BluRay.x264-GRP.fr.srt"))
	eventually(t, "its subtitle", func() bool { return len(w.film(603).Subtitles) == 1 })

	// what is not a video nor a subtitle, or is in a folder left out, is not read
	w.mu.Lock()
	w.read = nil
	w.mu.Unlock()
	touch(t, filepath.Join(w.films, "Inception (2010)", "poster.jpg"))
	touch(t, filepath.Join(w.films, "Inception (2010)", "Extras", "Making of.mkv"))
	touch(t, filepath.Join(w.films, "@eaDir", "Ubu roi (1965)", "Ubu roi (1965).mkv"))
	time.Sleep(15 * w.second)
	w.mu.Lock()
	defer w.mu.Unlock()
	if slices.Contains(w.read, pathKey("Inception (2010)")) || slices.Contains(w.read, "@eaDir") {
		t.Errorf("read: %q", w.read)
	}
	if m := w.film(27205); m.File == nil || m.Status != model.StatusAvailable {
		t.Errorf("the other film: %+v", m)
	}
}

// TestWatchSeries is the same for the episodes.
func TestWatchSeries(t *testing.T) {
	w := watched(t, newLibrary(t), 50*time.Millisecond)
	season := filepath.Join(w.series, "Twin Peaks (1990)", "Season 02")
	second := filepath.Join(season, "Twin Peaks - S02E02.mkv")
	touch(t, second)
	eventually(t, "an episode", func() bool { return has(w.episode(2).File, second) && w.episode(2).Status == model.StatusAvailable })
	sub := filepath.Join(season, "Twin Peaks - S02E02.fr.srt")
	touch(t, sub)
	eventually(t, "its subtitle", func() bool { s := w.episode(2).Subtitles; return len(s) == 1 && s[0].Path == sub })

	named := filepath.Join(season, "Twin.Peaks.S02E02.720p.HDTV.x264-GRP.mkv")
	rename(t, second, named)
	eventually(t, "the episode renamed", func() bool { return has(w.episode(2).File, named) && w.episode(2).File.QualityName == "HDTV-720p" })
	touchSize(t, named, 5000)
	eventually(t, "the episode replaced", func() bool { return w.episode(2).File.Size == 5000 })

	// a folder that holds folders
	moved := filepath.Join(w.series, "Twin Peaks", "Season 02")
	rename(t, filepath.Dir(season), filepath.Dir(moved))
	eventually(t, "the series renamed", func() bool {
		return has(w.episode(1).File, filepath.Join(moved, "Twin Peaks - S02E01.mkv")) && has(w.episode(2).File, filepath.Join(moved, filepath.Base(named)))
	})
	remove(t, filepath.Join(moved, filepath.Base(named)))
	eventually(t, "the episode deleted", func() bool { return w.episode(2).File == nil && w.episode(2).Status == "" })
	if e := w.episode(1); e.File == nil {
		t.Errorf("the other episode: %+v", e)
	}
	// the only series of the folder
	remove(t, filepath.Dir(moved))
	eventually(t, "the series deleted", func() bool { return w.episode(1).File == nil })
}

// TestWatchCopy: a video is only read once its copy is finished.
func TestWatchCopy(t *testing.T) {
	w := watched(t, newLibrary(t), 100*time.Millisecond)
	p := filepath.Join(w.films, "The Matrix (1999)", "The Matrix.mkv")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	// Windows gives a copy its final size from the start, and says nothing of it before
	// its end
	size := int64(1 << 20)
	if runtime.GOOS == "windows" {
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
	}
	write := func(b []byte, at int64) {
		if _, err := f.WriteAt(b, at); err != nil {
			t.Fatal(err)
		}
	}
	write(videoStart, 0)
	for at := int64(4096); at <= size-4096; at += (size - 4096) / 20 {
		write(make([]byte, 4096), at)
		time.Sleep(w.second)
		if m, ok := w.Store.Movie(603); ok {
			t.Fatalf("read during its copy, %d bytes: %+v", m.File.Size, m)
		}
	}
	write([]byte{0}, size-1)
	if runtime.GOOS != "darwin" { // which does not tell that a program still writes it
		time.Sleep(20 * w.second)
		if m, ok := w.Store.Movie(603); ok {
			t.Fatalf("read during its copy: %+v", m)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the film", func() bool { return w.film(603).File != nil })
	if got := w.film(603).File.Size; got != size {
		t.Errorf("%d bytes", got)
	}
}

// TestWatchOwnFiles: what Cinearr itself writes in the library is not read again.
func TestWatchOwnFiles(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		old := append(slices.Clone(videoStart), "the old one"...)
		_, dest := d.replacing(t, r, old)
		s := d.Store.Settings()
		s.ImportMode, s.RecycleDays = "copy", 7
		if err := d.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		touch(t, filepath.Join(s.LibraryPath, "Other (2001)", "Other (2001).mkv"))
		touch(t, filepath.Join(s.SeriesPath, "Other (2001)", "Season 01", "Other - S01E01.mkv"))
		w := watched(t, d.App, 200*time.Millisecond)

		file, _, message := d.importNow(r)
		if !has(file, dest) || file.Size != 1<<20 {
			t.Fatalf("file %+v: %s", file, message)
		}
		if err := d.ImportSubtitle(r, []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), "x.srt", "fr"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * w.second)
		d.recycle(dest)
		time.Sleep(10 * w.second)
		w.mu.Lock()
		if len(w.read) > 0 {
			t.Errorf("read: %q", w.read)
		}
		w.mu.Unlock()
		// what the user does next is
		touch(t, dest)
		eventually(t, "the file of the user", func() bool {
			file, _ := d.of(r)
			return file != nil && file.Size == int64(len(videoStart))
		})
	})
}

// TestWatchUnplugged: a disk that is unplugged leaves the library as it is; what
// changed meanwhile is read when it is back.
func TestWatchUnplugged(t *testing.T) {
	for _, mounted := range []bool{false, true} { // whether the folder stays, empty
		t.Run(map[bool]string{false: "the folder is gone", true: "the folder is empty"}[mounted], func(t *testing.T) {
			w := watched(t, newLibrary(t), 50*time.Millisecond)
			away := func(p string) string { return p + " (away)" }
			for _, root := range []string{w.films, w.series} {
				rename(t, root, away(root))
				if mounted {
					if err := os.Mkdir(root, 0o755); err != nil {
						t.Fatal(err)
					}
				}
			}
			time.Sleep(30 * w.second)
			if w.film(27205).File == nil || w.episode(1).File == nil {
				t.Fatal("the library lost its files")
			}
			// the button does no more
			r := w.scanLibrary(context.Background())
			if len(r.Missing) > 0 || len(r.Errors) != 2 || w.film(27205).File == nil || w.episode(1).File == nil {
				t.Fatalf("the library lost its files: %+v", r)
			}

			remove(t, filepath.Join(away(w.films), "Inception (2010)"))
			touch(t, filepath.Join(away(w.films), "The Matrix (1999)", "The Matrix.mkv"))
			touch(t, filepath.Join(away(w.series), "Twin Peaks (1990)", "Season 02", "Twin Peaks - S02E02.mkv"))
			for _, root := range []string{w.films, w.series} {
				remove(t, root)
				rename(t, away(root), root)
			}
			eventually(t, "what changed meanwhile", func() bool {
				return w.film(27205).File == nil && w.film(603).File != nil && w.episode(2).File != nil
			})
			if w.episode(1).File == nil {
				t.Error("the episode that did not change is lost")
			}
		})
	}
}

// TestWatchPresent: the system says nothing of a disk that takes the place of the folder
// that is watched, or leaves it.
func TestWatchPresent(t *testing.T) {
	a := newLibrary(t)
	f := a.folderWatches()[0]
	f.root = a.Store.Settings().LibraryPath
	folder, err := os.Stat(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.folder = folder
	if !f.present() || !a.seenFull(f.root) {
		t.Error("the folder is not the one that is watched")
	}
	rename(t, f.root, f.root+" (away)")
	if f.present() || a.seenFull(f.root) {
		t.Error("a folder that is gone is there")
	}
	if err := os.Mkdir(f.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if f.present() || a.seenFull(f.root) {
		t.Error("another folder is the one that is watched")
	}
}

// TestWatchSettings: the watch follows the folder of the settings.
func TestWatchSettings(t *testing.T) {
	w := watched(t, newLibrary(t), 50*time.Millisecond)
	s := w.Store.Settings()
	s.LibraryPath = filepath.Join(filepath.Dir(w.films), "Movies")
	if err := os.Mkdir(s.LibraryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	w.MoveLibrary(w.films, s.LibraryPath, false)
	time.Sleep(15 * w.second)
	// the user moves the files afterwards
	if m := w.film(27205); m.File == nil || !strings.HasPrefix(m.File.Path, s.LibraryPath) {
		t.Fatalf("the film: %+v", m)
	}
	rename(t, filepath.Join(w.films, "Inception (2010)"), filepath.Join(s.LibraryPath, "Inception (2010)"))
	touch(t, filepath.Join(s.LibraryPath, "The Matrix (1999)", "The Matrix.mkv"))
	eventually(t, "a film of the new folder", func() bool { return w.film(603).File != nil })
	if m := w.film(27205); m.File == nil || m.Status != model.StatusAvailable {
		t.Errorf("the film moved: %+v", m)
	}
}

// TestScanEmptyFolder: the folder of a disk that is not plugged in may be there, empty.
func TestScanEmptyFolder(t *testing.T) {
	a := newLibrary(t)
	s := a.Store.Settings()
	for _, root := range []string{s.LibraryPath, s.SeriesPath} {
		remove(t, root)
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := a.scanLibrary(context.Background())
	if m, _ := a.Store.Movie(27205); m.File == nil || len(r.Missing) > 0 || len(r.Errors) != 2 {
		t.Errorf("film %+v, report %+v", m, r)
	}
}
