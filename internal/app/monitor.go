package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/torrent"
)

// Monitoring of the torrent client, shared by films and series (Radarr's
// and Sonarr's download client polling).

// followed is a download of a film or a series being followed.
type followed struct {
	ref      Ref
	dl       model.Download
	episodes []model.EpisodeKey // those a download of a series covers
}

// syncDownloads polls the torrent client: progress, safety check of magnet
// content once its metadata is known, errors, torrents removed by the user,
// import, and the optional removal of torrents that finished seeding.
func (a *App) syncDownloads(ctx context.Context) {
	s := a.Store.Settings()
	if !s.SetupDone {
		return
	}
	var list []followed
	seeding := map[string]Ref{} // imported torrents still seeding
	for _, m := range a.Store.Movies() {
		if m.Download != nil && m.Download.Hash != "" {
			list = append(list, followed{ref: MovieRef(m.TmdbID), dl: *m.Download})
		}
		if s.RemoveAfterImport && m.File != nil && m.File.TorrentHash != "" {
			seeding[strings.ToUpper(m.File.TorrentHash)] = MovieRef(m.TmdbID)
		}
	}
	for _, x := range a.Store.AllSeries() {
		for _, d := range x.Downloads {
			if d.Hash != "" {
				list = append(list, followed{ref: SeriesRef(x.TmdbID), dl: d.Download, episodes: d.Episodes})
			}
		}
		if !s.RemoveAfterImport {
			continue
		}
		for e := range x.AllEpisodes() {
			if e.File != nil && e.File.TorrentHash != "" {
				seeding[strings.ToUpper(e.File.TorrentHash)] = SeriesRef(x.TmdbID)
			}
		}
	}
	dc := a.Downloader()
	a.followCrossSeeds(ctx, dc) // nothing asked while there is no cross-seed
	if len(list)+len(seeding) == 0 {
		a.probe(ctx, dc)
		return
	}

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	hashes := make([]string, 0, len(list)+len(seeding))
	for _, f := range list {
		hashes = append(hashes, f.dl.Hash)
	}
	for h := range seeding {
		hashes = append(hashes, h)
	}
	torrents, err := dc.Torrents(cctx, hashes)
	a.mu.Lock()
	a.lastSync, a.syncError = time.Now(), errString(err)
	a.mu.Unlock()
	if err != nil {
		return
	}
	byHash := map[string]dlclient.Torrent{}
	for _, t := range torrents {
		byHash[strings.ToUpper(t.Hash)] = t
	}
	for _, f := range list {
		a.syncDownload(cctx, dc, byHash, f)
	}
	a.cleanSeeding(cctx, dc, byHash, seeding)
}

// probe checks the client every minute (and right after its settings
// change) while nothing is followed, so the status shown stays true.
func (a *App) probe(ctx context.Context, dc dlclient.Client) {
	a.mu.Lock()
	due := time.Since(a.lastProbe) > time.Minute || a.probeKey != a.dcKey
	key := a.dcKey
	a.mu.Unlock()
	if !due {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := dc.Test(cctx)
	a.mu.Lock()
	a.lastProbe, a.probeKey = time.Now(), key
	a.lastSync, a.syncError = time.Now(), errString(err)
	a.mu.Unlock()
}

// gone reports that a followed torrent was removed by the user: it has been
// missing from the client for about a minute (12 polls).
func (a *App) gone(hash string, present bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if present {
		delete(a.missing, hash)
		return false
	}
	a.missing[hash]++
	if a.missing[hash] < 12 {
		return false
	}
	delete(a.missing, hash)
	return true
}

// importDue lets the import of a complete torrent run at most every five
// minutes: a failed import is retried once the user fixed a folder or a path
// mapping, not on every poll.
func (a *App) importDue(hash string, complete bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !complete {
		delete(a.imported, hash)
		return false
	}
	if last, ok := a.imported[hash]; ok && time.Since(last) < 5*time.Minute {
		return false
	}
	a.imported[hash] = time.Now()
	return true
}

// importLater leaves alone a download whose import ended with err, when its archive
// is to blame, until its client downloads it again or Cinearr is restarted: it may
// be extracted for a long time before it proves damaged.
func (a *App) importLater(hash string, err error) {
	if !errors.As(err, new(badArchive)) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.imported[strings.ToUpper(hash)] = time.Now().AddDate(1, 0, 0)
}

// checkContent inspects the file list of a magnet download once the client
// knows it. checked is false while the list is not available yet.
func checkContent(ctx context.Context, dc dlclient.Client, hash string, rejected []string) (rep torrent.Report, checked bool) {
	files, err := dc.Files(ctx, hash)
	if err != nil || len(files) == 0 {
		return rep, false
	}
	tf := make([]torrent.File, 0, len(files))
	for _, f := range files {
		tf = append(tf, torrent.File{Path: f.Path, Size: f.Size})
	}
	return torrent.Inspect(tf, rejected), true
}

func clientError(dc dlclient.Client, t dlclient.Torrent) string {
	msg := t.Message
	if msg == "" {
		msg = t.State
	}
	return i18n.Tf("%s reports an error (%s)", dc.Name(), msg)
}

func progress(d *model.Download, t dlclient.Torrent) {
	d.Progress, d.State, d.ETA, d.DlSpeed, d.Seeds = t.Progress, t.Status, t.ETA, t.DlSpeed, t.Seeds
	d.Peers, d.SwarmSeeds, d.SwarmPeers = told(t.Peers), told(t.SwarmSeeds), told(t.SwarmPeers)
	d.UpSpeed, d.Uploaded, d.Ratio = told(t.UpSpeed), told(t.Uploaded), told(t.Ratio)
	if t.Size > 0 {
		d.Size = t.Size
	}
}

// told is a value the torrent client gives, nil when it does not.
func told[T int | int64 | float64](v T) *T {
	if v < 0 {
		return nil
	}
	return &v
}

// syncDownload follows one download: progress, content check, error,
// removal by the user, and the import once it is complete.
func (a *App) syncDownload(ctx context.Context, dc dlclient.Client, byHash map[string]dlclient.Torrent, f followed) {
	h := strings.ToUpper(f.dl.Hash)
	t, ok := byHash[h]
	importing := a.isImporting(h)
	if !importing && len(movedVideos(f.dl)) > 0 {
		// interrupted once files had left the download: the torrent may be in
		// error, or no longer there
		if t.Hash = h; a.importDue(h, true) {
			a.startImport(f, h, t)
		}
		return
	}
	if !importing && a.gone(h, ok) {
		a.forgetDownload(f.ref, f.dl, dc.Name())
		return
	}
	if !ok {
		return
	}
	checked, archived := f.dl.Checked, false
	if !checked && t.Status != "metadata" {
		var rep torrent.Report
		if rep, checked = checkContent(ctx, dc, h, a.Store.Settings().RejectedExtensions); checked && !rep.OK {
			_ = dc.Remove(ctx, h, true)
			a.failDownload(f.ref, f.dl, f.episodes, i18n.Tf("dangerous or suspicious content: %s", strings.Join(rep.Problems, " ; ")), true)
			return
		}
		archived = rep.Archived
	}
	a.updateDownload(f.ref, h, func(d *model.Download) {
		progress(d, t)
		d.Checked, d.Archived = d.Checked || checked, d.Archived || archived
	})
	switch {
	case importing: // its end decides
	case t.Status == "error":
		a.failDownload(f.ref, f.dl, f.episodes, clientError(dc, t), false)
	case checked && a.importDue(h, t.Completed):
		a.startImport(f, h, t)
	}
}

// updateDownload changes the download hash of a film or a series.
func (a *App) updateDownload(r Ref, hash string, fn func(*model.Download)) {
	if r.isSeries() {
		a.Store.UpdateSeries(r.Series, func(s *model.Series) {
			if d := s.DownloadByHash(hash); d != nil {
				fn(&d.Download)
			}
		})
		return
	}
	a.Store.UpdateMovie(r.Movie, func(m *model.Movie) {
		if m.Download != nil {
			fn(m.Download)
		}
	})
}

// startImport marks a complete download as being imported and imports it
// in the background.
func (a *App) startImport(f followed, hash string, t dlclient.Torrent) {
	if !f.ref.isSeries() {
		a.runImport(f.ref, hash, func() { a.importDownload(context.Background(), f.ref.Movie, t) })
		return
	}
	a.runImport(f.ref, hash, func() { a.importSeriesDownload(context.Background(), f.ref.Series, hash, t) })
}

// runImport runs the import of the download hash of r, unless it is already
// running. Whether one runs is only known here, never read from the library,
// where an import that a stop of Cinearr interrupted is still noted.
func (a *App) runImport(r Ref, hash string, run func()) {
	a.mu.Lock()
	running := a.importing[hash]
	a.importing[hash] = true
	a.mu.Unlock()
	if running {
		return
	}
	a.markImporting(r, hash)
	diag.Go("import of "+r.String(), func() {
		defer func() {
			a.importAgain(r, hash) // when it ended on an unexpected error
			a.mu.Lock()
			delete(a.importing, hash)
			a.mu.Unlock()
		}()
		run()
	})
}

func (a *App) isImporting(hash string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.importing[strings.ToUpper(hash)]
}

// markImporting shows the download hash of r as being imported.
func (a *App) markImporting(r Ref, hash string) {
	if !r.isSeries() {
		a.Store.UpdateMovie(r.Movie, func(m *model.Movie) {
			if m.Download != nil {
				m.Status = model.StatusImporting
			}
		})
		return
	}
	a.Store.UpdateSeries(r.Series, func(s *model.Series) {
		d := s.DownloadByHash(hash)
		if d == nil {
			return
		}
		d.Importing = true
		for _, k := range d.Episodes {
			if e := s.Episode(k.Season, k.Episode); e != nil && strings.EqualFold(e.DownloadHash, hash) {
				e.Status = model.StatusImporting
			}
		}
	})
}

// importAgain gives back to the monitoring the download hash of r ("" for all
// of them) when it is still shown as being imported: its import stopped before
// the end.
func (a *App) importAgain(r Ref, hash string) {
	// what the download becomes, or without one what the file tells
	status := func(followed bool, file *model.MovieFile) string {
		switch {
		case followed:
			return model.StatusDownloading
		case file != nil:
			return model.StatusAvailable
		}
		return model.StatusWanted
	}
	if !r.isSeries() {
		a.Store.UpdateMovie(r.Movie, func(m *model.Movie) {
			if m.Download != nil {
				m.Download.Extracting = false
			}
			if m.Status == model.StatusImporting {
				m.Status = status(m.Download != nil, m.File)
			}
		})
		return
	}
	is := func(h string) bool { return hash == "" || strings.EqualFold(h, hash) }
	a.Store.UpdateSeries(r.Series, func(s *model.Series) {
		for i := range s.Downloads {
			if is(s.Downloads[i].Hash) {
				s.Downloads[i].Importing, s.Downloads[i].Extracting = false, false
			}
		}
		for e := range s.AllEpisodes() {
			if e.Status == model.StatusImporting && is(e.DownloadHash) {
				e.Status = status(s.DownloadByHash(e.DownloadHash) != nil, e.File)
			}
		}
	})
}

// resumeImports is called when Cinearr starts, while no import runs: those
// that a stop interrupted are done again.
func (a *App) resumeImports() {
	for _, m := range a.Store.Movies() {
		a.importAgain(MovieRef(m.TmdbID), "")
	}
	for _, s := range a.Store.AllSeries() {
		a.importAgain(SeriesRef(s.TmdbID), "")
	}
}

// cleanSeeding removes from the client the imported torrents that finished
// seeding, when "remove after seeding" is on. The library files are hard
// links or copies: removing the torrent data does not touch them.
func (a *App) cleanSeeding(ctx context.Context, dc dlclient.Client, byHash map[string]dlclient.Torrent, seeding map[string]Ref) {
	for h, owner := range seeding {
		t, ok := byHash[h]
		if ok && !t.SeedingDone {
			continue
		}
		if ok {
			if err := dc.Remove(ctx, t.Hash, true); err != nil {
				continue
			}
			a.recordFor(owner, "cleanup", "Torrent removed from %s after seeding", dc.Name())
		}
		// removed (by us, or by the user): the files no longer seed
		if !owner.isSeries() {
			a.Store.UpdateMovie(owner.Movie, func(m *model.Movie) {
				if m.File != nil {
					m.File.TorrentHash = ""
				}
			})
			continue
		}
		a.Store.UpdateSeries(owner.Series, func(s *model.Series) {
			for e := range s.AllEpisodes() {
				if e.File != nil && strings.EqualFold(e.File.TorrentHash, h) {
					e.File.TorrentHash = ""
				}
			}
		})
	}
}
