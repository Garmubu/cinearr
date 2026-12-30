package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"cinearr/internal/decision"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
)

// Library scan: the series folder (see scan.go).

func (a *App) identifySeries(ctx context.Context, title string, year int, imdb string) (int, error) {
	c := a.TMDB()
	if imdb != "" {
		if s, err := c.FindTVByImdb(ctx, imdb); err == nil {
			return s.ID, nil
		}
	}
	list, _, err := c.SearchTVPage(ctx, title, year, 1)
	if err != nil {
		return 0, err
	}
	key := parser.CleanSeriesTitle(title)
	for _, s := range list {
		if year > 0 && s.Year > 0 && abs(year-s.Year) > 1 {
			continue
		}
		if parser.CleanSeriesTitle(s.Title) == key || parser.CleanSeriesTitle(s.OriginalTitle) == key {
			return s.ID, nil
		}
	}
	return 0, nil
}

// matchSeries finds the series of the library a name designates (0: none).
func matchSeries(all []model.Series, title string, year int) (id int) {
	for _, s := range all {
		if year > 0 && s.Year > 0 && abs(year-s.Year) > 1 {
			continue
		}
		for _, t := range append([]string{s.Title, s.OriginalTitle, s.EnglishTitle}, s.AlternativeTitles...) {
			if t != "" && parser.CleanSeriesTitle(t) == parser.CleanSeriesTitle(title) {
				id = s.TmdbID
			}
		}
	}
	return id
}

func (a *App) scanSeries(ctx context.Context, root string, only entries, r *ScanReport) {
	list, err := os.ReadDir(root)
	if err != nil {
		r.Errors = append(r.Errors, i18n.Tf("series folder not readable (%s): %v", root, err))
		return
	}
	if a.unplugged(root) {
		r.Errors = append(r.Errors, i18n.Tf("series folder empty (%s): its disk may not be connected, the library is left as it is", root))
		return
	}
	defer a.scanned(r)
	all := a.Store.AllSeries()
	inFolders := map[int][]video{} // series id -> videos of its folder
	for _, e := range list {
		if !e.IsDir() || skipDir(e.Name(), false) || ctx.Err() != nil || only != nil && !only[pathKey(e.Name())] {
			continue // videos at the root of the series folder are ignored
		}
		dir := filepath.Join(root, e.Name())
		vs := libraryVideos(dir)
		if len(vs) == 0 {
			continue
		}
		title, year, imdb, _ := movieName(e.Name())
		id := matchSeries(all, title, year)
		if id == 0 {
			found, err := a.identifySeries(ctx, title, year, imdb)
			if err != nil {
				r.Errors = append(r.Errors, err.Error())
			}
			if found == 0 {
				r.Unknown = append(r.Unknown, dir)
				continue
			}
			if _, ok := a.Store.Series(found); !ok {
				s, _, err := a.addSeries(ctx, found, origin{scan: true})
				if err != nil {
					r.Errors = append(r.Errors, err.Error())
					r.Unknown = append(r.Unknown, dir)
					continue
				}
				r.Added = append(r.Added, fmt.Sprintf("%s (%d)", s.Title, s.Year))
			}
			id = found
		}
		inFolders[id] = append(inFolders[id], vs...)
	}

	for _, s := range a.Store.AllSeries() {
		vs := inFolders[s.TmdbID]
		if len(vs) == 0 && !hasFileIn(s, root, only) {
			continue
		}
		byName := map[string][]video{}
		byEpisode := map[model.EpisodeKey]video{}
		for _, v := range vs {
			byName[strings.ToLower(filepath.Base(v.path))] = append(byName[strings.ToLower(filepath.Base(v.path))], v)
			if pe := decision.ReadEpisode(filepath.Base(v.path), s, model.EpisodeKey{}); pe != nil {
				for _, ep := range pe.Episodes {
					byEpisode[model.EpisodeKey{Season: pe.Season, Episode: ep}] = v
				}
			}
		}
		// the disk is read first, on a copy: the library is not held meanwhile
		read, ok := a.Store.Series(s.TmdbID)
		if !ok {
			continue
		}
		type found struct{ before, now model.Episode }
		changes := map[model.EpisodeKey]found{}
		for e := range read.AllEpisodes() {
			before := *e
			k := model.EpisodeKey{Season: e.Season, Episode: e.Number}
			a.readEpisode(e, k, byName, byEpisode, root, r)
			if !sameFiles(before, *e) {
				changes[k] = found{before, *e}
			}
		}
		if len(changes) == 0 {
			continue
		}
		a.later().UpdateSeries(s.TmdbID, func(x *model.Series) {
			for k, c := range changes {
				// not an episode imported or deleted while the disk was read
				if e := x.Episode(k.Season, k.Episode); e != nil && e.DownloadHash == c.before.DownloadHash && sameFiles(*e, c.before) {
					e.File, e.Subtitles, e.Status, e.StatusMessage = c.now.File, c.now.Subtitles, c.now.Status, c.now.StatusMessage
				}
			}
		})
	}
}

// hasFileIn reports whether an episode of s has a file in one of the entries of root.
func hasFileIn(s model.Series, root string, only entries) bool {
	for e := range s.AllEpisodes() {
		if e.File != nil && only.hold(root, e.File.Path) {
			return true
		}
	}
	return false
}

// sameFiles reports whether two states of an episode have the same files and status.
func sameFiles(a, b model.Episode) bool {
	return reflect.DeepEqual(a.File, b.File) && slices.Equal(a.Subtitles, b.Subtitles) && a.Status == b.Status && a.StatusMessage == b.StatusMessage
}

// readEpisode gives the episode e, a copy of the one of the library, the files it has
// on the disk: byName and byEpisode are the videos of its folder.
func (a *App) readEpisode(e *model.Episode, k model.EpisodeKey, byName map[string][]video, byEpisode map[model.EpisodeKey]video, root string, r *ScanReport) {
	switch {
	case e.File != nil:
		if fi, err := os.Stat(e.File.Path); err == nil {
			if fi.Size() != e.File.Size { // another file of the same name
				f, now := *e.File, fileFor(video{path: e.File.Path, size: fi.Size()})
				f.Size, f.Embedded, f.TracksRead = now.Size, now.Embedded, now.TracksRead
				f.HDR, f.HDRRead = now.HDR, now.HDRRead
				e.File = &f
			}
			break
		}
		if same := byName[strings.ToLower(filepath.Base(e.File.Path))]; len(same) == 1 {
			f := *e.File
			f.Path, f.Size = same[0].path, same[0].size
			e.File = &f
			r.Linked++
			break
		}
		if v, ok := byEpisode[k]; ok {
			e.File = fileFor(v)
			r.Linked++
			break
		}
		if reachable(e.File.Path, root) {
			r.Missing = append(r.Missing, e.File.Path)
			e.File, e.Subtitles, e.Status = nil, nil, ""
			e.StatusMessage = i18n.T("The file is no longer in the series folder")
		}
	case e.DownloadHash == "" && e.Status != model.StatusImporting:
		if v, ok := byEpisode[k]; ok {
			e.File, e.Status, e.StatusMessage = fileFor(v), model.StatusAvailable, ""
			r.Linked++
		}
	}
	if e.File != nil {
		var n int
		e.Subtitles, n = sideSubtitles(e.File.Path, e.Subtitles)
		r.Subtitles += n
		if e.Status != model.StatusDownloading && e.Status != model.StatusImporting {
			e.Status = model.StatusAvailable
		}
	}
}
