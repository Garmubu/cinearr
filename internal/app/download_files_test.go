package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/quality"
	"cinearr/internal/torrent"
)

// TestDownloadRules: what is done of each kind of file of a download, the same
// before it (torrent.Inspect) and at the import of a film or of an episode.
func TestDownloadRules(t *testing.T) {
	const film = "Serie.S01E01.mkv"
	type rule struct {
		name     string
		files    []string
		refused  string   // the reason, "" when accepted
		imported []string // the extensions found in the library
	}
	rules := []rule{
		{"a video and its subtitles", []string{film, "Serie.S01E01.fr.srt"}, "", []string{".mkv", ".srt"}},
		{"what comes with a film", []string{film, "Serie.S01E01.fr.srt", "Visit.url", "page.html", "poster.jpg", "Film.nfo", "read me.txt", "file.xyz", "README"}, "", []string{".mkv", ".srt"}},
		{"the same with a program", []string{film, "Serie.S01E01.fr.srt", "Visit.url", "page.html", "poster.jpg", "file.xyz", "Setup.exe"}, "executable file: Setup.exe", nil},
		{"a program of macOS", []string{film, "Setup.app/Contents/MacOS/Setup"}, "potentially dangerous file: Setup.app", nil},
		{"a refused extension", []string{film, "Ad.wmv"}, "file with an extension refused in the settings: Ad.wmv", nil},
		{"an archive beside", []string{film, "Extras.7z", "Extras.part1.rar", "Extras.zst"}, "", []string{".mkv"}},
		{"an archive alone", []string{"Serie.S01E01.rar", "Serie.S01E01.r00"}, "archive", nil},
		{"the parts of an archive", []string{"Serie.S01E01.mkv.001", "Serie.S01E01.mkv.002"}, "archive", nil},
		{"a disc image beside", []string{film, "Bonus.iso", "Bonus.img"}, "", []string{".mkv"}},
		{"a disc image alone", []string{"Serie.S01E01.iso"}, "no video file", nil},
		{"a playlist alone", []string{"Serie.S01E01.m3u"}, "no video file", nil},
		{"an unknown file alone", []string{"Serie.S01E01.xyz"}, "no video file", nil},
	}
	for _, ext := range []string{".MKV", ".webm", ".mp4", ".mov", ".avi", ".ts", ".m2ts", ".mpg", ".vob", ".flv", ".ogv", ".rm"} {
		rules = append(rules, rule{"video " + ext, []string{"Serie.S01E01" + ext}, "", []string{strings.ToLower(ext)}})
	}
	for _, n := range []string{"Play.lnk", "codec.vbs", "x.scr", "x.js", "x.msi", "x.ps1", "x.hta", "x.command", "x.desktop", "x.appimage", "x.apk", "x.py", "x.docm"} {
		rules = append(rules, rule{"risk " + n, []string{film, n}, "potentially dangerous file: " + n, nil})
	}
	for _, r := range rules {
		t.Run(r.name, func(t *testing.T) {
			var list []torrent.File
			size := func(p string) int64 { // a real film is not smaller
				if risk, _ := quality.FileRisk(p, nil); risk == "archive" || quality.IsMediaExtension(quality.Extension(p)) {
					return 60 << 20
				}
				return 1000
			}
			for _, f := range r.files {
				list = append(list, torrent.File{Path: "Release/" + f, Size: size(f)})
			}
			rejected := []string{".wmv"}
			if rep := torrent.Inspect(list, rejected); rep.OK != (r.refused == "") || !strings.Contains(strings.Join(rep.Problems, "\n"), r.refused) {
				t.Errorf("before the download: %+v", rep)
			}
			both(t, func(t *testing.T, d *checkedDownload, ref Ref) {
				s := d.Store.Settings()
				s.RejectedExtensions = rejected
				if err := d.Store.SaveSettings(s); err != nil {
					t.Fatal(err)
				}
				for _, f := range r.files {
					p := filepath.Join(d.dir, filepath.FromSlash(f))
					if filepath.Ext(f) == ".srt" {
						write(t, p, frenchText)
						continue
					}
					touchSize(t, p, size(f))
				}
				if r.refused != "" {
					d.refused(t, ref, r.refused)
					return
				}
				if file, status, message := d.importNow(ref); file == nil || status != model.StatusAvailable {
					t.Errorf("file %v, status %q, message %q", file, status, message)
				}
				if got := d.inLibrary(t); !slices.Equal(got, r.imported) {
					t.Errorf("in the library: %v, want %v", got, r.imported)
				}
				if len(d.removed) > 0 || len(filesOf(t, d.dir)) != len(r.files) {
					t.Errorf("the download changed: %v %v", d.removed, filesOf(t, d.dir))
				}
			})
		})
	}
}

// TestPlayRightFile: while it downloads, only a video is taken for the film.
func TestPlayRightFile(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		opened := useFakePlayer(t, d.App)
		p := filepath.Join(d.dir, "Film.mkv")
		touchSize(t, p, 1<<20)
		touchSize(t, filepath.Join(d.dir, "Film.iso"), 2<<20)
		touchSize(t, filepath.Join(d.dir, "Film.m3u"), 3<<20)
		touchSize(t, filepath.Join(d.dir, "Film.xyz"), 4<<20)
		if err := d.Play(r, true, SubtitleChoice{}, ""); err != nil {
			t.Fatal(err)
		}
		if o := opened(); !slices.Contains(o.args, p) {
			t.Errorf("opened: %v", o.args)
		}
	})
	// a download of one file, which is not a video, or not complete
	dir := t.TempDir()
	for name, want := range map[string]int{"Film.iso": 0, "Film.m3u": 0, "Film.mkv.exe": 0, "Film.mkv": 1, "Film.mkv.!qB": 1, "Film.mkv.part": 1} {
		p := filepath.Join(dir, name)
		touch(t, p)
		if got := videosIn(p, filesOf(t, p)); len(got) != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// TestSharedDownloadFolder: a torrent without a folder of its own is judged by
// its files, not by those of its neighbours.
func TestSharedDownloadFolder(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		d.shared = true
		d.list = `[{"name":"Serie.S01E01.mkv","size":60000000},{"name":"Subs/fr.srt","size":500},{"name":"left out.txt","size":5},{"name":"../outside.exe","size":5}]`
		touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 60_000_000)
		write(t, filepath.Join(d.dir, "Subs", "fr.srt"), frenchText)
		write(t, filepath.Join(d.dir, "Neighbour.mkv"), make([]byte, 1000)) // not complete
		touch(t, filepath.Join(d.dir, "game", "setup.exe"))
		touch(t, filepath.Join(filepath.Dir(d.dir), "outside.exe"))

		ts, err := d.Downloader().Torrents(context.Background(), []string{checkedHash})
		if err != nil || len(ts) != 1 || !ts[0].Shared {
			t.Fatalf("%+v %v", ts, err)
		}
		files, err := d.downloadFiles(context.Background(), ts[0], d.dir)
		if got := rel(t, d.dir, files); err != nil || !slices.Equal(got, []string{"Serie.S01E01.mkv", "Subs/fr.srt"}) {
			t.Fatalf("%v %v", got, err)
		}
		if file, status, message := d.importNow(r); file == nil || status != model.StatusAvailable {
			t.Errorf("file %v, status %q, message %q", file, status, message)
		}
		if got := d.inLibrary(t); !slices.Equal(got, []string{".mkv", ".srt"}) {
			t.Errorf("in the library: %v", got)
		}

		// none of its files is there: nothing is said of the release
		if _, err := d.downloadFiles(context.Background(), dlclient.Torrent{Hash: checkedHash, Shared: true}, t.TempDir()); err == nil {
			t.Error("no file, no error")
		}
	})
}

// TestNeighbourOfSameName: another torrent has a folder of the same name, where
// its video is not complete yet: it does not refuse this release.
func TestNeighbourOfSameName(t *testing.T) {
	for _, mine := range []bool{false, true} {
		both(t, func(t *testing.T, d *checkedDownload, r Ref) {
			touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 1<<20)
			write(t, filepath.Join(d.dir, "Serie.S01E02.mkv"), make([]byte, 2<<20))
			d.list = `[{"name":"Release/Serie.S01E01.mkv","size":1048576}]`
			if mine {
				d.list = `[{"name":"Release/Serie.S01E01.mkv","size":1048576},{"name":"Release/Serie.S01E02.mkv","size":2097152}]`
				d.refused(t, r, "this file is not a video: Serie.S01E02.mkv")
				return
			}
			if file, status, message := d.importNow(r); file == nil || file.Size != 1<<20 || status != model.StatusAvailable {
				t.Errorf("file %v, status %q, message %q", file, status, message)
			}
			if len(d.removed) > 0 {
				t.Errorf("removed: %v", d.removed)
			}
		})
	}
}

// TestScanKeepsDiscImage: the rules of the downloads do not apply to the
// library, whose disc images stay.
func TestScanKeepsDiscImage(t *testing.T) {
	d := newCheckedDownload(t)
	p := filepath.Join(d.library, "films", "Film (2020)", "Film (2020).iso")
	touch(t, p)
	d.Store.UpdateMovie(1, func(m *model.Movie) {
		m.File, m.Download, m.Status = &model.MovieFile{Path: p}, nil, model.StatusAvailable
	})
	useTMDB(t, fakeTMDB())
	if !d.StartScan() {
		t.Fatal("scan not started")
	}
	for i := 0; i < 100 && d.LastScan().Running; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	m, _ := d.Store.Movie(1)
	if _, err := os.Stat(p); err != nil || m.File == nil || m.File.Path != p || m.Status != model.StatusAvailable {
		t.Errorf("%v %+v", err, m)
	}
}
