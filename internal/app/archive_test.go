package app

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwaples/rardecode/v2"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/rartest"
	"cinearr/internal/store"
)

// aVideo is a video of size bytes, different for each seed.
func aVideo(seed uint64, size int) []byte {
	r, b := rand.New(rand.NewPCG(seed, 0)), slices.Clone(videoStart)
	for len(b) < size {
		b = append(b, byte(r.Uint32()))
	}
	return b
}

// packed writes an archive in the download.
func (d *checkedDownload) packed(t *testing.T, a rartest.Archive, base string, files ...rartest.File) []string {
	t.Helper()
	volumes, err := a.Write(d.dir, base, files...)
	if err != nil {
		t.Fatal(err)
	}
	return volumes
}

// everything lists the files of a folder, by their path in it.
func everything(t *testing.T, root string) (files []string) {
	t.Helper()
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files
}

// importMode changes the import mode of the settings.
func (d *checkedDownload) importMode(t *testing.T, mode string) {
	t.Helper()
	s := d.Store.Settings()
	s.ImportMode = mode
	if err := d.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
}

// TestImportArchive: the video of a release in RAR archives is extracted to the
// library with its subtitles, and nothing else is written. The archives stay in
// the download, whose torrent goes on seeding.
func TestImportArchive(t *testing.T) {
	video := aVideo(1, 200_000)
	for name, a := range map[string]rartest.Archive{
		"RAR 4":                   {Format: 4},
		"RAR 4, volumes":          {Format: 4, Volume: 30_000},
		"RAR 4, volumes (.r00)":   {Format: 4, Volume: 30_000, OldNames: true},
		"RAR 5":                   {},
		"RAR 5, volumes":          {Volume: 30_000},
		"RAR 5, volumes (.r00)":   {Volume: 30_000, OldNames: true},
		"RAR 5, volumes, 1 a kB ": {Volume: 1000},
	} {
		for _, mode := range []string{"hardlink", "move"} {
			t.Run(name+", "+mode, func(t *testing.T) {
				both(t, func(t *testing.T, d *checkedDownload, r Ref) {
					d.importMode(t, mode)
					d.packed(t, a, "grp-release",
						rartest.File{Name: "grp-release.nfo", Data: []byte("group")},
						rartest.File{Name: "Sample", Dir: true},
						rartest.File{Name: "Sample/grp.mkv", Data: aVideo(2, 5000)},
						rartest.File{Name: "grp-release.mkv", Data: video},
						rartest.File{Name: "grp-release.fr.srt", Data: frenchText},
						rartest.File{Name: "cover.jpg", Data: []byte("\xff\xd8\xff")})
					// scene releases bring these beside
					d.packed(t, rartest.Archive{Format: 4}, "Subs/grp-release-subs",
						rartest.File{Name: "English.srt", Data: englishText},
						rartest.File{Name: "grp-release-subs.idx", Data: []byte("# VobSub index file")},
						rartest.File{Name: "grp-release-subs.rar", Data: []byte("Rar!")})
					write(t, filepath.Join(d.dir, "Sample", "grp-release-s.mkv"), aVideo(3, 5000))
					write(t, filepath.Join(d.dir, "grp-release.sfv"), []byte("sums"))
					before := everything(t, d.dir)

					file, status, message := d.importNow(r)
					if file == nil || file.Path != d.destination(r) || file.Size != int64(len(video)) || status != model.StatusAvailable {
						t.Fatalf("file %+v, status %q %q", file, status, message)
					}
					if b, err := os.ReadFile(file.Path); err != nil || !bytes.Equal(b, video) {
						t.Errorf("not the same video: %d bytes, %v", len(b), err)
					}
					base := strings.TrimSuffix(filepath.Base(file.Path), ".mkv")
					if got, want := everything(t, filepath.Dir(file.Path)), []string{base + ".en.srt", base + ".fr.srt", base + ".mkv"}; !slices.Equal(got, want) {
						t.Errorf("in the library: %q, want %q", got, want)
					}
					if len(d.inLibrary(t)) != 3 {
						t.Errorf("elsewhere in the library: %q", everything(t, d.library))
					}
					if got := everything(t, d.dir); !slices.Equal(got, before) {
						t.Errorf("in the download: %q, was %q", got, before)
					}
					if len(d.removed) > 0 || !file.Archived || file.TorrentHash != checkedHash {
						t.Errorf("no longer seeding: removed %v, file %+v", d.removed, file)
					}
				})
			})
		}
	}
}

// TestImportSeasonArchives: each episode of a season is extracted from its own
// archive, or from the only one of the release.
func TestImportSeasonArchives(t *testing.T) {
	for name, write := range map[string]func(t *testing.T, d *checkedDownload, videos []rartest.File){
		"one for each": func(t *testing.T, d *checkedDownload, videos []rartest.File) {
			for i, v := range videos {
				folder := fmt.Sprintf("Serie.S01E%02d.1080p.BluRay.x264-GRP/", i+1)
				// the name of the group for its files says nothing of the episode
				d.packed(t, rartest.Archive{Format: 4, Volume: 20_000, OldNames: true}, folder+"grp-abc", rartest.File{Name: "grp-abc.mkv", Data: v.Data},
					rartest.File{Name: "English.srt", Data: englishText})
			}
		},
		"numbered archives": func(t *testing.T, d *checkedDownload, videos []rartest.File) {
			for i, v := range videos {
				d.packed(t, rartest.Archive{}, fmt.Sprintf("serie.s01e%02d-grp", i+1), rartest.File{Name: "video.mkv", Data: v.Data},
					rartest.File{Name: "English.srt", Data: englishText})
			}
		},
		"one for all": func(t *testing.T, d *checkedDownload, videos []rartest.File) {
			var files []rartest.File
			for i, v := range videos {
				files = append(files, v, rartest.File{Name: fmt.Sprintf("Subs/Serie.S01E%02d/2_English.srt", i+1), Data: englishText})
			}
			d.packed(t, rartest.Archive{Volume: 33_333}, "Serie.S01.1080p.BluRay.x264-GRP", files...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCheckedDownload(t)
			var videos []rartest.File
			d.Store.UpdateSeries(2, func(s *model.Series) {
				dl := &s.Downloads[0]
				dl.ReleaseTitle, dl.Episodes, s.Seasons[0].Episodes = "Serie.S01.1080p.BluRay.x264-GRP", nil, nil
				for n := 1; n <= 3; n++ {
					s.Seasons[0].Episodes = append(s.Seasons[0].Episodes, model.Episode{Season: 1, Number: n, Status: model.StatusImporting, DownloadHash: checkedHash})
					dl.Episodes = append(dl.Episodes, model.EpisodeKey{Season: 1, Episode: n})
					videos = append(videos, rartest.File{Name: fmt.Sprintf("Serie.S01E%02d.mkv", n), Data: aVideo(uint64(n), 50_000+n)})
				}
			})
			write(t, d, videos)
			d.importNow(EpisodeRef(2, 1, 1))
			s, _ := d.Store.Series(2)
			for i, e := range s.Seasons[0].Episodes {
				if e.File == nil || e.Status != model.StatusAvailable || len(e.Subtitles) != 1 {
					t.Errorf("episode %d: %q %q, file %+v, subtitles %+v", e.Number, e.Status, e.StatusMessage, e.File, e.Subtitles)
				} else if b, _ := os.ReadFile(e.File.Path); !bytes.Equal(b, videos[i].Data) || !strings.Contains(e.File.Path, fmt.Sprintf("S01E%02d", e.Number)) {
					t.Errorf("episode %d: not its video in %s", e.Number, e.File.Path)
				}
			}
			if n := len(d.inLibrary(t)); n != 6 || len(d.removed) > 0 {
				t.Errorf("%d files in the library, removed %v", n, d.removed)
			}
		})
	}
}

// TestArchiveRefused: what is in an archive refuses its release as beside it.
func TestArchiveRefused(t *testing.T) {
	video := rartest.File{Name: "film.mkv", Data: aVideo(1, 50_000)}
	with := func(f ...rartest.File) []rartest.File { return append([]rartest.File{video}, f...) }
	for _, c := range []struct {
		name    string
		archive rartest.Archive
		files   []rartest.File
		reason  string
	}{
		{"password", rartest.Archive{}, []rartest.File{{Name: "film.mkv", Data: video.Data, Locked: true}}, "password"},
		{"password beside", rartest.Archive{}, with(rartest.File{Name: "password.txt", Data: []byte("x"), Locked: true}), "password"},
		{"password for the names", rartest.Archive{Locked: true}, with(), "password"},
		{"program", rartest.Archive{}, with(rartest.File{Name: "Codec/setup.exe", Data: []byte("MZ")}), "executable file: setup.exe"},
		{"double extension", rartest.Archive{}, with(rartest.File{Name: "film.mkv.scr ", Data: []byte("MZ")}), "potentially dangerous file: film.mkv.scr"},
		{"program of macOS", rartest.Archive{}, with(rartest.File{Name: "Player.app/Contents/run", Data: []byte("x")}), "potentially dangerous file: Player.app"},
		{"extension refused by the user", rartest.Archive{}, with(rartest.File{Name: "film.iso", Data: []byte("x")}), "refused in the settings: film.iso"},
		{"archive inside", rartest.Archive{}, with(rartest.File{Name: "film.zip", Data: []byte("PK")}), "archive inside the archive: film.zip"},
		{"archive alone inside", rartest.Archive{Volume: 9}, []rartest.File{{Name: "film.part1.rar", Data: []byte("Rar!Rar!Rar!Rar!")}}, "archive inside the archive: film.part1.rar"},
		{"no video", rartest.Archive{}, []rartest.File{{Name: "readme.txt", Data: []byte("text")}, {Name: "film.srt", Data: englishText}}, "no video file found"},
		{"nothing", rartest.Archive{}, nil, "no video file found"},
		{"false video", rartest.Archive{Volume: 1000}, []rartest.File{{Name: "film.mkv", Data: bytes.Repeat([]byte("Install the codec first. "), 1000)}}, "not a video: film.mkv"},
		{"empty video", rartest.Archive{}, []rartest.File{{Name: "film.mkv"}}, "not a video: film.mkv"},
		{"link to a video", rartest.Archive{}, []rartest.File{{Name: "film.mkv", Link: "/etc/passwd"}}, "no video file found"},
		{"video that fills the disk", rartest.Archive{}, []rartest.File{{Name: "film.mkv", Data: video.Data, Size: 5_000_000}}, "not a video: film.mkv"},
	} {
		for _, format := range []int{4, 5} {
			t.Run(fmt.Sprintf("%s, RAR %d", c.name, format), func(t *testing.T) {
				both(t, func(t *testing.T, d *checkedDownload, r Ref) {
					s := d.Store.Settings()
					s.RejectedExtensions = []string{".iso"}
					if err := d.Store.SaveSettings(s); err != nil {
						t.Fatal(err)
					}
					c.archive.Format = format
					d.packed(t, c.archive, "Release", c.files...)
					d.refused(t, r, c.reason)
				})
			})
		}
	}
	t.Run("not an archive", func(t *testing.T) {
		d := newCheckedDownload(t)
		write(t, filepath.Join(d.dir, "film.rar"), bytes.Repeat([]byte("nothing"), 1000))
		d.refused(t, MovieRef(1), "not an archive: film.rar")
	})
}

// TestArchiveFails: an archive that is damaged or not whole is an import error,
// that leaves nothing in the library.
func TestArchiveFails(t *testing.T) {
	video := aVideo(1, 50_000)
	volumes := rartest.Archive{Volume: 10_000}
	for _, c := range []struct {
		name, message string
		damage        func(t *testing.T, d *checkedDownload)
		again         bool // tried again soon
	}{
		{"damaged", "the archive is damaged: film.part01.rar", func(t *testing.T, d *checkedDownload) {
			d.packed(t, volumes, "film", rartest.File{Name: "film.mkv", Data: video, Damaged: true})
		}, false},
		{"cut", "the archive is damaged: film.rar", func(t *testing.T, d *checkedDownload) {
			v := d.packed(t, rartest.Archive{Format: 4}, "film", rartest.File{Name: "film.mkv", Data: video})
			_ = os.Truncate(v[0], 30_000)
		}, false},
		{"without its first volume", "a volume of the archive is missing: film.part0", func(t *testing.T, d *checkedDownload) {
			_ = os.Remove(d.packed(t, volumes, "film", rartest.File{Name: "film.mkv", Data: video})[0])
		}, false},
		{"without a volume", "a volume of the archive is missing: film.part01.rar", func(t *testing.T, d *checkedDownload) {
			_ = os.Remove(d.packed(t, volumes, "film", rartest.File{Name: "film.mkv", Data: video})[2])
		}, false},
		{"without its last volume", "a volume of the archive is missing: film.rar", func(t *testing.T, d *checkedDownload) {
			v := d.packed(t, rartest.Archive{Format: 4, Volume: 10_000, OldNames: true}, "film", rartest.File{Name: "film.mkv", Data: video})
			_ = os.Remove(v[len(v)-1])
		}, false},
		{"not enough space", "not enough free space", func(t *testing.T, d *checkedDownload) {
			d.packed(t, volumes, "film", rartest.File{Name: "film.mkv", Data: video})
			s := d.Store.Settings()
			s.MinFreeSpaceMB = 1 << 40
			if err := d.Store.SaveSettings(s); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			both(t, func(t *testing.T, d *checkedDownload, r Ref) {
				c.damage(t, d)
				file, status, message := d.importNow(r)
				if file != nil || status != model.StatusFailed || !strings.Contains(message, c.message) || !strings.HasPrefix(message, "Import failed: ") {
					t.Errorf("file %+v, status %q %q", file, status, message)
				}
				if got := everything(t, d.library); len(got) > 0 {
					t.Errorf("in the library: %q", got)
				}
				d.kept(t, r)
				if got := d.importDue(checkedHash, true); got != c.again {
					t.Errorf("tried again soon: %v", got)
				}
				// downloaded again by the client
				if d.importDue(checkedHash, false) || !d.importDue(checkedHash, true) {
					t.Error("not tried again")
				}
			})
		})
	}
}

// TestRealArchives: archives written by RAR itself (testdata/rar), compressed, one
// file after the other, behind a password or with links.
func TestRealArchives(t *testing.T) {
	for name, want := range map[string]string{
		"rar3-solid":        "stest1.txt 2048 c5b7e6a2, stest2.txt 2048 c5b7e6a2",
		"rar5-solid":        "stest1.txt 2048 c5b7e6a2, stest2.txt 2048 c5b7e6a2",
		"rar3-comment-psw":  "password",
		"rar3-comment-hpsw": "password",
		"rar5-psw":          "password",
		"rar5-hpsw":         "password",
		"rar3-symlink-unix": "data.txt 5 e6c1c582",
		"rar5-symlink-unix": "data.txt 5 e6c1c582",
	} {
		archive := filepath.Join("testdata", "rar", name+".rar")
		_, problem, err := scanArchives(archive, []string{archive}, 0, nil)
		if want == "password" {
			if err != nil || !strings.Contains(problem, "password") {
				t.Errorf("%s: %q, %v", name, problem, err)
			}
			continue
		}
		if err != nil || problem != "no video file found" {
			t.Errorf("%s: %q, %v", name, problem, err)
		}
		var got []string
		_, err = readArchive(archive, func(f *rardecode.FileHeader, content io.Reader) error {
			if isLink(f) {
				return nil
			}
			b, err := io.ReadAll(content)
			got = append(got, fmt.Sprintf("%s %d %08x", f.Name, len(b), crc32.ChecksumIEEE(b)))
			return err
		})
		if s := strings.Join(got, ", "); err != nil || s != want {
			t.Errorf("%s: %s, %v", name, s, err)
		}
	}
}

func FuzzArchive(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("testdata", "rar", "*.rar"))
	dir := f.TempDir()
	for _, format := range []int{4, 5} {
		p, err := rartest.Archive{Format: format}.Write(dir, "seed", rartest.File{Name: "film.mkv", Data: aVideo(1, 500)}, rartest.File{Name: "a.srt", Data: englishText})
		if err != nil {
			f.Fatal(err)
		}
		files = append(files, p...)
		b, _ := os.ReadFile(p[0])
		f.Add(b)
	}
	for _, p := range files {
		b, _ := os.ReadFile(p)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p := filepath.Join(t.TempDir(), "a.rar")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		videos, _, _ := scanArchives(p, []string{p}, 0, nil)
		for _, v := range videos {
			var out bytes.Buffer
			if err := v.extract(&out); err == nil && int64(out.Len()) != v.size {
				t.Errorf("%d bytes written, %d announced", out.Len(), v.size)
			}
		}
		packedSubtitles([]string{p})
	})
}

// TestArchiveCancelled: a download cancelled while its archive is extracted leaves
// nothing behind, and no error.
func TestArchiveCancelled(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		volumes := d.packed(t, rartest.Archive{Volume: 10_000}, "film", rartest.File{Name: "film.mkv", Data: aVideo(1, 50_000)})
		_, _, videos, problem, _ := d.readDownload(t.Context(), model.Download{Hash: checkedHash}, dlclient.Torrent{Hash: checkedHash, ContentPath: d.dir}, 0)
		if len(videos) != 1 || problem != "" {
			t.Fatalf("videos %+v, %q", videos, problem)
		}
		dl, _ := d.download(r, checkedHash)
		d.cancelDownload(t.Context(), r, dl, false)
		_ = os.Remove(volumes[3]) // as its client does
		if _, err := d.place(r, checkedHash, videos[0], d.destination(r), nil); err == nil {
			t.Error("extracted")
		}
		if _, status := d.of(r); status != model.StatusWanted || len(everything(t, d.library)) > 0 {
			t.Errorf("status %q, in the library %q", status, everything(t, d.library))
		}
	})
}

// TestArchivePaths: the names in an archive never lead anywhere.
func TestArchivePaths(t *testing.T) {
	video := aVideo(1, 50_000)
	for _, name := range []string{"../film.mkv", "../../../../film.mkv", "/film.mkv", "a/../../film.mkv", `C:\film.mkv`, `..\film.mkv`, "./film.mkv", "film.mkv:stream.mkv", "\\\\server\\share\\film.mkv"} {
		for _, format := range []int{4, 5} {
			t.Run(fmt.Sprintf("%s, RAR %d", name, format), func(t *testing.T) {
				both(t, func(t *testing.T, d *checkedDownload, r Ref) {
					d.packed(t, rartest.Archive{Format: format}, "Release", rartest.File{Name: name, Data: video},
						rartest.File{Name: strings.TrimSuffix(name, ".mkv") + ".fr.srt", Data: frenchText})
					file, status, message := d.importNow(r)
					if file == nil || file.Path != d.destination(r) || status != model.StatusAvailable {
						t.Fatalf("file %+v, status %q %q", file, status, message)
					}
					root, _ := filepath.Rel(filepath.Dir(d.library), strings.TrimSuffix(file.Path, ".mkv"))
					want := []string{"downloads/Release/Release.rar", filepath.ToSlash(root) + ".fr.srt", filepath.ToSlash(root) + ".mkv"}
					if got := everything(t, filepath.Dir(d.library)); !slices.Equal(got, want) {
						t.Errorf("files %q, want %q", got, want)
					}
				})
			})
		}
	}
}

// TestArchiveResumed: an extraction that was interrupted starts again from the
// beginning, whatever it left. One that was finished is not done twice.
func TestArchiveResumed(t *testing.T) {
	video := aVideo(1, 50_000)
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		volumes := d.packed(t, rartest.Archive{Volume: 10_000}, "Release", rartest.File{Name: "Film.mkv", Data: video})
		_, dest := d.interrupted(r, false)
		d.updateDownload(r, checkedHash, func(dl *model.Download) {
			dl.Extracting = true
			dl.Placing = []model.Placement{{From: packedPath(volumes[0], "Film.mkv"), To: dest, Size: int64(len(video)), Archive: volumes[0]}}
		})
		write(t, dest+partialExt, make([]byte, len(video))) // its size, and not its content
		d.state = "stalledUP"
		file, status := d.restart(t, r)
		if file == nil || status != model.StatusAvailable {
			t.Fatalf("file %+v, status %q", file, status)
		}
		if b, _ := os.ReadFile(dest); !bytes.Equal(b, video) {
			t.Error("not the same video")
		}
		if got := d.inLibrary(t); !slices.Equal(got, []string{".mkv"}) {
			t.Errorf("in the library: %v", got)
		}
	})
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		volumes := d.packed(t, rartest.Archive{}, "Release", rartest.File{Name: "Film.mkv", Data: video})
		_, dest := d.interrupted(r, false)
		d.updateDownload(r, checkedHash, func(dl *model.Download) {
			dl.Placing = []model.Placement{{From: packedPath(volumes[0], "Film.mkv"), To: dest, Size: int64(len(video)), Archive: volumes[0]}}
		})
		write(t, dest, video)
		before, _ := os.Stat(dest)
		d.state = "stalledUP"
		file, status := d.restart(t, r)
		if after, _ := os.Stat(dest); file == nil || status != model.StatusAvailable || !os.SameFile(before, after) || !file.Archived {
			t.Errorf("file %+v, status %q", file, status)
		}
	})
}

// TestArchivedDownload: nothing of a release in archives is played while it
// downloads, and it is not a source of the cross-seed.
func TestArchivedDownload(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		d.packed(t, rartest.Archive{Volume: 10_000}, "Release", rartest.File{Name: "Film.mkv", Data: aVideo(1, 50_000)})
		d.list = `[{"name":"Release/Release.part01.rar","size":900000000},{"name":"Release/Release.part02.rar","size":600000000},{"name":"Release/Sample/grp.mkv","size":60000000}]`
		dl := func() model.Download { dl, _ := d.download(r, checkedHash); return dl }
		d.updateDownload(r, checkedHash, func(dl *model.Download) { dl.Checked = false })
		d.syncDownloads(t.Context())
		if got := dl(); !got.Checked || !got.Archived {
			t.Fatalf("download %+v", got)
		}
		if err := d.Play(r, true, SubtitleChoice{}, ""); err == nil || !strings.Contains(err.Error(), "archive") {
			t.Errorf("played: %v", err)
		}
		s := d.Store.Settings()
		s.CrossSeed = &store.CrossSeedSettings{Enabled: true}
		if err := d.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		if file, status, message := d.importNow(r); file == nil {
			t.Fatalf("status %q %q", status, message)
		}
		d.cs.mu.Lock()
		searched := d.cs.running
		d.cs.mu.Unlock()
		if searched {
			t.Error("searched for the cross-seed after its import")
		}
		if n, err := d.SearchCrossSeeds(r, 0); n != 0 || err == nil || !strings.Contains(err.Error(), "nothing to share") {
			t.Errorf("%d cross-seeds searched, %v", n, err)
		}
	})
}
