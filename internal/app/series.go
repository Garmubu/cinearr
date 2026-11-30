package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/tmdb"
)

// Series support follows Sonarr: a series is added without downloading
// anything; the user picks episodes (or whole seasons) and starts an
// automatic or a manual search. Season packs are used when every missing
// episode of the season is selected.

// AddSeries adds a series from TMDB with all its seasons and episodes.
// Nothing is downloaded.
func (a *App) AddSeries(ctx context.Context, tmdbID int) (model.Series, error) {
	s, _, err := a.addSeries(ctx, tmdbID, origin{})
	return s, err
}

// addSeries adds a series from TMDB, unless it is in the library already
// (added is then false).
func (a *App) addSeries(ctx context.Context, tmdbID int, o origin) (model.Series, bool, error) {
	if s, ok := a.Store.Series(tmdbID); ok {
		return s, false, nil
	}
	d, err := a.TMDB().TV(ctx, tmdbID)
	if err != nil {
		return model.Series{}, false, err
	}
	s := seriesFromDetails(d)
	seasons, err := a.loadSeasons(ctx, d, nil)
	if err != nil {
		return model.Series{}, false, err
	}
	s.Seasons = seasons
	s.Added = time.Now()
	s.Refreshed = time.Now()
	s.Downloads = []model.SeriesDownload{}
	if err := a.Store.PutSeries(s); err != nil {
		return model.Series{}, false, err
	}
	switch {
	case o.quiet:
	case o.list != "":
		a.seriesHistory(s.TmdbID, "added", "%s (%d) added to the library from the list %s", s.Title, s.Year, o.list)
	case o.file != "":
		a.seriesHistory(s.TmdbID, "added", "%s (%d) added to the library from the file %s", s.Title, s.Year, o.file)
	default:
		a.seriesHistory(s.TmdbID, "added", "%s (%d) added to the library", s.Title, s.Year)
	}
	return s, true, nil
}

func seriesFromDetails(d *tmdb.TVDetails) model.Series {
	s := model.Series{
		TmdbID: d.ID, TvdbID: d.ExternalIDs.TvdbID, ImdbID: d.ExternalIDs.ImdbID, Title: d.Name, OriginalTitle: d.OriginalName,
		EnglishTitle: d.EnglishTitle(), OriginalLanguage: d.OriginalLanguage, Year: d.Year, Runtime: d.Runtime(),
		Overview: d.Overview, PosterPath: d.PosterPath, BackdropPath: d.BackdropPath, Rating: d.VoteAverage, State: d.Status,
	}
	for _, g := range d.Genres {
		s.Genres = append(s.Genres, g.Name)
	}
	if len(d.Networks) > 0 {
		s.Network = d.Networks[0].Name
	}
	s.AlternativeTitles = otherTitles(d.AllTitles(), d.Name, d.OriginalName)
	s.Countries = d.Countries()
	return s
}

// loadSeasons reads every season from TMDB, keeping the state (files,
// downloads, subtitles) of the episodes already known.
func (a *App) loadSeasons(ctx context.Context, d *tmdb.TVDetails, old *model.Series) ([]model.Season, error) {
	tm := a.TMDB()
	seasons := make([]model.Season, len(d.Seasons))
	errs := make([]error, len(d.Seasons))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, info := range d.Seasons {
		wg.Add(1)
		go func(i, n int) {
			defer wg.Done()
			defer diag.Recover("season " + fmt.Sprint(n))
			sem <- struct{}{}
			defer func() { <-sem }()
			sd, err := tm.Season(ctx, d.ID, n)
			if err != nil {
				errs[i] = err
				return
			}
			s := model.Season{Number: n, Name: sd.Name, Overview: sd.Overview, PosterPath: sd.PosterPath, AirDate: sd.AirDate}
			for _, e := range sd.Episodes {
				s.Episodes = append(s.Episodes, model.Episode{Season: n, Number: e.EpisodeNumber, Title: e.Name, Overview: e.Overview,
					AirDate: e.AirDate, Runtime: e.Runtime})
			}
			seasons[i] = s
		}(i, info.SeasonNumber)
	}
	wg.Wait()
	var out []model.Season
	for i, s := range seasons {
		if errs[i] != nil {
			if old != nil {
				if o := old.SeasonByNumber(d.Seasons[i].SeasonNumber); o != nil {
					out = append(out, *o)
					continue
				}
			}
			return nil, errs[i]
		}
		out = append(out, s)
	}
	if old != nil {
		for si := range out {
			for ei := range out[si].Episodes {
				e := &out[si].Episodes[ei]
				if o := old.Episode(e.Season, e.Number); o != nil {
					e.Status, e.StatusMessage, e.DownloadHash, e.File, e.Subtitles = o.Status, o.StatusMessage, o.DownloadHash, o.File, o.Subtitles
				}
			}
		}
		// episodes that disappeared from TMDB but have a file are kept
		for _, olds := range old.Seasons {
			for _, oe := range olds.Episodes {
				if oe.File == nil {
					continue
				}
				found := false
				for _, s := range out {
					for _, e := range s.Episodes {
						if e.Season == oe.Season && e.Number == oe.Number {
							found = true
						}
					}
				}
				if !found {
					for si := range out {
						if out[si].Number == oe.Season {
							out[si].Episodes = append(out[si].Episodes, oe)
							found = true
						}
					}
					if !found {
						out = append(out, model.Season{Number: oe.Season, Episodes: []model.Episode{oe}})
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	for i := range out {
		sort.Slice(out[i].Episodes, func(x, y int) bool { return out[i].Episodes[x].Number < out[i].Episodes[y].Number })
	}
	return out, nil
}

// RefreshSeries reloads the series and its episodes from TMDB.
func (a *App) RefreshSeries(ctx context.Context, id int) error {
	old, ok := a.Store.Series(id)
	if !ok {
		return i18n.New("series not found")
	}
	d, err := a.TMDB().TV(ctx, id)
	if err != nil {
		return err
	}
	seasons, err := a.loadSeasons(ctx, d, &old)
	if err != nil {
		return err
	}
	fresh := seriesFromDetails(d)
	a.Store.UpdateSeries(id, func(s *model.Series) {
		// state changed while TMDB was queried: take it from the store
		for si := range seasons {
			for ei := range seasons[si].Episodes {
				e := &seasons[si].Episodes[ei]
				if cur := s.Episode(e.Season, e.Number); cur != nil {
					e.Status, e.StatusMessage, e.DownloadHash, e.File, e.Subtitles = cur.Status, cur.StatusMessage, cur.DownloadHash, cur.File, cur.Subtitles
				}
			}
		}
		added, downloads := s.Added, s.Downloads
		*s = fresh
		s.Added, s.Downloads, s.Seasons, s.Refreshed = added, downloads, seasons, time.Now()
	})
	return nil
}

// refreshStaleSeries reloads, once a day, the series still on the air so
// new episodes and air dates appear (Sonarr refreshes every 12 hours).
func (a *App) refreshStaleSeries(ctx context.Context) {
	if !a.Store.Settings().SetupDone {
		return
	}
	for _, s := range a.Store.AllSeries() {
		ended := s.State == "Ended" || s.State == "Canceled"
		age := time.Since(s.Refreshed)
		if age < 24*time.Hour || (ended && age < 30*24*time.Hour) {
			continue
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := a.RefreshSeries(c, s.TmdbID); err != nil {
			a.Log.Printf("series refresh (%s): %v", s.Title, err)
		}
		cancel()
	}
}

// DeleteSeries removes a series (and optionally its files and torrents).
func (a *App) DeleteSeries(ctx context.Context, id int, deleteFiles bool) error {
	s, ok := a.Store.Series(id)
	if !ok {
		return i18n.New("series not found")
	}
	dc := a.Downloader()
	for _, d := range s.Downloads {
		_ = dc.Remove(ctx, d.Hash, true)
	}
	if deleteFiles {
		hashes := map[string]bool{}
		dir := ""
		for e := range s.AllEpisodes() {
			if e.File == nil {
				continue
			}
			a.removeFile(e.File, e.Subtitles)
			dir = filepath.Dir(filepath.Dir(e.File.Path))
			if e.File.TorrentHash != "" {
				hashes[e.File.TorrentHash] = true
			}
		}
		if dir != "" {
			removeIfEmpty(dir) // the series folder, once its seasons are gone
		}
		for h := range hashes {
			_ = dc.Remove(ctx, h, true)
		}
	}
	a.seriesHistory(id, "deleted", "%s removed from the library", s.Title)
	return a.Store.DeleteSeries(id)
}
