package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/i18n"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
)

// The Recycle bin tab of the settings: what the recycle bins of the films
// and series folders hold, their emptying before RecycleDays, and the return of
// their files to the library (recycle_restore.go). Only the day folders of the
// bins are read and emptied, without following links: nothing outside a
// ".cinearr-recycle" folder can be deleted from there.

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
	files  []binned // the main one first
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

// binned is a file of a recycle bin.
type binned struct {
	path string // in the bin
	rel  string // its place in the library folder, under its own name
	size int64
}

// copyFolder is a numbered folder of a day: see binFor.
var copyFolder = regexp.MustCompile(`^\.\d+$`)

// recycleItems lists the items of a day of a bin. A video and the files that
// went there with it (its subtitles: named after it in the same folder, or in a
// "Subs" folder beside it) make one item; every other file is an item of its own.
func recycleItems(kind, bin, day string) []RecycleItem {
	dayDir := filepath.Join(bin, day)
	var dirs []string
	byDir := map[string][]binned{}
	_ = filepath.WalkDir(dayDir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		f := binned{path: p}
		if info, err := e.Info(); err == nil {
			f.size = info.Size()
		}
		dir := filepath.Dir(p)
		if byDir[dir] == nil {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], f)
		return nil
	})
	var out []RecycleItem
	videos := map[string][]int{} // of a folder of the bin → their indexes in out
	add := func(dir, name string, f binned) int {
		folder, _ := filepath.Rel(dayDir, dir)
		if first, rest, _ := strings.Cut(folder, string(filepath.Separator)); copyFolder.MatchString(first) {
			folder = rest
		}
		if folder == "." {
			folder = ""
		}
		id, _ := filepath.Rel(bin, f.path)
		f.rel = filepath.Join(folder, name)
		out = append(out, RecycleItem{ID: kind + "/" + filepath.ToSlash(id), Kind: kind, Name: name,
			Folder: filepath.ToSlash(folder), Day: day, Size: f.size, bin: bin, files: []binned{f}})
		return len(out) - 1
	}
	for _, dir := range dirs {
		names := map[string]bool{}
		for _, f := range byDir[dir] {
			names[filepath.Base(f.path)] = true
		}
		for _, f := range byDir[dir] {
			if name := filepath.Base(f.path); quality.IsMediaExtension(filepath.Ext(name)) {
				videos[dir] = append(videos[dir], add(dir, ownName(kind, dir != dayDir, name, names), f))
			}
		}
	}
	for _, dir := range dirs {
		for _, f := range byDir[dir] {
			name := filepath.Base(f.path)
			if quality.IsMediaExtension(filepath.Ext(name)) {
				continue
			}
			owner, own, best := -1, name, 0
			for _, i := range videos[dir] {
				if as, n := namedAfter(name, out[i]); n > best {
					owner, own, best = i, as, n
				}
			}
			if above := videos[filepath.Dir(dir)]; len(above) == 1 && subsFolders[strings.ToLower(filepath.Base(dir))] {
				owner, own = above[0], filepath.Join(filepath.Base(dir), name)
			}
			if owner < 0 {
				add(dir, name, f)
				continue
			}
			it := &out[owner]
			f.rel = filepath.Join(filepath.Dir(it.files[0].rel), own)
			it.files = append(it.files, f)
			it.Size += f.size
			it.Others++
		}
	}
	return out
}

// Until version 0.9.1_3, a file whose name was already taken in the folder of the
// day had a number added to it: "Film (2020) (2).mkv", "Film (2020).fr (2).srt".
var numberedName = regexp.MustCompile(`^(.+) \((\d+)\)$`)

// ownName is the name that the video name of a bin had in the library. A number at
// its end was added only when the name without it is there too (names, those of the
// same folder), and stands for the same film or episode: a title may end with one.
func ownName(kind string, inFolder bool, name string, names map[string]bool) string {
	ext := filepath.Ext(name)
	m := numberedName.FindStringSubmatch(strings.TrimSuffix(name, ext))
	if m == nil || !names[m[1]+ext] {
		return name
	}
	same := inFolder || strings.ContainsAny(m[1][len(m[1])-1:], ")]}") // a folder holds one film
	if kind == "series" {
		x, y := parser.ParseEpisodeTitle(name), parser.ParseEpisodeTitle(m[1]+ext)
		same = x != nil && y != nil && x.Season == y.Season && len(x.Episodes) > 0 && slices.Equal(x.Episodes, y.Episodes)
	}
	if !same {
		return name
	}
	return m[1] + ext
}

// namedAfter gives the name in the library of the file name, when it is named after
// the video of it in the same folder of the bin, and how much of it is; "" and 0 when
// it is not.
func namedAfter(name string, it RecycleItem) (string, int) {
	stem := func(s string) string { return strings.TrimSuffix(s, filepath.Ext(s)) }
	video, own := stem(filepath.Base(it.files[0].path)), stem(it.Name)
	// the number was put at the end of the name of each file
	v, s := numberedName.FindStringSubmatch(video), numberedName.FindStringSubmatch(stem(name))
	if v != nil && s != nil && v[2] == s[2] && strings.HasPrefix(s[1], v[1]+".") {
		return own + strings.TrimPrefix(s[1], v[1]) + filepath.Ext(name), len(video)
	}
	if rest, ok := strings.CutPrefix(name, video+"."); ok {
		return own + "." + rest, len(video)
	}
	return "", 0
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
		for _, f := range it.files {
			if err := removeRecycled(it.bin, f.path); err != nil {
				a.Log.Printf("[recycle] %v", err)
				if firstErr == nil {
					firstErr = err
				}
				ok = false
				failed++
				continue
			}
			pruneRecycleDirs(it.bin, filepath.Dir(f.path))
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
	if err := inBin(bin, p); err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// inBin checks that the file p is in a day folder of the bin, reached without a link.
func inBin(bin, p string) error {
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
