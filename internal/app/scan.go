package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
	"cinearr/internal/safefile"
	"cinearr/internal/store"
)

// Library scan (Radarr's and Sonarr's "rescan", Jellyfin's "scan library"):
// the films and series folders are read at each launch and on demand, and what
// changes there while Cinearr runs (watch.go), so files added, moved or deleted
// by hand are taken into account. The films folder may hold one folder per film
// ("Title (Year)/…") or the videos directly; the series folder holds one folder
// per series.

// entries are the only films or series of a library folder that a scan reads, by the
// name of their folder in it, or of their file (pathKey): those that changed
// (watch.go). nil stands for all of them.
type entries map[string]bool

// hold reports whether the file p of the folder root is, or was, in one of them.
func (e entries) hold(root, p string) bool {
	if e == nil {
		return true
	}
	p, ok := rebase(p, root, root)
	rel, err := filepath.Rel(root, p)
	if !ok || err != nil {
		return false
	}
	name, _, inFolder := strings.Cut(pathKey(rel), string(filepath.Separator))
	if e[name] || inFolder {
		return e[name]
	}
	for changed := range e { // a subtitle of a film that has no folder
		if strings.HasPrefix(changed, strings.TrimSuffix(name, filepath.Ext(name))+".") {
			return true
		}
	}
	return false
}

// unplugged reports whether the library folder root is that of a disk that is not
// connected: it is there, empty, while the library has files in it. When it held
// something since Cinearr started, it is the user who emptied it.
func (a *App) unplugged(root string) bool {
	if !emptyFolder(root) || a.seenFull(root) {
		return false
	}
	files, _, _ := a.libraryFiles()
	return slices.ContainsFunc(files, func(p string) bool { return within(p, root) })
}

// seenFull reports whether the folder root is the one that held something since Cinearr
// started, and not another one that took its place.
func (a *App) seenFull(root string) bool {
	a.mu.Lock()
	seen := a.folders[root]
	a.mu.Unlock()
	fi, err := os.Stat(root)
	return seen != nil && err == nil && os.SameFile(seen, fi)
}

func emptyFolder(p string) bool {
	d, err := os.Open(p)
	if err != nil {
		return true
	}
	defer d.Close()
	_, err = d.Readdirnames(1)
	return errors.Is(err, io.EOF)
}

// ScanReport sums up the last scan.
type ScanReport struct {
	Running   bool      `json:"running"`
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished"`
	Added     []string  `json:"added"`     // films and series found in the folders
	Linked    int       `json:"linked"`    // files attached to an entry of the library
	Missing   []string  `json:"missing"`   // files of the library no longer on disk
	Unknown   []string  `json:"unknown"`   // videos that could not be identified
	Subtitles int       `json:"subtitles"` // subtitle files found next to the videos
	Errors    []string  `json:"errors"`
	Notes     []string  `json:"notes"` // library files that could not be read at startup
}

// LastScan returns the report of the running or last scan.
func (a *App) LastScan() ScanReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.scan
	r.Added, r.Missing, r.Unknown, r.Errors = clone(r.Added), clone(r.Missing), clone(r.Unknown), clone(r.Errors)
	return r
}

func clone(s []string) []string { return append([]string{}, s...) }

// StartScan runs a scan in the background unless one is running.
func (a *App) StartScan() bool {
	a.mu.Lock()
	if a.scan.Running {
		a.mu.Unlock()
		return false
	}
	a.scan = ScanReport{Running: true, Started: time.Now()}
	a.mu.Unlock()
	diag.Go("library scan", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		r := a.scanLibrary(ctx)
		r.Running, r.Started, r.Finished = false, a.LastScan().Started, time.Now()
		a.mu.Lock()
		a.scan = r
		a.mu.Unlock()
		if len(r.Added)+r.Linked+len(r.Missing) > 0 {
			a.record(model.HistoryEvent{Kind: "scan"}, "Library scan: %d added, %d files found, %d missing, %d not recognised",
				len(r.Added), r.Linked, len(r.Missing), len(r.Unknown))
		}
	})
	return true
}

// ReportRecovery records in the history a data file that could not be read (nil:
// it was).
func (a *App) ReportRecovery(rc *safefile.Recovery) {
	if rc == nil {
		return
	}
	a.Log.Printf("[store] %s could not be read: %s", rc.File, diag.RedactText(rc.Err))
	f, args := recoveryText(*rc)
	a.record(model.HistoryEvent{Kind: "warning"}, f, args...)
}

// recoveryText tells what became of a damaged data file, for the history and,
// for the library, the report of the scan that rebuilds it.
func recoveryText(rc safefile.Recovery) (string, []any) {
	library := rc.File == "library.json" || rc.File == "series.json"
	switch {
	case rc.Previous && rc.Aside != "":
		return "%s could not be read: its previous version is used (damaged file kept as %s)", []any{rc.File, rc.Aside}
	case rc.Previous:
		return "%s could not be read: its previous version is used", []any{rc.File}
	case library && rc.Aside != "":
		return "%s could not be read: %d entries recovered, the rest is rebuilt from the folders (damaged file kept as %s)", []any{rc.File, rc.Kept, rc.Aside}
	case library:
		return "%s could not be read: %d entries recovered, the rest is rebuilt from the folders", []any{rc.File, rc.Kept}
	case rc.File == "settings.json" && rc.Aside != "":
		return "%s could not be read: the setup wizard starts again (damaged file kept as %s)", []any{rc.File, rc.Aside}
	case rc.Aside != "":
		return "%s could not be read: %d entries recovered (damaged file kept as %s)", []any{rc.File, rc.Kept, rc.Aside}
	}
	return "%s could not be read", []any{rc.File}
}

// later is the store for what a scan finds: the files are not written for each film.
func (a *App) later() store.Later { return store.Later{Store: a.Store} }

func (a *App) scanHistory(id int, kind, format string, args ...any) {
	a.recordIn(a.later(), model.HistoryEvent{TmdbID: id, Kind: kind}, format, args...)
}

// scanned writes what the scan of a folder found.
func (a *App) scanned(r *ScanReport) {
	if err := a.Store.Flush(); err != nil {
		r.Errors = append(r.Errors, err.Error())
	}
}

func (a *App) scanLibrary(ctx context.Context) ScanReport {
	a.scanning.Lock()
	defer a.scanning.Unlock()
	var r ScanReport
	for _, rc := range a.Store.Recovered() {
		if rc.File == "library.json" || rc.File == "series.json" {
			f, args := recoveryText(rc)
			r.Notes = append(r.Notes, i18n.Tf(f, args...))
		}
	}
	st := a.Store.Settings()
	if st.LibraryPath != "" {
		a.scanFilms(ctx, st.LibraryPath, nil, &r)
	}
	if st.SeriesPath != "" {
		a.scanSeries(ctx, st.SeriesPath, nil, &r)
	}
	sort.Strings(r.Unknown)
	return r
}

// samePath compares paths (without case on Windows and macOS).
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "linux" {
		return a == b
	}
	return strings.EqualFold(a, b)
}

func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS != "linux" {
		p = strings.ToLower(p)
	}
	return p
}

// reachable reports whether a missing file can really be considered gone:
// its folder exists, or the library root exists and holds it. A file on a
// disk that is not plugged in is left alone.
func reachable(file, root string) bool {
	if _, err := os.Stat(filepath.Dir(file)); err == nil {
		return true
	}
	if root == "" {
		return false
	}
	if _, err := os.Stat(root); err != nil {
		return false
	}
	_, ok := rebase(file, root, root)
	return ok
}

// Folders never read by the scan: recycle bins, system folders and the
// thumbnails of NAS (Radarr's DiskScanService rules plus those of Windows,
// Synology and QNAP). Hidden folders and "$..." folders are left out too.
var systemDirs = map[string]bool{
	"@eadir": true, "@recycle": true, "#recycle": true, "#snapshot": true, "@__thumb": true,
	"plex versions": true, "recycler": true, "recycled": true, "system volume information": true,
	"lost+found": true, "msdownld.tmp": true,
}

// Bonus folders inside a film or series folder (Radarr's extras rules).
var extrasDirs = map[string]bool{
	"extras": true, "extrafanart": true, "behind the scenes": true, "deleted scenes": true,
	"featurettes": true, "interviews": true, "other": true, "scenes": true, "sample": true,
	"samples": true, "shorts": true, "trailers": true,
}

// Bonus videos named the Plex way ("Film-trailer.mkv").
var extrasFile = regexp.MustCompile(`(?i)-(trailer|other|behindthescenes|deleted|featurette|interview|scene|short)\.[^.]+$`)

// skipDir reports whether the scan leaves a folder out; extras folders only
// count inside a film or series folder.
func skipDir(name string, inside bool) bool {
	n := strings.ToLower(name)
	if hidden(n) || systemDirs[n] {
		return true
	}
	// Windows system folders ($RECYCLE.BIN, $WINDOWS.~BT…), not a film
	// such as "$9.99 (2008)"
	if strings.HasPrefix(n, "$") && !strings.Contains(n, " ") {
		return true
	}
	return inside && extrasDirs[n]
}

// hidden reports a hidden file or folder (".name"), but not a title that
// starts with an ellipsis ("...And Justice for All (1979)").
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "..")
}

// libraryVideos lists the videos of a folder, samples, bonus videos,
// partial copies and system folders left out.
func libraryVideos(dir string) []video {
	var out []video
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && skipDir(d.Name(), true) {
				return filepath.SkipDir
			}
			return nil
		}
		base := strings.ToLower(d.Name())
		if hidden(base) || strings.HasSuffix(base, partialExt) || extrasFile.MatchString(base) ||
			!quality.IsMediaExtension(filepath.Ext(base)) {
			return nil
		}
		fi, err := d.Info()
		if err != nil || (strings.Contains(base, "sample") && fi.Size() < 400<<20) {
			return nil
		}
		out = append(out, video{path: p, size: fi.Size()})
		return nil
	})
	return out
}

// fileFor describes a video found in the library folders.
func fileFor(v video) *model.MovieFile {
	name := filepath.Base(v.path)
	q := parser.ParseQuality(name).Quality
	f := &model.MovieFile{Path: v.path, Size: v.size, QualityID: q.ID, QualityName: q.Name, ReleaseTitle: parser.RemoveFileExtension(name),
		ReleaseGroup: parser.ParseReleaseGroup(name), Imported: time.Now()}
	if m := parser.ParseMovieTitle(name, false); m != nil {
		f.Languages = m.Languages
	}
	readTracks(f)
	readHDR(f)
	return f
}

// sideSubtitles lists the subtitles next to a video (those saved by
// Cinearr and those added by hand, "<video>[.lang][.hi|.forced].srt", and
// those of a "Subs" folder when the folder holds this video only), merged
// with the known ones. A language the name does not give is read from the
// text.
func sideSubtitles(videoPath string, known []model.SubtitleFile) ([]model.SubtitleFile, int) {
	var out []model.SubtitleFile
	seen := map[string]bool{}
	for _, s := range known {
		if _, err := os.Stat(s.Path); err == nil {
			out = append(out, s)
			seen[pathKey(s.Path)] = true
		}
	}
	dir := filepath.Dir(videoPath)
	base := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out, 0
	}
	added := 0
	add := func(p, name string) {
		if seen[pathKey(p)] {
			return
		}
		seen[pathKey(p)] = true
		lang, hi, forced := subtitleFileLanguage(name, func() []byte { return readSmall(p) })
		out = append(out, model.SubtitleFile{Path: p, Language: lang, Provider: "manual", HI: hi, Forced: forced})
		added++
	}
	alone := -1 // the folder holds this video only (checked when needed)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			if !subsFolders[strings.ToLower(name)] {
				continue
			}
			if alone < 0 {
				alone = map[bool]int{true: 1, false: 0}[onlyVideo(videoPath)]
			}
			if alone == 0 {
				continue
			}
			files, _ := os.ReadDir(filepath.Join(dir, name))
			for _, f := range files {
				if !f.IsDir() && subtitleExts[strings.ToLower(filepath.Ext(f.Name()))] {
					add(filepath.Join(dir, name, f.Name()), f.Name())
				}
			}
			continue
		}
		if len(name) <= len(base) || !strings.EqualFold(name[:len(base)], base) || name[len(base)] != '.' ||
			!subtitleExts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		add(filepath.Join(dir, name), name[len(base):])
	}
	return out, added
}
