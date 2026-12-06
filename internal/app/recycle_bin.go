package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/i18n"
	"cinearr/internal/quality"
)

// The Recycle bin tab of the settings: what the recycle bins of the films
// and series folders hold, and their emptying before RecycleDays. Only the
// day folders of the bins are read and emptied, without following links:
// nothing outside a ".cinearr-recycle" folder can be deleted from there.

// RecycleItem is an entry of a recycle bin: a file, with the subtitles
// that went to the bin with it.
type RecycleItem struct {
	// ID names the item for its deletion: the kind of folder, then the path
	// of its main file in the bin ("movies/2026-12-06/Inception (2010)/Inception.mkv").
	ID     string `json:"id"`
	Kind   string `json:"kind"`   // "movies" or "series"
	Name   string `json:"name"`   // name of the main file
	Folder string `json:"folder"` // its folder in the library ("" at the root)
	Day    string `json:"day"`    // day it went to the bin (YYYY-MM-DD)
	Size   int64  `json:"size"`   // with the files that went with it
	Others int    `json:"others"` // files that went with it (subtitles)
	bin    string
	files  []string
}

// RecycleBin is the content of the recycle bins.
type RecycleBin struct {
	Items []RecycleItem `json:"items"`
	Size  int64         `json:"size"`
	Days  int           `json:"days"` // RecycleDays (0: the bin is disabled)
	// after a deletion: the items deleted and the space freed
	Deleted int   `json:"deleted,omitempty"`
	Freed   int64 `json:"freed,omitempty"`
}

// recycleBins returns the recycle bins of the library folders, by kind:
// real folders only (a bin replaced by a link is ignored).
func (a *App) recycleBins() map[string]string {
	s := a.Store.Settings()
	out := map[string]string{}
	for kind, root := range map[string]string{"movies": s.LibraryPath, "series": s.SeriesPath} {
		if root == "" {
			continue
		}
		bin := filepath.Join(root, RecycleDir)
		if st, err := os.Lstat(bin); err == nil && st.IsDir() {
			out[kind] = bin
		}
	}
	return out
}

// recycleDays lists the day folders of a bin: real folders named after a
// date.
func recycleDays(bin string) []string {
	entries, err := os.ReadDir(bin)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if _, err := time.Parse("2006-01-02", e.Name()); err == nil && e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// RecycleBin lists the content of the recycle bins, the most recent first.
func (a *App) RecycleBin() RecycleBin {
	res := RecycleBin{Days: a.Store.Settings().RecycleDays, Items: []RecycleItem{}}
	for kind, bin := range a.recycleBins() {
		for _, day := range recycleDays(bin) {
			res.Items = append(res.Items, recycleItems(kind, bin, day)...)
		}
	}
	sort.Slice(res.Items, func(i, j int) bool {
		x, y := res.Items[i], res.Items[j]
		if x.Day != y.Day {
			return x.Day > y.Day
		}
		return strings.ToLower(x.Folder+"/"+x.Name) < strings.ToLower(y.Folder+"/"+y.Name)
	})
	for _, it := range res.Items {
		res.Size += it.Size
	}
	return res
}

// recycleItems lists the items of a day of a bin. A video and the files
// named after it in the same folder (its subtitles, moved with it) make
// one item; every other file is an item of its own.
func recycleItems(kind, bin, day string) []RecycleItem {
	dayDir := filepath.Join(bin, day)
	type file struct {
		path string
		size int64
	}
	byDir := map[string][]file{}
	_ = filepath.WalkDir(dayDir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		var size int64
		if info, err := e.Info(); err == nil {
			size = info.Size()
		}
		byDir[filepath.Dir(p)] = append(byDir[filepath.Dir(p)], file{p, size})
		return nil
	})
	var out []RecycleItem
	for dir, files := range byDir {
		folder, _ := filepath.Rel(dayDir, dir)
		if folder == "." {
			folder = ""
		}
		item := func(f file) RecycleItem {
			rel, _ := filepath.Rel(bin, f.path)
			return RecycleItem{ID: kind + "/" + filepath.ToSlash(rel), Kind: kind, Name: filepath.Base(f.path),
				Folder: filepath.ToSlash(folder), Day: day, Size: f.size, bin: bin, files: []string{f.path}}
		}
		videos := map[string]int{} // stem → index in out
		for _, f := range files {
			if name := filepath.Base(f.path); quality.IsMediaExtension(filepath.Ext(name)) {
				videos[strings.TrimSuffix(name, filepath.Ext(name))] = len(out)
				out = append(out, item(f))
			}
		}
		for _, f := range files {
			name := filepath.Base(f.path)
			if quality.IsMediaExtension(filepath.Ext(name)) {
				continue
			}
			owner, best := -1, 0
			for stem, i := range videos {
				if strings.HasPrefix(name, stem+".") && len(stem) > best {
					owner, best = i, len(stem)
				}
			}
			if owner < 0 {
				out = append(out, item(f))
				continue
			}
			out[owner].files = append(out[owner].files, f.path)
			out[owner].Size += f.size
			out[owner].Others++
		}
	}
	return out
}

// DeleteRecycled deletes for good the items ids of the recycle bins (ids
// no longer in a bin are ignored), or their whole content when all is set,
// and returns the bins as they are afterwards.
func (a *App) DeleteRecycled(ids []string, all bool) (RecycleBin, error) {
	before := a.RecycleBin()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var firstErr error
	failed, deleted := 0, 0
	var freed int64
	for _, it := range before.Items {
		if !all && !want[it.ID] {
			continue
		}
		ok := true
		for _, p := range it.files {
			if err := removeRecycled(it.bin, p); err != nil {
				a.Log.Printf("[recycle] %v", err)
				if firstErr == nil {
					firstErr = err
				}
				ok = false
				failed++
				continue
			}
			pruneRecycleDirs(it.bin, filepath.Dir(p))
		}
		if ok {
			deleted++
			freed += it.Size
		}
	}
	if all {
		// the empty folders left in the days
		for _, bin := range a.recycleBins() {
			for _, day := range recycleDays(bin) {
				pruneEmptyTree(filepath.Join(bin, day))
			}
		}
	}
	for _, bin := range a.recycleBins() {
		removeIfEmpty(bin)
	}
	if deleted > 0 {
		a.Log.Printf("[recycle] %d items deleted from the recycle bin (%s freed)", deleted, decision.HumanSize(freed))
	}
	res := a.RecycleBin()
	res.Deleted, res.Freed = deleted, freed
	if firstErr != nil {
		return res, i18n.Errorf("%d files could not be deleted: %w", failed, firstErr)
	}
	return res, nil
}

// removeRecycled deletes a file of a bin. The file must be inside a day
// folder of the bin, and the folders that lead to it real folders of the
// bin (not links to somewhere else); a link is deleted, never what it
// points to.
func removeRecycled(bin, p string) error {
	rel, err := filepath.Rel(bin, p)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		!strings.Contains(rel, string(filepath.Separator)) {
		return i18n.Errorf("%s is not in the recycle bin", p)
	}
	realBin, err1 := filepath.EvalSymlinks(bin)
	realDir, err2 := filepath.EvalSymlinks(filepath.Dir(p))
	if err1 != nil || err2 != nil || !within(realDir, realBin) || samePath(realDir, realBin) {
		return i18n.Errorf("%s is not in the recycle bin", p)
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// pruneRecycleDirs deletes dir and its parents once empty, up to the bin
// (the empty day folders go too).
func pruneRecycleDirs(bin, dir string) {
	for within(dir, bin) && !samePath(dir, bin) {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
			return
		}
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// pruneEmptyTree deletes the empty folders of dir, dir included; it does
// not follow links.
func pruneEmptyTree(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			pruneEmptyTree(filepath.Join(dir, e.Name()))
		}
	}
	removeIfEmpty(dir)
}
