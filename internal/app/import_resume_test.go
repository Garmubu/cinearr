package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"cinearr/internal/model"
)

// restart starts Cinearr on what an interruption left, and waits for the end of
// the import of r.
func (d *checkedDownload) restart(t *testing.T, r Ref) (file *model.MovieFile, status string) {
	t.Helper()
	a := New(d.Store, d.Log)
	// only the monitoring: no reading of the folders, no list, no request to TMDB
	a.startScan, a.lastRecycle, a.lastListCheck, a.lastSeriesCheck = true, time.Now(), time.Now(), time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { a.Run(ctx); close(ended) }()
	defer func() { cancel(); <-ended }()
	for deadline := time.Now().Add(20 * time.Second); d.followed(r) || a.isImporting(checkedHash); {
		if time.Now().After(deadline) {
			t.Fatal("the import was not done")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return d.of(r)
}

// of returns the file of r in the library and its status.
func (d *checkedDownload) of(r Ref) (file *model.MovieFile, status string) {
	if r.isSeries() {
		s, _ := d.Store.Series(r.Series)
		e := s.Episode(r.Season, r.Episode)
		return e.File, e.Status
	}
	m, _ := d.Store.Movie(r.Movie)
	return m.File, m.Status
}

// destination is where the video of the download goes, in the library.
func (d *checkedDownload) destination(r Ref) string {
	if r.isSeries() {
		return filepath.Join(d.library, "series", "Serie (2020)", "Season 01", "Serie - S01E01 - One [Bluray-1080p].mkv")
	}
	return filepath.Join(d.library, "films", "Film (2020)", "Film (2020) [Bluray-1080p].mkv")
}

// interrupted leaves in the library r alone, as a stop during its import does:
// noted as being imported, with the place of the video when placing is set.
func (d *checkedDownload) interrupted(r Ref, placing bool) (src, dest string) {
	src, dest = filepath.Join(d.dir, "Serie.S01E01.mkv"), d.destination(r)
	set := func(dl *model.Download) {
		if placing {
			dl.Placing = []model.Placement{{From: src, To: dest, Size: 1 << 20}}
		}
	}
	if r.isSeries() {
		_ = d.Store.DeleteMovie(1)
		d.Store.UpdateSeries(2, func(s *model.Series) {
			s.Downloads[0].Importing = true
			set(&s.Downloads[0].Download)
		})
	} else {
		_ = d.Store.DeleteSeries(2)
		d.Store.UpdateMovie(1, func(m *model.Movie) { set(m.Download) })
	}
	return src, dest
}

// TestImportResumed: an import that a stop interrupted is done at the next
// start, whatever it had time to do and however the files are imported.
func TestImportResumed(t *testing.T) {
	const size = 1 << 20
	inode := func(t *testing.T, p string) os.FileInfo {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		os.SameFile(fi, fi) // Windows only reads now what tells a file from another
		return fi
	}
	for _, c := range []struct {
		name, mode, state string
		placing           bool // noted by this version
		left              func(t *testing.T, src, dest string)
	}{
		{name: "by an older version", state: "stalledUP", left: func(*testing.T, string, string) {}},
		{name: "during the copy", mode: "copy", state: "uploading", placing: true, left: func(t *testing.T, _, dest string) {
			write(t, dest+partialExt, []byte("the start of the film"))
		}},
		{name: "once copied", mode: "copy", state: "uploading", placing: true, left: func(t *testing.T, _, dest string) {
			touchSize(t, dest, size)
		}},
		{name: "once linked", mode: "hardlink", state: "stalledUP", placing: true, left: func(t *testing.T, src, dest string) {
			_ = os.MkdirAll(filepath.Dir(dest), 0o755)
			if err := os.Link(src, dest); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "once moved", mode: "move", state: "missingFiles", placing: true, left: func(t *testing.T, src, dest string) {
			_ = os.MkdirAll(filepath.Dir(dest), 0o755)
			if err := os.Rename(src, dest); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "once moved under its provisional name", mode: "move", state: "missingFiles", placing: true, left: func(t *testing.T, src, dest string) {
			_ = os.MkdirAll(filepath.Dir(dest), 0o755)
			if err := os.Rename(src, dest+partialExt); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "once moved, the torrent removed", mode: "move", state: "absent", placing: true, left: func(t *testing.T, src, dest string) {
			_ = os.MkdirAll(filepath.Dir(dest), 0o755)
			if err := os.Rename(src, dest); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			both(t, func(t *testing.T, d *checkedDownload, r Ref) {
				if c.mode != "" {
					s := d.Store.Settings()
					s.ImportMode = c.mode
					if err := d.Store.SaveSettings(s); err != nil {
						t.Fatal(err)
					}
				}
				src, dest := d.interrupted(r, c.placing)
				touchSize(t, src, size)
				first := inode(t, src)
				c.left(t, src, dest)
				d.state = c.state

				file, status := d.restart(t, r)
				if file == nil || file.Path != dest || file.Size != size || status != model.StatusAvailable {
					t.Fatalf("file %+v, status %q", file, status)
				}
				if got := d.inLibrary(t); !slices.Equal(got, []string{".mkv"}) {
					t.Errorf("in the library: %v", got)
				}
				if fi := inode(t, dest); fi.Size() != size || c.mode != "copy" && !os.SameFile(fi, first) {
					t.Errorf("not the video of the download: %d bytes", fi.Size())
				}
				if want := c.mode == "move"; fileExists(src) == want || (file.TorrentHash == "") != want {
					t.Errorf("in the download: %v, torrent %q", fileExists(src), file.TorrentHash)
				}
				if h := d.Store.History(); len(h) != 1 || h[0].Kind != "imported" {
					t.Errorf("history: %+v", h)
				}
			})
		})
	}
}

// TestImportResumedReplacement: the subtitles that the interrupted import had
// already given to the new file are kept, and those of the release not doubled.
func TestImportResumedReplacement(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		src, dest := d.interrupted(r, true)
		touchSize(t, src, 1<<20)
		const text = "1\n00:00:01,000 --> 00:00:02,000\nBonjour\n"
		write(t, filepath.Join(d.dir, "Serie.S01E01.fr.srt"), []byte(text))
		base := dest[:len(dest)-len(" [Bluray-1080p].mkv")]
		old := &model.MovieFile{Path: base + " [WEBDL-720p].mkv", Size: 10, QualityID: 5, QualityName: "WEBDL-720p"}
		subs := []model.SubtitleFile{{Path: base + " [WEBDL-720p].en.srt", Language: "en"}}
		d.Store.UpdateMovie(1, func(m *model.Movie) { m.File, m.Subtitles = old, subs })
		d.Store.UpdateSeries(2, func(s *model.Series) { e := s.Episode(1, 1); e.File, e.Subtitles = old, subs })
		// the old video is in the recycle bin, its subtitle renamed, that of the
		// release copied: only the library was not told
		write(t, base+" [Bluray-1080p].en.srt", []byte("old"))
		write(t, base+" [Bluray-1080p].fr.srt", []byte(text))
		if err := os.Link(src, dest); err != nil {
			t.Fatal(err)
		}
		d.state = "uploading"

		if file, status := d.restart(t, r); file == nil || file.Path != dest || status != model.StatusAvailable {
			t.Fatalf("file %+v, status %q", file, status)
		}
		var got []model.SubtitleFile
		if r.isSeries() {
			s, _ := d.Store.Series(2)
			got = s.Episode(1, 1).Subtitles
		} else {
			m, _ := d.Store.Movie(1)
			got = m.Subtitles
		}
		if len(got) != 2 || got[0].Path != base+" [Bluray-1080p].en.srt" || got[1].Path != base+" [Bluray-1080p].fr.srt" {
			t.Errorf("subtitles: %+v", got)
		}
		if files := d.inLibrary(t); !slices.Equal(files, []string{".mkv", ".srt", ".srt"}) {
			t.Errorf("in the library: %v", files)
		}
	})
}

// TestImportSeasonResumed: a season some episodes of which had already been
// moved to the library is imported whole.
func TestImportSeasonResumed(t *testing.T) {
	d := newCheckedDownload(t)
	s := d.Store.Settings()
	s.ImportMode = "move"
	if err := d.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	name := func(n string) string { return filepath.Join(d.dir, "Serie.S01E0"+n+".mkv") }
	_, dest := d.interrupted(EpisodeRef(2, 1, 1), false)
	d.Store.UpdateSeries(2, func(s *model.Series) {
		s.Seasons[0].Episodes = append(s.Seasons[0].Episodes, model.Episode{Season: 1, Number: 2, Title: "Two", Status: model.StatusImporting, DownloadHash: checkedHash})
		dl := &s.Downloads[0]
		dl.ReleaseTitle = "Serie.S01.1080p.BluRay.x264-GRP"
		dl.Episodes = append(dl.Episodes, model.EpisodeKey{Season: 1, Episode: 2})
		dl.Placing = []model.Placement{{From: name("1"), To: dest, Size: 1 << 20}}
	})
	touchSize(t, dest, 1<<20) // left the download
	touchSize(t, name("2"), 2<<20)
	d.state = "missingFiles"

	d.restart(t, EpisodeRef(2, 1, 1))
	x, _ := d.Store.Series(2)
	for i, e := range x.Seasons[0].Episodes {
		if e.File == nil || e.File.Size != int64(i+1)<<20 || e.Status != model.StatusAvailable || !fileExists(e.File.Path) {
			t.Errorf("episode %d: %q %+v", i+1, e.Status, e.File)
		}
	}
	if got := d.inLibrary(t); len(got) != 2 {
		t.Errorf("in the library: %v", got)
	}
}

// TestImportOnce: a download being imported is not imported a second time, and is
// tried again when its import stops on an unexpected error.
func TestImportOnce(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		src, _ := d.interrupted(r, false)
		touchSize(t, src, 1<<20)
		d.state = "stalledUP"
		d.resumeImports()
		if _, status := d.of(r); status != model.StatusDownloading {
			t.Fatalf("status %q", status)
		}

		var runs atomic.Int32
		release := make(chan struct{})
		crash := func() { runs.Add(1); <-release; panic("an unexpected error") }
		waitFor := func(done func() bool) {
			t.Helper()
			for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("too long")
				}
			}
		}
		d.runImport(r, checkedHash, crash)
		waitFor(func() bool { return runs.Load() == 1 })
		d.runImport(r, checkedHash, crash)
		d.syncDownloads(context.Background())
		if _, status := d.of(r); status != model.StatusImporting || !d.isImporting(checkedHash) || !d.followed(r) {
			t.Errorf("status %q, importing %v", status, d.isImporting(checkedHash))
		}
		close(release)
		waitFor(func() bool { return !d.isImporting(checkedHash) })
		if _, status := d.of(r); status != model.StatusDownloading || runs.Load() != 1 {
			t.Errorf("after the error: status %q, %d imports", status, runs.Load())
		}

		d.syncDownloads(context.Background())
		waitFor(func() bool { return !d.isImporting(checkedHash) })
		if file, status := d.of(r); file == nil || status != model.StatusAvailable {
			t.Errorf("not tried again: %+v, status %q", file, status)
		}
	})
}

// TestImportGivenUp: a download given up leaves no unfinished copy in the
// library.
func TestImportGivenUp(t *testing.T) {
	for name, giveUp := range map[string]func(d *checkedDownload, r Ref) error{
		"cancelled": func(d *checkedDownload, r Ref) error {
			if r.isSeries() {
				return d.CancelSeriesDownload(context.Background(), r.Series, checkedHash, false)
			}
			return d.CancelDownload(context.Background(), r.Movie, false)
		},
		"deleted": func(d *checkedDownload, r Ref) error {
			if r.isSeries() {
				return d.DeleteSeries(context.Background(), r.Series, false)
			}
			return d.DeleteMovie(context.Background(), r.Movie, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, d *checkedDownload, r Ref) {
				_, dest := d.interrupted(r, true)
				write(t, dest+partialExt, []byte("the start of the film"))
				if err := giveUp(d, r); err != nil {
					t.Fatal(err)
				}
				if fileExists(filepath.Dir(dest)) {
					t.Errorf("left in the library: %v", d.inLibrary(t))
				}
			})
		})
	}
}

// TestImportOfNothing: a film or an episode noted as being imported whose
// download is no longer there.
func TestImportOfNothing(t *testing.T) {
	d := newCheckedDownload(t)
	file := &model.MovieFile{Path: "film.mkv"}
	_ = d.Store.PutMovie(model.Movie{TmdbID: 1, Status: model.StatusImporting})
	_ = d.Store.PutMovie(model.Movie{TmdbID: 3, Status: model.StatusImporting, File: file})
	_ = d.Store.PutSeries(model.Series{TmdbID: 2, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, Status: model.StatusImporting, DownloadHash: checkedHash},
		{Season: 1, Number: 2, Status: model.StatusImporting, DownloadHash: checkedHash, File: file},
		{Season: 1, Number: 3, Status: model.StatusFailed, DownloadHash: checkedHash},
	}}}})
	d.resumeImports()
	var got []string
	for _, id := range []int{1, 3} {
		m, _ := d.Store.Movie(id)
		got = append(got, m.Status)
	}
	s, _ := d.Store.Series(2)
	for e := range s.AllEpisodes() {
		got = append(got, e.Status)
	}
	if want := []string{model.StatusWanted, model.StatusAvailable, model.StatusWanted, model.StatusAvailable, model.StatusFailed}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}
