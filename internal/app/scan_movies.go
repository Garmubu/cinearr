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

// bestMatch picks the TMDB result with the same title (and year, ±1).
func bestMatch(list []tmdb.Summary, title string, year int) int {
	key := parser.CleanMovieTitle(title)
	for _, s := range list {
		if year > 0 && s.Year > 0 && abs(year-s.Year) > 1 {
			continue
		}
		if parser.CleanMovieTitle(s.Title) == key || parser.CleanMovieTitle(s.OriginalTitle) == key {
			return s.ID
		}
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

func (a *App) scanFilms(ctx context.Context, root string, r *ScanReport) {
	entries, err := os.ReadDir(root)
	if err != nil {
		r.Errors = append(r.Errors, i18n.Tf("films folder not readable (%s): %v", root, err))
		return
	}
	// one candidate per folder (its main video) and per video at the root
	var found []video
	for _, e := range entries {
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
	// files of the library: still there, moved (same name), or gone
	for _, m := range movies {
		if m.File == nil || m.Status == model.StatusImporting {
			continue
		}
		if _, err := os.Stat(m.File.Path); err == nil {
			known[pathKey(m.File.Path)] = m.TmdbID
			continue
		}
		if vs := byName[strings.ToLower(filepath.Base(m.File.Path))]; len(vs) == 1 {
			np, size := vs[0].path, vs[0].size
			known[pathKey(np)] = m.TmdbID
			a.Store.UpdateMovie(m.TmdbID, func(x *model.Movie) {
				if x.File != nil {
					x.File.Path, x.File.Size = np, size
				}
			})
			r.Linked++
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

	for _, v := range found {
		if ctx.Err() != nil {
			return
		}
		if _, ok := known[pathKey(v.path)]; ok {
			continue
		}
		name := filepath.Base(v.path)
		if !samePath(filepath.Dir(v.path), root) {
			name = filepath.Base(filepath.Dir(v.path)) // "Title (Year)"
		}
		title, year, imdb, tmdbID := movieName(name)
		if title == "" && tmdbID == 0 && imdb == "" {
			title, year, imdb, tmdbID = movieName(filepath.Base(v.path))
		}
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
				m.Status, m.Added, m.File = model.StatusAvailable, time.Now(), fileFor(v)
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
		if m.File == nil {
			continue
		}
		subs, n := sideSubtitles(m.File.Path, m.Subtitles)
		if n > 0 || len(subs) != len(m.Subtitles) {
			r.Subtitles += n
			a.Store.UpdateMovie(m.TmdbID, func(x *model.Movie) { x.Subtitles = subs })
		}
	}
}
