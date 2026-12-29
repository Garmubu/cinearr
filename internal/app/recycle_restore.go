package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
	"cinearr/internal/watch"
)

// Return of the files of the recycle bins to the library. A film or an episode
// goes back to its place, with the subtitles that left with it, and into the
// library when it is no longer there. When the library has another file for it, the
// two change places, once the user has said so: the current one goes to the bin
// first, and comes back when the other cannot take its place. Stopped in between,
// Cinearr leaves both in the bin, where the user sees them.

// RestoreResult is the answer to a restoration. When it holds Conflicts or Same,
// nothing was moved: the user is to choose.
type RestoreResult struct {
	RecycleBin
	Restored int              `json:"restored"`
	Failed   []RestoreFailure `json:"failed,omitempty"`
	// Conflicts are the titles that have a file in the library.
	Conflicts []RestoreConflict `json:"conflicts,omitempty"`
	// Same are the titles of which several versions were asked for.
	Same []RestoreChoice `json:"same,omitempty"`
}

// RestoreFailure is a title that stays in the bin, with the reason.
type RestoreFailure struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// RestoreVersion is a file of a film or an episode.
type RestoreVersion struct {
	ID      string `json:"id,omitempty"` // of an item of the bin
	Day     string `json:"day,omitempty"`
	Quality string `json:"quality"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
}

// RestoreConflict is a title whose two versions would change places.
type RestoreConflict struct {
	Title   string           `json:"title"`
	Binned  RestoreVersion   `json:"binned"`
	Current []RestoreVersion `json:"current"`
	Left    string           `json:"left,omitempty"` // episodes that the current file holds too: they lose it
}

// RestoreChoice is a title of which one version is to be chosen.
type RestoreChoice struct {
	Title    string           `json:"title"`
	Versions []RestoreVersion `json:"versions"`
}

// restoring is an item of a bin and what its return means for the library.
type restoring struct {
	item     RecycleItem
	root     string // its library folder
	title    string
	film     *model.Movie // not in the library when added is zero
	series   *model.Series
	episodes []model.EpisodeKey
	current  []current // the files whose place it takes
	left     []model.EpisodeKey
	err      error
}

// current is a file of the library, with its subtitles.
type current struct {
	file model.MovieFile
	subs []model.SubtitleFile
}

// RestoreRecycled puts back in the library the items ids of the recycle bins. Those
// whose title has a file there are only restored when they are in replace: else the
// answer lists them and nothing is done.
func (a *App) RestoreRecycled(ctx context.Context, ids, replace []string) (RestoreResult, error) {
	for wait := time.Now().Add(a.seconds(10)); !a.scanning.TryLock(); time.Sleep(a.seconds(1) / 10) {
		if time.Now().After(wait) {
			return RestoreResult{}, i18n.New("the library is being updated: try again in a moment")
		}
	}
	defer a.scanning.Unlock()
	res := RestoreResult{RecycleBin: a.RecycleBin()}
	var list []*restoring
	for _, it := range res.Items {
		if slices.Contains(ids, it.ID) {
			list = append(list, a.planRestore(ctx, it))
		}
	}
	if len(list) == 0 {
		return res, i18n.New("nothing selected")
	}
	if res.Same = sameTitles(list); len(res.Same) > 0 {
		return res, nil
	}
	for _, r := range list {
		if r.err == nil && len(r.current) > 0 && !slices.Contains(replace, r.item.ID) {
			res.Conflicts = append(res.Conflicts, r.conflict())
		}
	}
	if len(res.Conflicts) > 0 {
		return res, nil
	}
	for _, r := range list {
		if r.err == nil {
			r.err = a.restore(r)
		}
		if r.err != nil {
			a.Log.Printf("[recycle] %s not restored: %v", r.item.Name, r.err)
			res.Failed = append(res.Failed, RestoreFailure{r.title, once(r.err)})
			continue
		}
		res.Restored++
	}
	res.RecycleBin = a.RecycleBin()
	return res, nil
}

// once is what the user reads of an error for something that is not tried again.
func once(err error) string {
	var d *denied
	if errors.As(err, &d) {
		return d.once
	}
	return err.Error()
}

func (r *restoring) version() RestoreVersion {
	return RestoreVersion{ID: r.item.ID, Day: r.item.Day, Quality: parser.ParseQuality(r.item.Name).Quality.Name, Name: r.item.Name, Size: r.item.files[0].size}
}

func (r *restoring) conflict() RestoreConflict {
	c := RestoreConflict{Title: r.title, Binned: r.version()}
	for _, x := range r.current {
		c.Current = append(c.Current, RestoreVersion{Quality: x.file.QualityName, Name: filepath.Base(x.file.Path), Size: x.file.Size})
	}
	if len(r.left) > 0 {
		c.Left = episodeLabel(r.left)
	}
	return c
}

// sameTitles groups the items of the same film, or of the same episode.
func sameTitles(list []*restoring) []RestoreChoice {
	var out []RestoreChoice
	grouped := map[*restoring]bool{}
	for i, r := range list {
		if grouped[r] || r.err != nil {
			continue
		}
		group := []*restoring{r}
		for _, x := range list[i+1:] {
			if !grouped[x] && x.err == nil && slices.ContainsFunc(group, x.sameAs) {
				group = append(group, x)
				grouped[x] = true
			}
		}
		if len(group) == 1 {
			continue
		}
		c := RestoreChoice{Title: r.title}
		for _, x := range group {
			c.Versions = append(c.Versions, x.version())
		}
		out = append(out, c)
	}
	return out
}

func (r *restoring) sameAs(x *restoring) bool {
	switch {
	case r.film != nil && x.film != nil:
		return r.film.TmdbID == x.film.TmdbID
	case r.series != nil && x.series != nil && r.series.TmdbID == x.series.TmdbID:
		return slices.ContainsFunc(r.episodes, func(k model.EpisodeKey) bool { return slices.Contains(x.episodes, k) })
	}
	return false
}

// planRestore finds the film or the episodes of an item, in the library or on TMDB
// as the scan does, and the files it takes the place of. Nothing is changed.
func (a *App) planRestore(ctx context.Context, it RecycleItem) *restoring {
	r := &restoring{item: it, root: filepath.Dir(it.bin), title: it.Name}
	if !quality.IsMediaExtension(filepath.Ext(it.Name)) {
		return r // a subtitle alone: the watch of the folders and the pages find it there
	}
	if it.Kind == "series" {
		r.err = a.planEpisodes(ctx, r)
	} else {
		r.err = a.planFilm(ctx, r)
	}
	return r
}

// topFolder is the folder of a film or of a series in its library folder, as the
// scan reads them: "" for a file that is not in one.
func topFolder(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	if first, _, ok := strings.Cut(rel, string(filepath.Separator)); ok {
		return pathKey(first)
	}
	return ""
}

func (a *App) planFilm(ctx context.Context, r *restoring) error {
	place := filepath.Join(r.root, r.item.files[0].rel)
	title, year, imdb, tmdbID := videoName(place, r.root)
	movies := a.Store.Movies()
	if folder := topFolder(r.root, place); folder != "" {
		if i := slices.IndexFunc(movies, func(m model.Movie) bool { return m.File != nil && topFolder(r.root, m.File.Path) == folder }); i >= 0 {
			r.film = &movies[i]
		}
	}
	if r.film == nil && tmdbID == 0 {
		r.film = matchMovie(movies, title, year)
	}
	if r.film == nil {
		id, err := a.identifyMovie(ctx, title, year, imdb, tmdbID)
		if err != nil {
			return err
		}
		if id == 0 {
			return i18n.New("this film could not be identified")
		}
		m, ok := a.Store.Movie(id)
		if !ok {
			d, err := a.TMDB().Movie(ctx, id)
			if err != nil {
				return err
			}
			m = movieFromDetails(d)
		}
		r.film = &m
	}
	r.title = fmt.Sprintf("%s (%d)", r.film.Title, r.film.Year)
	if r.film.Status == model.StatusImporting {
		return i18n.New("a new version is being imported: try again once it is finished")
	}
	if f := r.film.File; f != nil && fileExists(f.Path) {
		r.current = []current{{*f, r.film.Subtitles}}
	}
	return nil
}

func (a *App) planEpisodes(ctx context.Context, r *restoring) error {
	place := filepath.Join(r.root, r.item.files[0].rel)
	folder := topFolder(r.root, place)
	if folder == "" {
		return i18n.New("this series could not be identified")
	}
	all := a.Store.AllSeries()
	for i := range all {
		for e := range all[i].AllEpisodes() {
			if e.File != nil && topFolder(r.root, e.File.Path) == folder {
				r.series = &all[i]
			}
		}
	}
	if r.series == nil {
		top, _, _ := strings.Cut(r.item.files[0].rel, string(filepath.Separator))
		title, year, imdb, _ := movieName(top)
		id := matchSeries(all, title, year)
		if id == 0 {
			var err error
			if id, err = a.identifySeries(ctx, title, year, imdb); err != nil {
				return err
			}
		}
		if id == 0 {
			return i18n.New("this series could not be identified")
		}
		s, ok := a.Store.Series(id)
		if !ok {
			var err error
			if s, err = a.newSeries(ctx, id); err != nil {
				return err
			}
		}
		r.series = &s
	}
	if pe := decision.ReadEpisode(r.item.Name, *r.series, model.EpisodeKey{}); pe != nil {
		for _, n := range pe.Episodes {
			if r.series.Episode(pe.Season, n) != nil {
				r.episodes = append(r.episodes, model.EpisodeKey{Season: pe.Season, Episode: n})
			}
		}
	}
	if len(r.episodes) == 0 {
		return i18n.New("the name of the file gives no episode of the series")
	}
	r.title = r.series.Title + " " + episodeLabel(r.episodes)
	files := map[string]bool{}
	for _, k := range r.episodes {
		e := r.series.Episode(k.Season, k.Episode)
		if e.Status == model.StatusImporting {
			return i18n.New("a new version is being imported: try again once it is finished")
		}
		if e.File != nil && !files[e.File.Path] && fileExists(e.File.Path) {
			files[e.File.Path] = true
			r.current = append(r.current, current{*e.File, e.Subtitles})
		}
	}
	for e := range r.series.AllEpisodes() {
		k := model.EpisodeKey{Season: e.Season, Episode: e.Number}
		if e.File != nil && files[e.File.Path] && !slices.Contains(r.episodes, k) {
			r.left = append(r.left, k)
		}
	}
	return nil
}

// moves are files that changed places, to put back when one of them cannot.
type moves [][2]string

func (m *moves) move(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return deniedWrite(filepath.Dir(to), err)
	}
	if err := os.Rename(from, to); err != nil {
		return deniedMove(from, to, err)
	}
	*m = append(*m, [2]string{from, to})
	return nil
}

func (a *App) undo(m moves) {
	for _, x := range slices.Backward(m) {
		if err := os.Rename(x[1], x[0]); err != nil {
			a.Log.Printf("[recycle] %s stays at %s: %v", x[0], x[1], err)
		}
	}
}

// deniedMove explains why the file from could not go to another folder of the disk.
func deniedMove(from, to string, err error) error {
	switch {
	case watch.Held(from), watch.InUse(err):
		return inUse(from, err)
	case !errors.Is(err, fs.ErrPermission):
		return err
	}
	// one of the two folders: that of from when a file can be written in the other
	at := filepath.Dir(to)
	if f, e := os.CreateTemp(at, partialExt); e == nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		at = filepath.Dir(from)
	}
	return deniedWrite(at, err)
}

// inLibrary checks that the file p is to be in the library folder root, in folders
// that are no links to somewhere else.
func inLibrary(root, p string) error {
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return i18n.Errorf("%s is not in the library folder", p)
	}
	dir := filepath.Dir(p)
	for !exists(dir) {
		dir = filepath.Dir(dir)
	}
	rel, _ = filepath.Rel(root, dir)
	realRoot, err1 := filepath.EvalSymlinks(root)
	realDir, err2 := filepath.EvalSymlinks(dir)
	if err1 != nil || err2 != nil || !samePath(realDir, filepath.Join(realRoot, rel)) {
		return i18n.Errorf("%s is not in the library folder", p)
	}
	return nil
}

// restore moves the files of r, then changes the library.
func (a *App) restore(r *restoring) error {
	files := r.item.files
	to := func(f binned) string { return filepath.Join(r.root, f.rel) }
	dest := to(files[0])
	leaving := []string{} // the videos of the library, then their subtitles
	for _, c := range r.current {
		leaving = append(leaving, c.file.Path)
	}
	for _, f := range files {
		if err := errors.Join(inBin(r.item.bin, f.path), inLibrary(r.root, to(f))); err != nil {
			return err
		}
		if fi, err := os.Lstat(f.path); err != nil || !fi.Mode().IsRegular() {
			return i18n.Errorf("%s is not in the recycle bin", f.path)
		}
	}
	if exists(dest) && !slices.ContainsFunc(leaving, func(p string) bool { return samePath(p, dest) }) {
		return i18n.Errorf("another file has its name in the library: %s", dest)
	}
	if r.film != nil || r.series != nil {
		defer a.mine(dest)()
	}
	for _, p := range leaving {
		defer a.mine(p)()
	}
	ownSubtitles := len(files) > 1
	if ownSubtitles { // else those of the current version stay, as when a better release takes its place
		for _, c := range r.current {
			for _, s := range c.subs {
				if exists(s.Path) {
					defer a.mine(s.Path)()
					leaving = append(leaving, s.Path)
				}
			}
		}
	}
	if err := a.swap(files[0].path, dest, leaving, len(r.current)); err != nil {
		return err
	}
	for _, f := range files[1:] {
		if exists(to(f)) {
			a.Log.Printf("[recycle] %s stays in the bin: there is another one", f.path)
		} else if err := (&moves{}).move(f.path, to(f)); err != nil {
			a.Log.Printf("[recycle] %v", err)
		}
	}
	var known []model.SubtitleFile
	if !ownSubtitles {
		for _, c := range r.current {
			known = append(known, carried(c, dest)...)
		}
	}
	for _, f := range files {
		pruneRecycleDirs(r.item.bin, filepath.Dir(f.path))
	}
	removeIfEmpty(r.item.bin)
	for _, p := range leaving {
		pruneRecycleDirs(r.root, filepath.Dir(p))
	}
	a.restored(r, dest, files[0].size, known)
	return nil
}

// swap puts the video from of a bin at dest, in place of the files leaving of the
// library: videos of them, then subtitles. They go to the bin first, and come back
// when from cannot take their place. Without a bin, they are only deleted once it is
// there.
func (a *App) swap(from, dest string, leaving []string, videos int) error {
	var m moves
	if a.Store.Settings().RecycleDays > 0 {
		if place := a.binFor(leaving...); place.folder != "" {
			for _, p := range leaving {
				to, err := place.of(p)
				if err == nil {
					err = m.move(p, to)
				}
				if err != nil {
					a.undo(m)
					pruneRecycleDirs(filepath.Join(place.root, RecycleDir), filepath.Dir(to))
					return err
				}
			}
		} else if len(leaving) > 0 {
			return i18n.Errorf("%s is not in the library folder", leaving[0])
		}
		if err := m.move(from, dest); err != nil {
			a.undo(m)
			return err
		}
		return nil
	}
	gone := exists(dest) // replaced in one go
	if err := m.move(from, dest); err != nil {
		return err
	}
	for i, p := range leaving {
		if samePath(p, dest) {
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			if i < videos && !gone {
				a.undo(m)
				return deniedMove(p, dest, err)
			}
			a.Log.Printf("[recycle] %v", err)
			continue
		}
		gone = true
	}
	return nil
}

// carried gives the subtitles of the version c that is replaced to the one at dest.
func carried(c current, dest string) (out []model.SubtitleFile) {
	old, base := strings.TrimSuffix(c.file.Path, filepath.Ext(c.file.Path)), strings.TrimSuffix(dest, filepath.Ext(dest))
	for _, s := range c.subs {
		if rest, ok := strings.CutPrefix(s.Path, old+"."); ok && old != base {
			if p := base + "." + rest; !exists(p) && os.Rename(s.Path, p) == nil {
				s.Path = p
			}
		}
		out = append(out, s)
	}
	return out
}

// restored writes in the library that the file dest is back.
func (a *App) restored(r *restoring, dest string, size int64, known []model.SubtitleFile) {
	if r.film == nil && r.series == nil {
		return
	}
	file := fileFor(video{path: dest, size: size})
	subs, _ := sideSubtitles(dest, known)
	if r.film != nil {
		id := r.film.TmdbID
		set := func(m *model.Movie) {
			m.File, m.Subtitles, m.StatusMessage = file, subs, ""
			if m.Download == nil {
				m.Status = model.StatusAvailable
			}
		}
		if _, ok := a.Store.UpdateMovie(id, set); !ok {
			m := *r.film
			m.Added = time.Now()
			set(&m)
			if err := a.Store.PutMovie(m); err != nil {
				a.Log.Printf("[recycle] %v", err)
			}
		}
		a.history(id, "restored", "%s restored from the recycle bin (%s)", r.film.Title, file.QualityName)
		return
	}
	taken := map[string]bool{}
	for _, c := range r.current {
		taken[c.file.Path] = true
	}
	set := func(x *model.Series) {
		for e := range x.AllEpisodes() {
			status := e.Status
			switch {
			case slices.Contains(r.episodes, model.EpisodeKey{Season: e.Season, Episode: e.Number}):
				f := *file
				e.File, e.Subtitles, e.StatusMessage = &f, slices.Clone(subs), ""
				status = model.StatusAvailable
			case e.File != nil && taken[e.File.Path]:
				e.File, e.Subtitles = nil, nil
				status = ""
			}
			if e.DownloadHash == "" {
				e.Status = status
			}
		}
	}
	id := r.series.TmdbID
	if _, ok := a.Store.UpdateSeries(id, set); !ok {
		set(r.series)
		if err := a.Store.PutSeries(*r.series); err != nil {
			a.Log.Printf("[recycle] %v", err)
		}
	}
	a.seriesHistory(id, "restored", "%s restored from the recycle bin (%s)", r.title, file.QualityName)
}
