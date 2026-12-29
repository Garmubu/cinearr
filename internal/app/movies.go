package app

import (
	"context"
	"time"

	"cinearr/internal/backoff"
	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/tmdb"
)

// Films: library, searches, grabs and downloads (Radarr).

// AddMovie adds a film from TMDB; it is searched right away only when
// "search on add" is on.
func (a *App) AddMovie(ctx context.Context, tmdbID int, search bool) (model.Movie, error) {
	m, added, err := a.addMovie(ctx, tmdbID, origin{})
	if err != nil || !added {
		return m, err
	}
	if search && a.Store.Settings().SearchOnAdd {
		diag.Go("automatic search", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if err := a.AutoSearch(ctx, m.TmdbID); err != nil {
				a.history(m.TmdbID, "warning", "%s: %v", m.Title, err)
			}
		})
	}
	return m, nil
}

// origin tells where an addition comes from, for the history: an import
// list or a file (nothing: the user). quiet writes nothing: a list that
// adds many titles counts them in one line. A scan writes what it adds later.
type origin struct {
	list, file  string
	quiet, scan bool
}

// recordAdded adds to the history a film or a series added to the library.
func (a *App) recordAdded(r Ref, title string, year int, o origin) {
	switch {
	case o.quiet:
	case o.scan:
		a.recordIn(a.later(), model.HistoryEvent{TmdbID: r.Movie, SeriesID: r.Series, Kind: "added"}, "%s (%d) added to the library", title, year)
	case o.list != "":
		a.recordFor(r, "added", "%s (%d) added to the library from the list %s", title, year, o.list)
	case o.file != "":
		a.recordFor(r, "added", "%s (%d) added to the library from the file %s", title, year, o.file)
	default:
		a.recordFor(r, "added", "%s (%d) added to the library", title, year)
	}
}

// addMovie adds a film from TMDB, unless it is in the library already
// (added is then false).
func (a *App) addMovie(ctx context.Context, tmdbID int, o origin) (m model.Movie, added bool, err error) {
	if m, ok := a.Store.Movie(tmdbID); ok {
		return m, false, nil
	}
	d, err := a.TMDB().Movie(ctx, tmdbID)
	if err != nil {
		return model.Movie{}, false, err
	}
	m = movieFromDetails(d)
	m.Status = model.StatusWanted
	m.Added = time.Now()
	if err := a.Store.PutMovie(m); err != nil {
		return model.Movie{}, false, err
	}
	a.recordAdded(MovieRef(m.TmdbID), m.Title, m.Year, o)
	return m, true, nil
}

func movieFromDetails(d *tmdb.Details) model.Movie {
	m := model.Movie{
		TmdbID: d.ID, ImdbID: d.ImdbID, Title: d.Title, OriginalTitle: d.OriginalTitle, EnglishTitle: d.EnglishTitle(),
		OriginalLanguage: d.OriginalLanguage, Year: d.Year, Runtime: d.Runtime, Overview: d.Overview,
		PosterPath: d.PosterPath, BackdropPath: d.BackdropPath, Rating: d.VoteAverage,
	}
	for _, g := range d.Genres {
		m.Genres = append(m.Genres, g.Name)
	}
	m.AlternativeTitles = otherTitles(d.AllTitles(), d.Title, d.OriginalTitle)
	m.Countries = d.Countries()
	return m
}

// otherTitles returns the titles of a film or a series other than its
// title and its original title.
func otherTitles(all []string, title, original string) []string {
	var out []string
	for _, t := range all {
		if t != title && t != original {
			out = append(out, t)
		}
	}
	return out
}

// RefreshMovie reloads metadata from TMDB.
func (a *App) RefreshMovie(ctx context.Context, id int) error {
	d, err := a.TMDB().Movie(ctx, id)
	if err != nil {
		return err
	}
	fresh := movieFromDetails(d)
	_, ok := a.Store.UpdateMovie(id, func(m *model.Movie) {
		m.ImdbID, m.Title, m.OriginalTitle, m.OriginalLanguage = fresh.ImdbID, fresh.Title, fresh.OriginalTitle, fresh.OriginalLanguage
		m.EnglishTitle = fresh.EnglishTitle
		m.AlternativeTitles, m.Year, m.Runtime, m.Overview = fresh.AlternativeTitles, fresh.Year, fresh.Runtime, fresh.Overview
		m.PosterPath, m.BackdropPath, m.Genres, m.Rating = fresh.PosterPath, fresh.BackdropPath, fresh.Genres, fresh.Rating
		m.Countries = fresh.Countries
	})
	if !ok {
		return i18n.New("film not found")
	}
	return nil
}

// SearchReleases queries the indexers and evaluates every release. progress,
// when not nil, receives the releases evaluated so far each time an indexer
// answers (the manual search shows them at once).
func (a *App) SearchReleases(ctx context.Context, id int, progress func(SearchProgress)) (*SearchResult, error) {
	m, ok := a.Store.Movie(id)
	if !ok {
		return nil, i18n.New("film not found")
	}
	if m.EnglishTitle == "" && m.OriginalLanguage != "en" {
		// libraries created before the English title was stored
		if err := a.RefreshMovie(ctx, id); err == nil {
			m, _ = a.Store.Movie(id)
		}
	}
	enabled, err := a.enabledIndexers()
	if err != nil {
		return nil, err
	}
	s := a.Store.Settings()
	dctx := decision.Context{Movie: m, Blocklist: a.Store.Blocklist(), FreeSpace: usableSpace(s.LibraryPath, s.MinFreeSpaceMB)}
	evaluate := func(rels []model.Release) []decision.Decision { return decision.Evaluate(rels, s.Profile, dctx) }
	rels, results := a.Indexer.SearchMovie(ctx, enabled, indexer.MovieQuery{
		Title: m.Title, OriginalTitle: m.OriginalTitle, EnglishTitle: m.EnglishTitle, Year: m.Year, ImdbID: m.ImdbID, TmdbID: m.TmdbID,
	}, progressOf(progress, evaluate))
	return &SearchResult{Decisions: evaluate(rels), Indexers: results}, nil
}

// AutoSearch grabs the best approved release (Radarr's automatic search).
func (a *App) AutoSearch(ctx context.Context, id int) error {
	if !a.setBusy(id, "search") {
		return i18n.New("a search is already running for this film")
	}
	defer a.setBusy(id, "")
	m, _ := a.Store.Movie(id)
	ctx = backoff.Automatic(ctx) // indexers that keep failing are left alone
	res, err := a.SearchReleases(ctx, id, nil)
	if err != nil {
		return err
	}
	var lastErr error
	tried := 0
	for _, d := range res.Decisions {
		if !d.Approved {
			continue
		}
		if tried >= 3 {
			break
		}
		tried++
		if err := a.grab(ctx, id, d.Release, d); err != nil {
			lastErr = err
			a.history(id, "warning", "Failed with %s: %v", d.Release.Title, err)
			continue
		}
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	n := countResults(res.Indexers)
	a.Store.UpdateMovie(id, func(mv *model.Movie) {
		mv.StatusMessage = i18n.Tf("No acceptable release (%d results examined)", n)
	})
	return i18n.Errorf("no acceptable release for %s (%d results)", m.Title, n)
}

// Grab sends a release chosen by the user (interactive search).
func (a *App) Grab(ctx context.Context, id int, rel model.Release) error {
	if !a.setBusy(id, "grab") {
		return i18n.New("an operation is already running for this film")
	}
	defer a.setBusy(id, "")
	return a.grab(ctx, id, rel, decision.Decision{})
}

// grab downloads the release (torrent file or magnet), runs the safety
// checks and hands it to the torrent client (TorrentClientBase.Download).
func (a *App) grab(ctx context.Context, id int, rel model.Release, d decision.Decision) error {
	if _, ok := a.Store.Movie(id); !ok {
		return i18n.New("film not found")
	}
	dl, err := a.send(ctx, MovieRef(id), rel)
	if err != nil {
		return err
	}
	a.Store.UpdateMovie(id, func(mv *model.Movie) {
		mv.Download = dl
		mv.Status = model.StatusDownloading
		mv.StatusMessage = ""
	})
	a.history(id, "grabbed", "%s sent to %s from %s%s", rel.Title, a.Downloader().Name(), rel.Indexer, grabDetail(d))
	return nil
}

// DeleteMovie removes a film (and optionally its files and torrent).
func (a *App) DeleteMovie(ctx context.Context, id int, deleteFiles bool) error {
	m, ok := a.Store.Movie(id)
	if !ok {
		return i18n.New("film not found")
	}
	if m.Download != nil && m.Download.Hash != "" {
		_ = a.Downloader().Remove(ctx, m.Download.Hash, true)
		a.abandon(*m.Download)
	}
	if deleteFiles && m.File != nil {
		a.removeFile(m.File, m.Subtitles)
		if m.File.TorrentHash != "" {
			_ = a.Downloader().Remove(ctx, m.File.TorrentHash, true)
		}
	}
	a.history(id, "deleted", "%s removed from the library", m.Title)
	return a.Store.DeleteMovie(id)
}

// CancelDownload removes the torrent and returns the film to "wanted".
func (a *App) CancelDownload(ctx context.Context, id int, blocklist bool) error {
	m, ok := a.Store.Movie(id)
	if !ok || m.Download == nil {
		return i18n.New("no download in progress")
	}
	a.cancelDownload(ctx, MovieRef(id), *m.Download, blocklist)
	return nil
}
