package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
)

// Ref points to a film or a series of the library and, for the subtitles
// and the playback, to one episode of the series. Downloads, blocklist
// entries and history events belong to a film or a series: the code shared
// by both works on a Ref.
type Ref struct {
	Movie           int // TMDB id of the film
	Series          int // TMDB id of the series
	Season, Episode int // the episode, for the subtitles and the playback
}

// MovieRef is the Ref of a film.
func MovieRef(id int) Ref { return Ref{Movie: id} }

// SeriesRef is the Ref of a series.
func SeriesRef(id int) Ref { return Ref{Series: id} }

// EpisodeRef is the Ref of an episode of a series.
func EpisodeRef(id, season, episode int) Ref {
	return Ref{Series: id, Season: season, Episode: episode}
}

func (r Ref) isSeries() bool { return r.Series != 0 }

// String names r in the log.
func (r Ref) String() string {
	switch {
	case !r.isSeries():
		return fmt.Sprintf("film %d", r.Movie)
	case r.Season == 0 && r.Episode == 0:
		return fmt.Sprintf("series %d", r.Series)
	}
	return fmt.Sprintf("series %d S%02dE%02d", r.Series, r.Season, r.Episode)
}

// tag labels its torrents in the torrent client.
func (r Ref) tag() string {
	if r.isSeries() {
		return fmt.Sprintf("cinearr-tv-%d", r.Series)
	}
	return fmt.Sprintf("cinearr-%d", r.Movie)
}

// blockEntry is a blocklist entry for a release of r.
func (r Ref) blockEntry(title, hash, indexer, reason string) model.BlocklistEntry {
	return model.BlocklistEntry{TmdbID: r.Movie, SeriesID: r.Series, Title: title, Hash: hash, Indexer: indexer, Reason: reason}
}

// recordFor adds an event of r to the history (format is translated).
func (a *App) recordFor(r Ref, kind, format string, args ...any) {
	a.record(model.HistoryEvent{TmdbID: r.Movie, SeriesID: r.Series, Kind: kind}, format, args...)
}

// blocklisted reports whether a release (its hash) is on the blocklist of
// r, or on the blocklist of every title (an entry without film or series).
func (a *App) blocklisted(r Ref, hash string) bool {
	if hash == "" {
		return false
	}
	for _, b := range a.Store.Blocklist() {
		if !strings.EqualFold(b.Hash, hash) {
			continue
		}
		if (b.TmdbID == 0 && b.SeriesID == 0) || (b.TmdbID == r.Movie && b.SeriesID == r.Series) {
			return true
		}
	}
	return false
}

// grabDetail ends the history line of an automatic grab: the quality and
// the sources of the release chosen (empty for a release chosen by hand).
func grabDetail(d decision.Decision) string {
	if d.Release.Title == "" {
		return ""
	}
	return fmt.Sprintf(" — %s, %d sources", d.Quality.Name, d.Release.Seeders)
}

// download returns the download hash of r.
func (a *App) download(r Ref, hash string) (model.Download, bool) {
	if r.isSeries() {
		s, _ := a.Store.Series(r.Series)
		if d := s.DownloadByHash(hash); d != nil {
			return d.Download, true
		}
	} else if m, _ := a.Store.Movie(r.Movie); m.Download != nil && strings.EqualFold(m.Download.Hash, hash) {
		return *m.Download, true
	}
	return model.Download{}, false
}

// dropDownload forgets the download hash of r. The film, or the episodes
// the download covered, get status and msg, or "available" when they have
// a file.
func (a *App) dropDownload(r Ref, hash, status, msg string) {
	if d, ok := a.download(r, hash); ok {
		a.abandon(d)
	}
	if r.isSeries() {
		a.dropSeriesDownload(r.Series, hash, status, msg)
		return
	}
	a.Store.UpdateMovie(r.Movie, func(mv *model.Movie) {
		mv.Download = nil
		mv.Status = status
		if mv.File != nil {
			mv.Status = model.StatusAvailable
		}
		mv.StatusMessage = msg
	})
}

// forgetDownload drops a download that vanished from the torrent client.
func (a *App) forgetDownload(r Ref, d model.Download, client string) {
	a.mu.Lock()
	delete(a.missing, strings.ToUpper(d.Hash))
	a.mu.Unlock()
	a.dropDownload(r, d.Hash, model.StatusWanted, "")
	a.recordFor(r, "removed", "%s: torrent deleted from %s, download dropped", d.ReleaseTitle, client)
}

// cancelDownload removes a torrent the user cancelled, optionally puts
// the release on the blocklist, and gives the film or the episodes back to
// "wanted".
func (a *App) cancelDownload(ctx context.Context, r Ref, d model.Download, blocklist bool) {
	_ = a.Downloader().Remove(ctx, d.Hash, true)
	if blocklist {
		_ = a.Store.AddBlocklist(r.blockEntry(d.ReleaseTitle, d.Hash, d.Indexer, i18n.T("removed manually")))
	}
	a.dropDownload(r, d.Hash, model.StatusWanted, "")
	a.recordFor(r, "cancelled", "Download of %s cancelled", d.ReleaseTitle)
}

// failDownload marks a download as failed and blocklists its release and,
// with auto-grab on, looks for another release (failed download handling).
// episodes are those the download of a series covers.
func (a *App) failDownload(r Ref, d model.Download, episodes []model.EpisodeKey, reason string, dangerous bool) {
	_ = a.Store.AddBlocklist(r.blockEntry(d.ReleaseTitle, d.Hash, d.Indexer, reason))
	a.dropDownload(r, d.Hash, model.StatusFailed, reason)
	kind := "failed"
	if dangerous {
		kind = "blocked"
	}
	a.recordFor(r, kind, "%s: %s", d.ReleaseTitle, reason)
	if !a.Store.Settings().AutoGrab {
		return
	}
	diag.Go("new search after a failure", func() {
		timeout := 3 * time.Minute
		if r.isSeries() {
			timeout = 5 * time.Minute // one search per episode
		}
		c, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var err error
		if r.isSeries() {
			err = a.AutoSearchEpisodes(c, r.Series, episodes)
		} else {
			err = a.AutoSearch(c, r.Movie)
		}
		if err != nil {
			a.Log.Printf("new search after a failure (%s): %v", r, err)
		}
	})
}
