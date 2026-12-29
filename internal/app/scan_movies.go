package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/tmdb"
)

// Library scan: the films folder (see scan.go).

// bracketTail removes "(2010) [Bluray-1080p] {tmdb-1}" from a name.
var bracketTail = regexp.MustCompile(`[\[{(].*$`)

// movieName extracts the title, year and ids from a folder or file name
// ("Inception (2010)", "Inception.2010.1080p.BluRay.mkv", "{tmdb-27205}").
func movieName(name string) (title string, year int, imdb string, tmdbID int) {
	imdb, tmdbID = parser.ParseImdbID(name), parser.ParseTmdbID(name)
	if p := parser.ParseMovieTitle(name, false); p != nil && p.PrimaryTitle() != "" {
		return p.PrimaryTitle(), p.Year, imdb, tmdbID
	}
	t := bracketTail.ReplaceAllString(parser.RemoveFileExtension(name), "")
	t = strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(t)), " ")
	return t, 0, imdb, tmdbID
}

// matchMovie finds the film of the library a name designates.
func matchMovie(movies []model.Movie, title string, year int) *model.Movie {
	key := parser.CleanMovieTitle(title)
	for i := range movies {
		m := &movies[i]
		if year > 0 && m.Year > 0 && abs(year-m.Year) > 1 {
			continue
		}
		for _, t := range append([]string{m.Title, m.OriginalTitle, m.EnglishTitle}, m.AlternativeTitles...) {
			if t != "" && parser.CleanMovieTitle(t) == key {
				return m
			}
		}
	}
	return nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// identifyMovie asks TMDB which film a name designates.
func (a *App) identifyMovie(ctx context.Context, title string, year int, imdb string, tmdbID int) (int, error) {
	if tmdbID > 0 {
		return tmdbID, nil
	}
	c := a.TMDB()
	if imdb != "" {
		if s, err := c.FindByImdb(ctx, imdb); err == nil {
			return s.ID, nil
		}
	}
	if strings.TrimSpace(title) == "" {
		return 0, nil
	}
	list, _, err := c.SearchPage(ctx, title, year, 1)
	if err != nil {
		return 0, err
	}
	return bestMatch(list, title, year), nil
}

// bestMatch picks the TMDB result with the same title (and year, ±1),
// else the first one of that year (±1).
func bestMatch(list []tmdb.Summary, title string, year int) int {
	if id := exactMatch(list, title, year); id != 0 {
		return id
	}
	if year > 0 {
		for _, s := range list {
			if s.Year > 0 && abs(year-s.Year) <= 1 {
				return s.ID
			}
		}
	}
	return 0
}

func (a *App) scanFilms(ctx context.Context, root string, only entries, r *ScanReport) {
	list, err := os.ReadDir(root)
	if err != nil {
		r.Errors = append(r.Errors, i18n.Tf("films folder not readable (%s): %v", root, err))
		return
	}
	if a.unplugged(root) {
		r.Errors = append(r.Errors, i18n.Tf("films folder empty (%s): its disk may not be connected, the library is left as it is", root))
		return
	}
	// one candidate per folder (its main video) and per video at the root
	var found []video
	for _, e := range list {
		if only != nil && !only[pathKey(e.Name())] {
			continue
		}
		p := filepath.Join(root, e.Name())
		if e.IsDir() {
			if skipDir(e.Name(), false) || ctx.Err() != nil {
				continue
			}
			if vs := libraryVideos(p); len(vs) > 0 {
				main := vs[0]
				for _, v := range vs[1:] {
					if v.size > main.size {
						main = v
					}
				}
				found = append(found, main)
			}
			continue
		}
		if vs := libraryVideos(p); len(vs) == 1 {
			found = append(found, vs[0])
		}
	}

	movies := a.Store.Movies()
	known := map[string]int{}
	byName := map[string][]video{}
	for _, v := range found {
		byName[strings.ToLower(filepath.Base(v.path))] = append(byName[strings.ToLower(filepath.Base(v.path))], v)
	}
	// files of the library: still there, moved (same name), or gone; a
	// file whose folder now names another film (its year changed, a TMDB
	// id was added) goes to that film
	var moves []relink
	for _, m := range movies {
		if m.File == nil || m.Status == model.StatusImporting || !only.hold(root, m.File.Path) {
			continue
		}
		cur, moved := video{}, false
		if fi, err := os.Stat(m.File.Path); err == nil {
			cur = video{path: m.File.Path, size: fi.Size()}
		} else if vs := byName[strings.ToLower(filepath.Base(m.File.Path))]; len(vs) == 1 {
			cur, moved = vs[0], true
		}
		if cur.path != "" {
			if to, note := a.otherFilm(ctx, m, cur.path, root); to != 0 {
				moves = append(moves, relink{m, cur, to})
				known[pathKey(cur.path)] = m.TmdbID
				continue
			} else if note != "" {
				r.Notes = append(r.Notes, note)
			}
			known[pathKey(cur.path)] = m.TmdbID
			if moved {
				a.Store.UpdateMovie(m.TmdbID, func(x *model.Movie) {
					if x.File != nil {
						x.File.Path, x.File.Size = cur.path, cur.size
					}
				})
				r.Linked++
			} else if cur.size != m.File.Size { // another file of the same name
				f := fileFor(cur)
				a.Store.UpdateMovie(m.TmdbID, func(x *model.Movie) {
					if x.File != nil && x.File.Path == cur.path {
						x.File.Size, x.File.Embedded, x.File.TracksRead = f.Size, f.Embedded, f.TracksRead
					}
				})
			}
			continue
		}
		if !reachable(m.File.Path, root) {
			continue
		}
		r.Missing = append(r.Missing, m.File.Path)
		a.Store.UpdateMovie(m.TmdbID, func(x *model.Movie) {
			x.File, x.Subtitles = nil, nil
			if x.Download == nil {
				x.Status = model.StatusWanted
			}
			x.StatusMessage = i18n.T("The file is no longer in the films folder")
		})
	}
	for _, mv := range moves {
		if ctx.Err() != nil {
			return
		}
		if id := a.relinkFilm(ctx, mv, r); id != 0 {
			known[pathKey(mv.file.path)] = id
		}
	}

	for _, v := range found {
		if ctx.Err() != nil {
			return
		}
		if _, ok := known[pathKey(v.path)]; ok {
			continue
		}
		title, year, imdb, tmdbID := videoName(v.path, root)
		movies = a.Store.Movies()
		var target *model.Movie
		if tmdbID > 0 {
			for i := range movies {
				if movies[i].TmdbID == tmdbID {
					target = &movies[i]
				}
			}
		}
		if target == nil {
			target = matchMovie(movies, title, year)
		}
		if target == nil {
			id, err := a.identifyMovie(ctx, title, year, imdb, tmdbID)
			if err != nil {
				r.Errors = append(r.Errors, err.Error())
				r.Unknown = append(r.Unknown, v.path)
				continue
			}
			if id == 0 {
				r.Unknown = append(r.Unknown, v.path)
				continue
			}
			if m, ok := a.Store.Movie(id); ok {
				target = &m
			} else {
				d, err := a.TMDB().Movie(ctx, id)
				if err != nil {
					r.Errors = append(r.Errors, err.Error())
					r.Unknown = append(r.Unknown, v.path)
					continue
				}
				m := movieFromDetails(d)
				m.Status, m.Added, m.File, m.FoundByScan = model.StatusAvailable, time.Now(), fileFor(v), true
				m.Subtitles, _ = sideSubtitles(v.path, nil)
				if err := a.Store.PutMovie(m); err != nil {
					r.Errors = append(r.Errors, err.Error())
					continue
				}
				known[pathKey(v.path)] = m.TmdbID
				r.Added = append(r.Added, fmt.Sprintf("%s (%d)", m.Title, m.Year))
				a.history(m.TmdbID, "added", "%s (%d) found in the films folder", m.Title, m.Year)
				continue
			}
		}
		// a film of the library: its file is attached unless it already
		// has one that exists (a second copy is left alone)
		if target.File != nil || target.Download != nil {
			continue
		}
		f := fileFor(v)
		subs, _ := sideSubtitles(v.path, nil)
		a.Store.UpdateMovie(target.TmdbID, func(x *model.Movie) {
			if x.File == nil {
				x.File, x.Subtitles, x.Status, x.StatusMessage = f, subs, model.StatusAvailable, ""
			}
		})
		known[pathKey(v.path)] = target.TmdbID
		r.Linked++
	}

	// subtitles added by hand next to the videos
	for _, m := range a.Store.Movies() {
		if m.File == nil || !only.hold(root, m.File.Path) {
			continue
		}
		subs, n := sideSubtitles(m.File.Path, m.Subtitles)
		if n > 0 || len(subs) != len(m.Subtitles) {
			r.Subtitles += n
			a.Store.UpdateMovie(m.TmdbID, func(x *model.Movie) { x.Subtitles = subs })
		}
	}
}

// videoName reads the title, year and ids a video of the films folder gives
// by its folder ("Title (Year)", the folder directly in the films folder),
// or by its own name when it is at the root of the films folder or its
// folder says nothing.
func videoName(path, root string) (title string, year int, imdb string, tmdbID int) {
	name := filepath.Base(path)
	if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
		if parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) > 1 {
			name = parts[0]
		}
	}
	title, year, imdb, tmdbID = movieName(name)
	if title == "" && tmdbID == 0 && imdb == "" {
		title, year, imdb, tmdbID = movieName(filepath.Base(path))
	}
	return title, year, imdb, tmdbID
}

// hasTitle reports whether a title is one of the titles of a film.
func hasTitle(m model.Movie, title string) bool {
	key := parser.CleanMovieTitle(title)
	for _, t := range append([]string{m.Title, m.OriginalTitle, m.EnglishTitle}, m.AlternativeTitles...) {
		if t != "" && parser.CleanMovieTitle(t) == key {
			return true
		}
	}
	return false
}

// otherFilm checks that the name of the folder of a file of the library
// (or its own name at the root) still designates the film it is linked to.
// A TMDB or IMDb id of another film, or a year more than one year away from
// the film's, makes it look for the film of that name and year: its id is
// returned, or 0 when none is found (the link is then kept and note says
// why). A title that is not the film's moves the file only to a film of
// exactly that title. Files named by Cinearr ("Title (Year)") always match.
func (a *App) otherFilm(ctx context.Context, m model.Movie, path, root string) (int, string) {
	title, year, imdb, tmdbID := videoName(path, root)
	if tmdbID > 0 {
		if tmdbID != m.TmdbID {
			return tmdbID, ""
		}
		return 0, ""
	}
	if imdb != "" && m.ImdbID != "" {
		if strings.EqualFold(imdb, m.ImdbID) {
			return 0, ""
		}
		if id, err := a.identifyMovie(ctx, "", 0, imdb, 0); err == nil && id != 0 && id != m.TmdbID {
			return id, ""
		}
		return 0, ""
	}
	yearOff := year > 0 && m.Year > 0 && abs(year-m.Year) > 1
	if !yearOff && (title == "" || hasTitle(m, title)) {
		return 0, ""
	}
	if t := matchMovie(a.Store.Movies(), title, year); t != nil {
		if t.TmdbID != m.TmdbID {
			return t.TmdbID, ""
		}
		return 0, ""
	}
	list, _, err := a.TMDB().SearchPage(ctx, title, year, 1)
	if err != nil {
		return 0, "" // TMDB cannot answer: the link is kept, checked again next time
	}
	id := exactMatch(list, title, year)
	if yearOff && id == 0 {
		id = bestMatch(list, title, year)
	}
	if id == 0 || id == m.TmdbID {
		if yearOff {
			return 0, i18n.Tf("%s: the year in its name (%d) does not match the linked film, %s (%d), and TMDB has no film with that title and year",
				path, year, m.Title, m.Year)
		}
		return 0, ""
	}
	return id, ""
}

// exactMatch picks the TMDB result of exactly that title (and year, ±1).
func exactMatch(list []tmdb.Summary, title string, year int) int {
	key := parser.CleanMovieTitle(title)
	for _, s := range list {
		if year > 0 && s.Year > 0 && abs(year-s.Year) > 1 {
			continue
		}
		if parser.CleanMovieTitle(s.Title) == key || parser.CleanMovieTitle(s.OriginalTitle) == key {
			return s.ID
		}
	}
	return 0
}

// relink is a file of the library whose name designates another film.
type relink struct {
	from model.Movie
	file video
	to   int
}

// foundByScan reports whether a film was added to the library by the scan
// of the films folder. Films added before this was recorded are recognised
// by their file: not downloaded by Cinearr, attached the moment the film
// was added.
func foundByScan(m model.Movie) bool {
	if m.FoundByScan {
		return true
	}
	f := m.File
	if f == nil || m.Download != nil || f.TorrentHash != "" {
		return false
	}
	d := f.Imported.Sub(m.Added)
	return d > -time.Minute && d < time.Minute && f.ReleaseTitle == parser.RemoveFileExtension(filepath.Base(f.Path))
}

// relinkFilm moves a file to the film its name designates, added to the
// library if needed, with its subtitles. The film it was linked to goes
// back to Wanted, or leaves the library when the scan had added it for this
// file only. It returns the film the file belongs to now (0: unchanged).
func (a *App) relinkFilm(ctx context.Context, mv relink, r *ScanReport) int {
	from := mv.from
	target, inLibrary := a.Store.Movie(mv.to)
	if inLibrary {
		if target.Download != nil || target.File != nil && fileExists(target.File.Path) {
			r.Notes = append(r.Notes, i18n.Tf("%s: its name matches %s (%d), which already has a file; it remains linked to %s (%d)",
				mv.file.path, target.Title, target.Year, from.Title, from.Year))
			return 0
		}
	} else {
		d, err := a.TMDB().Movie(ctx, mv.to)
		if err != nil {
			r.Errors = append(r.Errors, err.Error())
			return 0
		}
		target = movieFromDetails(d)
		target.Added, target.FoundByScan = time.Now(), true
	}
	f := *from.File
	f.Path, f.Size = mv.file.path, mv.file.size
	subs, _ := sideSubtitles(mv.file.path, from.Subtitles)

	// the film it was linked to
	if foundByScan(from) {
		if err := a.Store.DeleteMovie(from.TmdbID); err != nil {
			r.Errors = append(r.Errors, err.Error())
			return 0
		}
		a.history(from.TmdbID, "deleted", "%s (%d) removed from the library: its file is in fact %s (%d)", from.Title, from.Year, target.Title, target.Year)
	} else {
		a.Store.UpdateMovie(from.TmdbID, func(x *model.Movie) {
			x.File, x.Subtitles = nil, nil
			if x.Download == nil {
				x.Status = model.StatusWanted
			}
			x.StatusMessage = i18n.Tf("Its file was in fact %s (%d)", target.Title, target.Year)
		})
	}
	if inLibrary {
		a.Store.UpdateMovie(target.TmdbID, func(x *model.Movie) {
			x.File, x.Subtitles, x.Status, x.StatusMessage = &f, subs, model.StatusAvailable, ""
		})
	} else {
		target.File, target.Subtitles, target.Status = &f, subs, model.StatusAvailable
		if err := a.Store.PutMovie(target); err != nil {
			r.Errors = append(r.Errors, err.Error())
			return 0
		}
		r.Added = append(r.Added, fmt.Sprintf("%s (%d)", target.Title, target.Year))
	}
	a.history(target.TmdbID, "imported", "%s (%d) linked to the file of %s (%d): its folder name matches this film", target.Title, target.Year, from.Title, from.Year)
	r.Notes = append(r.Notes, i18n.Tf("The file of %s (%d) is actually %s (%d), as its folder name indicates: it is now linked to that film", from.Title, from.Year, target.Title, target.Year))
	r.Linked++
	return target.TmdbID
}

func fileExists(p string) bool { return sizeOf(p) >= 0 }

// sizeOf is the size of a file, -1 when there is none.
func sizeOf(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return -1
	}
	return fi.Size()
}
