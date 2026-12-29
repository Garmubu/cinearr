package app

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
)

const checkedHash = "0123456789ABCDEF0123456789ABCDEF01234567"

// checkedDownload is a finished download of the film 1 and of the episode
// S01E01 of the series 2, in a qBittorrent whose files are in the folder dir.
type checkedDownload struct {
	*App
	dir, library string
	shared       bool   // dir is the download folder itself
	list         string // the files the client gives (JSON)
	state        string // of the torrent, finished; "" while it downloads, "absent" once it left the client

	mu      sync.Mutex
	removed []string // the requests that remove a torrent
}

// both runs fn for the film, then for the episode, each with its download.
func both(t *testing.T, fn func(t *testing.T, d *checkedDownload, r Ref)) {
	t.Helper()
	for name, r := range map[string]Ref{"film": MovieRef(1), "episode": EpisodeRef(2, 1, 1)} {
		t.Run(name, func(t *testing.T) { fn(t, newCheckedDownload(t), r) })
	}
}

func newCheckedDownload(t *testing.T) *checkedDownload {
	t.Helper()
	root := t.TempDir()
	d := &checkedDownload{App: testApp(t), dir: filepath.Join(root, "downloads", "Release"), library: filepath.Join(root, "library")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/app/webapiVersion":
			_, _ = io.WriteString(w, "2.11.4")
		case "/api/v2/torrents/info":
			save := filepath.Dir(d.dir)
			if d.shared {
				save = d.dir + string(filepath.Separator)
			}
			state, done := cmp.Or(d.state, "downloading"), 1.0
			switch d.state {
			case "absent":
				_, _ = io.WriteString(w, "[]")
				return
			case "":
				done = 0.5
			}
			fmt.Fprintf(w, `[{"hash":%q,"state":%q,"progress":%v,"size":1500000000,"content_path":%q,"save_path":%q}]`, strings.ToLower(checkedHash), state, done, d.dir, save)
		case "/api/v2/torrents/files":
			_, _ = io.WriteString(w, d.list)
		case "/api/v2/torrents/delete":
			d.mu.Lock()
			d.removed = append(d.removed, r.FormValue("hashes")+" "+r.FormValue("deleteFiles"))
			d.mu.Unlock()
		default:
			_, _ = io.WriteString(w, "Ok.")
		}
	}))
	t.Cleanup(srv.Close)
	s := d.Store.Settings()
	s.SetupDone, s.LibraryPath, s.SeriesPath, s.MinFreeSpaceMB = true, filepath.Join(d.library, "films"), filepath.Join(d.library, "series"), 0
	s.Client = dlclient.Settings{Kind: dlclient.QBittorrent, URL: srv.URL}
	s.AutoGrab, s.Subtitles.Auto = false, false
	if err := d.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	_ = d.Store.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Year: 2020, Status: model.StatusImporting,
		Download: &model.Download{Hash: checkedHash, ReleaseTitle: "Film.2020.1080p.BluRay.x264-GRP", Checked: true}})
	_ = d.Store.PutSeries(model.Series{TmdbID: 2, Title: "Serie", Year: 2020,
		Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Season: 1, Number: 1, Title: "One", Status: model.StatusImporting, DownloadHash: checkedHash}}}},
		Downloads: []model.SeriesDownload{{Download: model.Download{Hash: checkedHash, ReleaseTitle: "Serie.S01E01.1080p.BluRay.x264-GRP", Checked: true},
			Episodes: []model.EpisodeKey{{Season: 1, Episode: 1}}}}})
	return d
}

// importNow imports the download of r, and returns the file it has then in the
// library, its status and the reason of a failure.
func (d *checkedDownload) importNow(r Ref) (file *model.MovieFile, status, message string) {
	t := dlclient.Torrent{Hash: checkedHash, ContentPath: d.dir, Shared: d.shared, Completed: true}
	if r.isSeries() {
		d.importSeriesDownload(context.Background(), r.Series, checkedHash, t)
		s, _ := d.Store.Series(r.Series)
		e := s.Episode(r.Season, r.Episode)
		return e.File, e.Status, e.StatusMessage
	}
	d.importDownload(context.Background(), r.Movie, t)
	m, _ := d.Store.Movie(r.Movie)
	return m.File, m.Status, m.StatusMessage
}

// followed tells whether r still has its download.
func (d *checkedDownload) followed(r Ref) bool {
	if r.isSeries() {
		s, _ := d.Store.Series(r.Series)
		return s.DownloadByHash(checkedHash) != nil
	}
	m, _ := d.Store.Movie(r.Movie)
	return m.Download != nil
}

// inLibrary lists the files of the library, by their extension.
func (d *checkedDownload) inLibrary(t *testing.T) (exts []string) {
	t.Helper()
	_ = filepath.WalkDir(d.library, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			exts = append(exts, filepath.Ext(p))
		}
		return nil
	})
	slices.Sort(exts)
	return exts
}

// refused checks that the release of r was treated as a dangerous one: removed
// with its files, blocklisted, the reason in the history.
func (d *checkedDownload) refused(t *testing.T, r Ref, reason string) {
	t.Helper()
	file, status, message := d.importNow(r)
	if file != nil || status != model.StatusFailed || !strings.Contains(message, reason) {
		t.Errorf("file %v, status %q, message %q", file, status, message)
	}
	if got := d.inLibrary(t); len(got) > 0 {
		t.Errorf("in the library: %v", got)
	}
	if want := []string{strings.ToLower(checkedHash) + " true"}; !slices.Equal(d.removed, want) || d.followed(r) {
		t.Errorf("removed: %v, still followed: %v", d.removed, d.followed(r))
	}
	if l := d.Store.Blocklist(); len(l) != 1 || !strings.Contains(l[0].Reason, reason) {
		t.Errorf("blocklist: %+v", l)
	}
	if h := d.Store.History(); len(h) == 0 || h[0].Kind != "blocked" || !strings.Contains(h[0].Message, reason) {
		t.Errorf("history: %+v", h)
	}
}

// kept checks that nothing was removed nor blocklisted.
func (d *checkedDownload) kept(t *testing.T, r Ref) {
	t.Helper()
	if len(d.removed) > 0 || len(d.Store.Blocklist()) > 0 || !d.followed(r) {
		t.Errorf("removed: %v, blocklist: %+v, followed: %v", d.removed, d.Store.Blocklist(), d.followed(r))
	}
}

// fakeVideos are contents that no player should open, whatever their name.
func fakeVideos() map[string][]byte {
	fill := strings.Repeat("0123456789abcdef", 4096)
	return map[string][]byte{
		"text":     []byte("Download the film at http://127.0.0.1/\r\n"),
		"web page": []byte("<!DOCTYPE html><html><body>film</body></html>"),
		"archive":  []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00" + fill),
		"program":  []byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xFF\xFF\x00\x00" + fill),
		"zeros":    make([]byte, 1<<20),
		"nothing":  nil,
	}
}

// TestImportNotVideo: a file with the name of a video that is not one refuses
// the release, at the import of a film as of an episode.
func TestImportNotVideo(t *testing.T) {
	for kind, content := range fakeVideos() {
		for _, name := range []string{"Serie.S01E01.mkv", "Serie.S01E01.MP4"} {
			t.Run(kind+" "+filepath.Ext(name), func(t *testing.T) {
				both(t, func(t *testing.T, d *checkedDownload, r Ref) {
					write(t, filepath.Join(d.dir, name), content)
					d.refused(t, r, "this file is not a video: "+name)
				})
			})
		}
	}
	t.Run("next to a real one", func(t *testing.T) {
		both(t, func(t *testing.T, d *checkedDownload, r Ref) {
			touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 1<<20)
			write(t, filepath.Join(d.dir, "Extras", "bonus.mp4"), []byte("text"))
			d.refused(t, r, "this file is not a video: bonus.mp4")
		})
	})
}

// TestImportEachFormat: a real video of each format is imported, then played.
func TestImportEachFormat(t *testing.T) {
	paths, _ := filepath.Glob("../mediainfo/testdata/formats/film.*")
	if len(paths) < 14 {
		t.Fatalf("%d formats", len(paths))
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		ext := filepath.Ext(p)
		t.Run(ext, func(t *testing.T) {
			both(t, func(t *testing.T, d *checkedDownload, r Ref) {
				write(t, filepath.Join(d.dir, "Serie.S01E01"+ext), b)
				file, status, message := d.importNow(r)
				if file == nil || status != model.StatusAvailable || !slices.Equal(d.inLibrary(t), []string{ext}) {
					t.Fatalf("file %v, status %q, message %q, library %v", file, status, message, d.inLibrary(t))
				}
				opened := useFakePlayer(t, d.App)
				if err := d.Play(r, false, SubtitleChoice{}, ""); err != nil {
					t.Fatal(err)
				}
				if p := opened(); !slices.Contains(p.args, file.Path) {
					t.Errorf("opened: %v", p.args)
				}
			})
		})
	}
}

// TestImportUnreadable: a file that cannot be read says nothing of the
// release, which is neither removed nor blocklisted.
func TestImportUnreadable(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		p := filepath.Join(d.dir, "Serie.S01E01.mkv")
		if err := os.MkdirAll(d.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(d.dir, "gone"), p); err != nil {
			t.Skip(err) // Windows without the right to make links
		}
		file, status, message := d.importNow(r)
		if file != nil || status != model.StatusFailed || !strings.Contains(message, "the file cannot be read") {
			t.Errorf("file %v, status %q, message %q", file, status, message)
		}
		d.kept(t, r)

		// readable again: the next try imports it
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		touch(t, p)
		if file, status, message = d.importNow(r); file == nil || status != model.StatusAvailable {
			t.Errorf("file %v, status %q, message %q", file, status, message)
		}
	})
}

// TestPlayNotVideo: what is already in the library and is not a video is
// neither opened nor changed.
func TestPlayNotVideo(t *testing.T) {
	for kind, content := range fakeVideos() {
		t.Run(kind, func(t *testing.T) {
			both(t, func(t *testing.T, d *checkedDownload, r Ref) {
				p := filepath.Join(d.library, "Film.mkv")
				write(t, p, content)
				d.Store.UpdateMovie(1, func(m *model.Movie) { m.File, m.Download = &model.MovieFile{Path: p}, nil })
				d.Store.UpdateSeries(2, func(s *model.Series) { s.Episode(1, 1).File = &model.MovieFile{Path: p} })
				setPlayer(t, d.App, filepath.Join(t.TempDir(), "none")) // the file is looked at first
				if err := d.Play(r, false, SubtitleChoice{}, ""); err == nil || err.Error() != "This file is not a video." {
					t.Errorf("%v", err)
				}
				if got, err := os.ReadFile(p); err != nil || string(got) != string(content) {
					t.Errorf("the file changed: %v", err)
				}
				if h := d.Store.History(); len(h) > 0 {
					t.Errorf("history: %+v", h)
				}
			})
		})
	}
}

// TestPlayDisc: the image of a disc of the library still goes to the player.
func TestPlayDisc(t *testing.T) {
	d := newCheckedDownload(t)
	p := filepath.Join(d.library, "Film.iso")
	write(t, p, append(make([]byte, 16*2048+1), "CD001\x01"...))
	d.Store.UpdateMovie(1, func(m *model.Movie) { m.File, m.Download = &model.MovieFile{Path: p}, nil })
	opened := useFakePlayer(t, d.App)
	if err := d.Play(MovieRef(1), false, SubtitleChoice{}, ""); err != nil {
		t.Fatal(err)
	}
	opened()
	write(t, p, []byte("http://127.0.0.1/film.mkv"))
	if err := d.Play(MovieRef(1), false, SubtitleChoice{}, ""); err == nil || err.Error() != "This file is not a video." {
		t.Errorf("%v", err)
	}
}

// TestPlayWhileDownloading: a video opens once its files were checked and its
// start has arrived; until then it is not taken for something else.
func TestPlayWhileDownloading(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		opened := useFakePlayer(t, d.App)
		play := func(want string) {
			t.Helper()
			if err := d.Play(r, true, SubtitleChoice{}, ""); err == nil || err.Error() != want {
				t.Errorf("%v, want %q", err, want)
			}
			d.kept(t, r)
		}
		const notReady, notVideo = "the download is not ready to be played yet", "This file is not a video."
		p := filepath.Join(d.dir, "Serie.S01E01.mkv")

		if err := os.MkdirAll(d.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		play(notReady) // no file yet
		write(t, p, nil)
		play(notReady) // an empty one
		write(t, p, make([]byte, 1<<20))
		play(notReady) // its place on the disk
		write(t, p, []byte("<!DOCTYPE html>"))
		play(notVideo)

		touchSize(t, p, 1<<20)
		d.setChecked(false)
		play(notReady) // the list of the files is not checked
		d.setChecked(true)
		if err := d.Play(r, true, SubtitleChoice{}, ""); err != nil {
			t.Fatal(err)
		}
		if o := opened(); !slices.Contains(o.args, p) {
			t.Errorf("opened: %v", o.args)
		}
		d.kept(t, r)
	})
}

func (d *checkedDownload) setChecked(on bool) {
	d.Store.UpdateMovie(1, func(m *model.Movie) { m.Download.Checked = on })
	d.Store.UpdateSeries(2, func(s *model.Series) { s.Downloads[0].Checked = on })
}
