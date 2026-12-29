package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cinearr/internal/model"
)

// replacing gives r a file in the library with the name that its download will
// have, of which it returns the path, and a finished download.
func (d *checkedDownload) replacing(t *testing.T, r Ref, old []byte) (src, dest string) {
	t.Helper()
	src, dest = filepath.Join(d.dir, "Serie.S01E01.mkv"), d.destination(r)
	touchSize(t, src, 1<<20)
	write(t, dest, old)
	file := &model.MovieFile{Path: dest, Size: int64(len(old)), QualityID: 7, QualityName: "Bluray-1080p"}
	d.Store.UpdateMovie(1, func(m *model.Movie) { m.File = file })
	d.Store.UpdateSeries(2, func(s *model.Series) { s.Episode(1, 1).File = file })
	return src, dest
}

// withBin runs fn for each import mode, with the recycle bin and without it.
func withBin(t *testing.T, fn func(t *testing.T, d *checkedDownload, r Ref, mode string, bin bool)) {
	t.Helper()
	for _, mode := range []string{"hardlink", "copy", "move"} {
		for _, bin := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, bin %v", mode, bin), func(t *testing.T) {
				both(t, func(t *testing.T, d *checkedDownload, r Ref) {
					s := d.Store.Settings()
					s.ImportMode, s.RecycleDays = mode, 7
					if !bin {
						s.RecycleDays = 0
					}
					if err := d.Store.SaveSettings(s); err != nil {
						t.Fatal(err)
					}
					fn(t, d, r, mode, bin)
				})
			})
		}
	}
}

// binned lists the content of the files of the recycle bins.
func (d *checkedDownload) binned(t *testing.T) (files [][]byte) {
	t.Helper()
	for _, root := range []string{"films", "series"} {
		_ = filepath.WalkDir(filepath.Join(d.library, root, RecycleDir), func(p string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				b, _ := os.ReadFile(p)
				files = append(files, b)
			}
			return nil
		})
	}
	return files
}

// TestReplaceSameName: a new release with the name of the file it replaces takes
// its place once complete, and that file goes to the recycle bin.
func TestReplaceSameName(t *testing.T) {
	old := append(slices.Clone(videoStart), "the old one"...)
	withBin(t, func(t *testing.T, d *checkedDownload, r Ref, mode string, bin bool) {
		src, dest := d.replacing(t, r, old)
		write(t, dest+partialExt, []byte("left by an earlier version"))
		file, status, message := d.importNow(r)
		if file == nil || file.Path != dest || file.Size != 1<<20 || status != model.StatusAvailable {
			t.Fatalf("file %+v, status %q %q", file, status, message)
		}
		if sizeOf(dest) != 1<<20 || fileExists(src) != (mode != "move") || sameFile(src, dest) != (mode == "hardlink") {
			t.Errorf("%d bytes in the library, still in the download: %v, same file: %v", sizeOf(dest), fileExists(src), sameFile(src, dest))
		}
		want, names := [][]byte(nil), []string{".mkv"}
		if bin {
			want, names = [][]byte{old}, []string{".mkv", ".mkv"}
		}
		if got := d.binned(t); !slices.EqualFunc(got, want, bytes.Equal) {
			t.Errorf("in the recycle bin: %q", got)
		}
		if got := d.inLibrary(t); !slices.Equal(got, names) {
			t.Errorf("in the library and its bin: %v", got)
		}
	})
}

// TestReplaceFails: a new release that cannot be written leaves the old file
// where it is, whole, and nothing else.
func TestReplaceFails(t *testing.T) {
	old := append(slices.Clone(videoStart), "the old one"...)
	for _, reason := range []string{"no space", "no right to write"} {
		t.Run(reason, func(t *testing.T) {
			withBin(t, func(t *testing.T, d *checkedDownload, r Ref, mode string, bin bool) {
				src, dest := d.replacing(t, r, old)
				if reason == "no space" {
					s := d.Store.Settings()
					s.ImportMode, s.MinFreeSpaceMB = "copy", 1<<40
					if err := d.Store.SaveSettings(s); err != nil {
						t.Fatal(err)
					}
				} else {
					// a folder has the provisional name: nothing can be written
					// there, even by an administrator
					write(t, filepath.Join(dest+partialExt, "file"), nil)
				}
				before := d.inLibrary(t)
				file, status, message := d.importNow(r)
				if file == nil || file.Path != dest || file.Size != int64(len(old)) || status != model.StatusFailed || message == "" {
					t.Errorf("file %+v, status %q %q", file, status, message)
				}
				if b, err := os.ReadFile(dest); err != nil || !bytes.Equal(b, old) {
					t.Errorf("the old file: %q, %v", b, err)
				}
				if got := d.inLibrary(t); !slices.Equal(got, before) || sizeOf(src) != 1<<20 {
					t.Errorf("in the library: %v, in the download: %d bytes", got, sizeOf(src))
				}
				d.kept(t, r)
			})
		})
	}
}

// TestReplaceNotRenamed: when the new file cannot take the name of the old one,
// each goes back where it was.
func TestReplaceNotRenamed(t *testing.T) {
	d := newCheckedDownload(t)
	dest := d.destination(MovieRef(1))
	write(t, dest, []byte("the old one"))
	if err := d.replace(dest, dest+partialExt); err == nil {
		t.Error("no error")
	}
	if b, _ := os.ReadFile(dest); string(b) != "the old one" || len(d.binned(t)) > 0 {
		t.Errorf("the old file: %q, in the bin: %q", b, d.binned(t))
	}

	s := d.Store.Settings()
	s.RecycleDays = 0
	if err := d.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"hardlink", "copy", "move"} {
		dest := filepath.Join(d.library, "films", mode, "film.mkv")
		write(t, filepath.Join(dest, "file"), nil) // a folder has the name: no file can take it
		src := filepath.Join(d.dir, mode+".mkv")
		touch(t, src)
		if err := d.transfer(video{path: src}, dest, mode, 0); err == nil {
			t.Errorf("%s: no error", mode)
		}
		if !fileExists(src) || fileExists(dest+partialExt) || !fileExists(filepath.Join(dest, "file")) {
			t.Errorf("%s: in the download %v, provisional file %v", mode, fileExists(src), fileExists(dest+partialExt))
		}
	}
}

// TestMoveToAnotherDisk: the video leaves the download once it is in the library,
// also when an interruption had left it in both.
func TestMoveToAnotherDisk(t *testing.T) {
	const other = "/dev/shm"
	probe, err := os.CreateTemp(other, "cinearr-test-*")
	if err != nil {
		t.Skip("no other disk")
	}
	_ = probe.Close()
	defer os.Remove(probe.Name())
	if os.Link(probe.Name(), filepath.Join(t.TempDir(), "link")) == nil {
		t.Skip("the same disk")
	}
	for _, finished := range []bool{false, true} {
		both(t, func(t *testing.T, d *checkedDownload, r Ref) {
			if d.dir, err = os.MkdirTemp(other, "cinearr-test-*"); err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(d.dir)
			s := d.Store.Settings()
			s.ImportMode = "move"
			if err := d.Store.SaveSettings(s); err != nil {
				t.Fatal(err)
			}
			src, dest := d.interrupted(r, finished)
			touchSize(t, src, 1<<20)
			if finished {
				touchSize(t, dest, 1<<20)
			}
			file, status, message := d.importNow(r)
			if file == nil || file.Path != dest || sizeOf(dest) != 1<<20 || fileExists(src) {
				t.Errorf("file %+v, status %q %q, still in the download: %v", file, status, message, fileExists(src))
			}
			if got := d.inLibrary(t); len(got) != 1 {
				t.Errorf("in the library: %v", got)
			}
		})
	}
}

// TestReplaceUnknownFile: a file of the same name that the library does not know
// goes to the recycle bin too.
func TestReplaceUnknownFile(t *testing.T) {
	withBin(t, func(t *testing.T, d *checkedDownload, r Ref, mode string, bin bool) {
		if !bin {
			return
		}
		_, dest := d.replacing(t, r, []byte("a file of the user"))
		d.Store.UpdateMovie(1, func(m *model.Movie) { m.File = nil })
		d.Store.UpdateSeries(2, func(s *model.Series) { s.Episode(1, 1).File = nil })
		if file, status, message := d.importNow(r); file == nil || sizeOf(dest) != 1<<20 {
			t.Errorf("file %+v, status %q %q", file, status, message)
		}
		if got := d.binned(t); len(got) != 1 || string(got[0]) != "a file of the user" {
			t.Errorf("in the recycle bin: %q", got)
		}
	})
}

// TestScanLeavesPartialFiles: the file being written is not a film of the library.
func TestScanLeavesPartialFiles(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "Film (2020)", "Film (2020).mkv"))
	touchSize(t, filepath.Join(dir, "Film (2020)", "Film (2020) [Bluray-1080p].mkv"+partialExt), 1<<20)
	if vs := libraryVideos(dir); len(vs) != 1 || filepath.Base(vs[0].path) != "Film (2020).mkv" {
		t.Errorf("%+v", vs)
	}
}
