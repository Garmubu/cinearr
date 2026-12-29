//go:build unix

package app

import (
	"os"
	"path/filepath"
	"testing"

	"cinearr/internal/model"
	"cinearr/internal/rartest"
)

// without takes the rights of a file or of a folder away, until the function returned is
// called or the test ends.
func without(t *testing.T, p string, mode os.FileMode) (again func()) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	again = func() { _ = os.Chmod(p, fi.Mode().Perm()) }
	t.Cleanup(again)
	return again
}

// TestImportDenied: an import that has no right to write in the library or to read the
// download says which folder or which file is to blame, and is done once the right is given.
func TestImportDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an administrator has every right")
	}
	write := func(p string) string {
		return "Cinearr cannot write in the folder " + p + ". Check your rights on this folder."
	}
	readFolder := func(p string) string {
		return "Cinearr cannot read the folder " + p + ". Check your rights on this folder."
	}
	readFile := func(p string) string {
		return "Cinearr cannot read the file " + p + ". Check your rights on this file."
	}
	for name, c := range map[string]struct {
		// deny takes a right away, and returns the message expected
		deny func(t *testing.T, src, dest, root string) (again func(), want string)
	}{
		"library": {func(t *testing.T, _, _, root string) (func(), string) {
			return without(t, root, 0o555), write(root)
		}},
		"folder of the title": {func(t *testing.T, _, dest, _ string) (func(), string) {
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				t.Fatal(err)
			}
			return without(t, filepath.Dir(dest), 0o555), write(filepath.Dir(dest))
		}},
		"downloaded file": {func(t *testing.T, src, _, _ string) (func(), string) {
			return without(t, src, 0), readFile(src)
		}},
		"folder of the download": {func(t *testing.T, src, _, _ string) (func(), string) {
			return without(t, filepath.Dir(src), 0o311), readFolder(filepath.Dir(src))
		}},
		"folder of the downloads": {func(t *testing.T, src, _, _ string) (func(), string) {
			p := filepath.Dir(filepath.Dir(src))
			return without(t, p, 0), readFolder(p)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []string{"hardlink", "copy", "move"} {
				t.Run(mode, func(t *testing.T) {
					both(t, func(t *testing.T, d *checkedDownload, r Ref) {
						s := d.Store.Settings()
						s.ImportMode = mode
						if err := d.Store.SaveSettings(s); err != nil {
							t.Fatal(err)
						}
						src, dest := filepath.Join(d.dir, "Serie.S01E01.mkv"), d.destination(r)
						touchSize(t, src, 1<<20)
						root := s.LibraryPath
						if r.isSeries() {
							root = s.SeriesPath
						}
						if err := os.MkdirAll(root, 0o755); err != nil {
							t.Fatal(err)
						}
						again, want := c.deny(t, src, dest, root)
						d.refusedAccess(t, r, want)
						again()
						if file, status, message := d.importNow(r); file == nil || status != model.StatusAvailable || message != "" {
							t.Errorf("once the right is given: %+v, %q, %q", file, status, message)
						}
					})
				})
			}
		})
	}
}

// TestImportDeniedArchive: the same for a volume of an archive that cannot be read.
func TestImportDeniedArchive(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an administrator has every right")
	}
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		volumes := d.packed(t, rartest.Archive{Volume: 3000}, "grp", rartest.File{Name: "Serie.S01E01.mkv", Data: aVideo(2, 5000)})
		again := without(t, volumes[1], 0)
		d.refusedAccess(t, r, "Cinearr cannot read the file "+volumes[1]+". Check your rights on this file.")
		again()
		if file, status, message := d.importNow(r); file == nil || status != model.StatusAvailable {
			t.Errorf("once the right is given: %+v, %q, %q", file, status, message)
		}
	})
}

// TestImportDeniedEpisode: when the other episodes of a release are imported, the one that
// could not be says why.
func TestImportDeniedEpisode(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an administrator has every right")
	}
	d := newCheckedDownload(t)
	touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 1<<20)
	touchSize(t, filepath.Join(d.dir, "Serie.S02E01.mkv"), 1<<20)
	d.Store.UpdateSeries(2, func(s *model.Series) {
		for n := 2; n <= 3; n++ {
			s.Seasons = append(s.Seasons, model.Season{Number: n, Episodes: []model.Episode{{Season: n, Number: 1, Title: "One", Status: model.StatusImporting, DownloadHash: checkedHash}}})
			s.Downloads[0].Episodes = append(s.Downloads[0].Episodes, model.EpisodeKey{Season: n, Episode: 1})
		}
	})
	folder := filepath.Join(d.library, "series", "Serie (2020)", "Season 02")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	without(t, folder, 0o555)
	if _, status, message := d.importNow(EpisodeRef(2, 1, 1)); status != model.StatusAvailable || message != "" {
		t.Errorf("first episode: %q, %q", status, message)
	}
	s, _ := d.Store.Series(2)
	for n, want := range map[int]string{
		2: "Import failed: Cinearr cannot write in the folder " + folder + ". Check your rights on this folder.",
		3: "Not found in the download",
	} {
		if e := s.Episode(n, 1); e.Status != model.StatusFailed || e.StatusMessage != want {
			t.Errorf("season %d: %q, %q", n, e.Status, e.StatusMessage)
		}
	}
}
