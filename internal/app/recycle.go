package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"cinearr/internal/model"
)

// Recycle bin (Radarr's and Sonarr's "Recycling Bin"): the files Cinearr
// deletes from the library (removal with the files, replacement by a
// better release) are moved to a hidden folder at the root of the films
// or series folder, one subfolder per day, and erased after
// RecycleDays days. The move stays on the same disk, so it is instant,
// and the library scan does not read hidden folders.

// RecycleDir is the name of the recycle bin in a library folder.
const RecycleDir = ".cinearr-recycle"

// recycle moves files that belong together (a video, then its subtitles) to
// the recycle bin of their library folder, or deletes them when the bin is
// disabled (0 days) or out of reach.
func (a *App) recycle(paths ...string) {
	paths = slices.DeleteFunc(paths, func(p string) bool { _, err := os.Lstat(p); return p == "" || err != nil })
	bin := a.binFor(paths...)
	for _, p := range paths {
		done := a.mine(p)
		if a.toBin(p, bin) == "" {
			_ = os.Remove(p)
		}
		done()
	}
}

// binPlace is where files of the library go together in its recycle bin.
type binPlace struct {
	root   string // the library folder
	folder string // in its bin: that of the day
}

// binFor chooses the place of files that go to the recycle bin together: the
// folder of the day, or a numbered one in it (".2", ".3"…) when one of their
// names is already taken there. Their names never change: this is how they are
// restored. The place is empty when the bin is disabled, or when the first file
// is in no library folder.
func (a *App) binFor(paths ...string) (place binPlace) {
	s := a.Store.Settings()
	if s.RecycleDays <= 0 || len(paths) == 0 {
		return place
	}
	for _, r := range []string{s.LibraryPath, s.SeriesPath} {
		if r != "" && within(paths[0], r) && !samePath(paths[0], r) {
			place.root = r
		}
	}
	if place.root == "" {
		return place
	}
	day := filepath.Join(place.root, RecycleDir, time.Now().Format("2006-01-02"))
	for n := 1; ; n++ {
		place.folder = day
		if n > 1 {
			place.folder = filepath.Join(day, "."+strconv.Itoa(n))
		}
		if !slices.ContainsFunc(paths, func(p string) bool {
			to, err := place.of(p)
			return err == nil && exists(to)
		}) {
			return place
		}
	}
}

// of is the place of the file p.
func (b binPlace) of(p string) (string, error) {
	rel, err := filepath.Rel(b.root, p)
	if err == nil && !filepath.IsLocal(rel) {
		err = fs.ErrInvalid
	}
	return filepath.Join(b.folder, rel), err
}

// toBin moves the file p to its place in the recycle bin and returns this place.
// It is "" when p stays where it is, to be deleted: the bin is disabled (0 days)
// or out of reach.
func (a *App) toBin(p string, bin binPlace) string {
	if bin.folder == "" {
		return ""
	}
	dest, err := bin.of(p)
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(dest), 0o755); err == nil {
			if err = os.Rename(p, dest); err == nil {
				return dest
			}
		}
	}
	a.Log.Printf("[recycle] %s could not be moved to the recycle bin (%v): deleted", p, err)
	return ""
}

// exists reports a file, a folder or a link.
func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// cleanRecycle erases the days of the recycle bins older than
// RecycleDays (all of them when the bin is disabled).
func (a *App) cleanRecycle() {
	s := a.Store.Settings()
	limit := time.Now().AddDate(0, 0, -s.RecycleDays)
	for _, r := range []string{s.LibraryPath, s.SeriesPath} {
		if r == "" {
			continue
		}
		bin := filepath.Join(r, RecycleDir)
		entries, err := os.ReadDir(bin)
		if err != nil {
			continue
		}
		for _, e := range entries {
			day, err := time.ParseInLocation("2006-01-02", e.Name(), time.Local)
			if err != nil || !e.IsDir() || (s.RecycleDays > 0 && day.AddDate(0, 0, 1).After(limit)) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(bin, e.Name())); err != nil {
				a.Log.Printf("[recycle] %v", err)
			}
		}
		removeIfEmpty(bin)
	}
}

// removeFile sends a video and its subtitles to the recycle bin, and
// deletes its folder once empty.
func (a *App) removeFile(f *model.MovieFile, subs []model.SubtitleFile) {
	if f == nil {
		return
	}
	paths := []string{f.Path}
	for _, s := range subs {
		paths = append(paths, s.Path)
	}
	a.recycle(paths...)
	removeIfEmpty(filepath.Dir(f.Path))
}
