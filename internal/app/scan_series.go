package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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

func (a *App) scanSeries(ctx context.Context, root string, r *ScanReport) {
	entries, err := os.ReadDir(root)
	if err != nil {
		r.Errors = append(r.Errors, i18n.Tf("series folder not readable (%s): %v", root, err))
		return
	}
	all := a.Store.AllSeries()
	inFolders := map[int][]video{} // series id -> videos of its folder
	for _, e := range entries {
		if !e.IsDir() || skipDir(e.Name(), false) || ctx.Err() != nil {
			continue // videos at the root of the series folder are ignored
		}
		dir := filepath.Join(root, e.Name())
		vs := libraryVideos(dir)
		if len(vs) == 0 {
			continue
		}
		title, year, imdb, _ := movieName(e.Name())
		var id int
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
				s, err := a.AddSeries(ctx, found)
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
		byName := map[string][]video{}
		byEpisode := map[model.EpisodeKey]video{}
		for _, v := range vs {
			byName[strings.ToLower(filepath.Base(v.path))] = append(byName[strings.ToLower(filepath.Base(v.path))], v)
			if pe := parser.ParseEpisodeTitle(filepath.Base(v.path)); pe != nil {
				for _, ep := range pe.Episodes {
					byEpisode[model.EpisodeKey{Season: pe.Season, Episode: ep}] = v
				}
			}
		}
		linked, missing, subsAdded := 0, []string{}, 0
		a.Store.UpdateSeries(s.TmdbID, func(x *model.Series) {
			for si := range x.Seasons {
				for ei := range x.Seasons[si].Episodes {
					e := &x.Seasons[si].Episodes[ei]
					k := model.EpisodeKey{Season: e.Season, Episode: e.Number}
					switch {
					case e.File != nil:
						if _, err := os.Stat(e.File.Path); err == nil {
							break
						}
						if same := byName[strings.ToLower(filepath.Base(e.File.Path))]; len(same) == 1 {
							e.File.Path, e.File.Size = same[0].path, same[0].size
							linked++
							break
						}
						if v, ok := byEpisode[k]; ok {
							e.File = fileFor(v)
							linked++
							break
						}
						if reachable(e.File.Path, root) {
							missing = append(missing, e.File.Path)
							e.File, e.Subtitles, e.Status = nil, nil, ""
							e.StatusMessage = i18n.T("The file is no longer in the series folder")
						}
					case e.DownloadHash == "" && e.Status != model.StatusImporting:
						if v, ok := byEpisode[k]; ok {
							e.File, e.Status, e.StatusMessage = fileFor(v), model.StatusAvailable, ""
							linked++
						}
					}
					if e.File != nil {
						var n int
						e.Subtitles, n = sideSubtitles(e.File.Path, e.Subtitles)
						subsAdded += n
						if e.Status != model.StatusDownloading && e.Status != model.StatusImporting {
							e.Status = model.StatusAvailable
						}
					}
				}
			}
		})
		r.Linked += linked
		r.Missing = append(r.Missing, missing...)
		r.Subtitles += subsAdded
	}
}
