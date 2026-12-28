package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"cinearr/internal/backoff"
	"cinearr/internal/decision"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
)

// Series: searches, grabs and downloads of episodes (Sonarr).

func tvQuery(s model.Series, season, episode int) indexer.TVQuery {
	q := indexer.TVQuery{Title: s.Title, OriginalTitle: s.OriginalTitle, EnglishTitle: s.EnglishTitle, ImdbID: s.ImdbID,
		TvdbID: s.TvdbID, TmdbID: s.TmdbID, Season: season, Episode: episode}
	if episode > 0 && s.Numbered() {
		q.RomajiTitle, q.Number = s.RomajiTitle, s.EpisodeNumber(model.EpisodeKey{Season: season, Episode: episode})
	}
	return q
}

func (a *App) seriesFreeSpace() int64 {
	s := a.Store.Settings()
	if s.SeriesPath != "" {
		return usableSpace(s.SeriesPath, s.MinFreeSpaceMB)
	}
	return 0
}

// SearchEpisodeReleases is the manual search for one episode, or for a
// whole season when episode is 0 (season packs and single episodes).
// progress, when not nil, receives the releases evaluated so far each time
// an indexer answers.
func (a *App) SearchEpisodeReleases(ctx context.Context, id, season, episode int, progress func(SearchProgress)) (*SearchResult, error) {
	s, ok := a.Store.Series(id)
	if !ok {
		return nil, i18n.New("series not found")
	}
	enabled, err := a.enabledIndexers()
	if err != nil {
		return nil, err
	}
	var wanted []model.EpisodeKey
	var searched model.EpisodeKey
	if episode > 0 {
		if s.Episode(season, episode) == nil {
			return nil, i18n.New("episode not found")
		}
		searched = model.EpisodeKey{Season: season, Episode: episode}
		wanted = []model.EpisodeKey{searched}
	} else {
		se := s.SeasonByNumber(season)
		if se == nil {
			return nil, i18n.New("season not found")
		}
		// every aired episode: those already downloaded are then judged
		// as upgrades
		for _, e := range se.Episodes {
			if e.File != nil || e.Aired(time.Now()) {
				wanted = append(wanted, model.EpisodeKey{Season: season, Episode: e.Number})
			}
		}
	}
	profile := a.Store.Settings().Profile
	ectx := decision.EpisodeContext{Series: s, Wanted: wanted, Searched: searched, Blocklist: a.Store.Blocklist(), FreeSpace: a.seriesFreeSpace()}
	evaluate := func(rels []model.Release) []decision.Decision { return decision.EvaluateEpisodes(rels, profile, ectx) }
	rels, results := a.Indexer.SearchTV(ctx, enabled, tvQuery(s, season, episode), progressOf(progress, evaluate))
	return &SearchResult{Decisions: evaluate(rels), Indexers: results}, nil
}

// AutoSearchEpisodes finds and grabs releases for the selected episodes
// (Sonarr's episode and season searches): a season search when every
// missing aired episode of a season is selected, then one search per
// episode still missing.
func (a *App) AutoSearchEpisodes(ctx context.Context, id int, keys []model.EpisodeKey) error {
	if !a.setSeriesBusy(id, "search") {
		return i18n.New("a search is already running for this series")
	}
	defer a.setSeriesBusy(id, "")
	ctx = backoff.Automatic(ctx) // indexers that keep failing are left alone
	s, ok := a.Store.Series(id)
	if !ok {
		return i18n.New("series not found")
	}
	now := time.Now()
	want := map[model.EpisodeKey]bool{}
	for _, k := range keys {
		e := s.Episode(k.Season, k.Episode)
		if e == nil || e.DownloadHash != "" {
			continue
		}
		want[k] = true
	}
	if len(want) == 0 {
		return i18n.New("no episode to search (already downloading?)")
	}
	a.Store.UpdateSeries(id, func(x *model.Series) {
		for k := range want {
			if e := x.Episode(k.Season, k.Episode); e != nil {
				if e.File == nil {
					e.Status = model.StatusWanted
				}
				e.StatusMessage = ""
			}
		}
	})
	enabled, err := a.enabledIndexers()
	if err != nil {
		return err
	}
	p := a.Store.Settings().Profile
	block := a.Store.Blocklist()
	free := a.seriesFreeSpace()
	grabbed := map[model.EpisodeKey]bool{}
	examined := 0
	var lastErr error

	process := func(ds []decision.Decision) {
		for _, d := range ds {
			if !d.Approved {
				continue
			}
			overlap := false
			for _, k := range d.Covered {
				if grabbed[k] {
					overlap = true
				}
			}
			if overlap || len(d.Covered) == 0 {
				continue
			}
			if err := a.grabSeries(ctx, id, d.Release, d.Covered, d.Label, d); err != nil {
				lastErr = err
				a.seriesHistory(id, "warning", "Failed with %s: %v", d.Release.Title, err)
				continue
			}
			for _, k := range d.Covered {
				grabbed[k] = true
			}
		}
	}

	// group by season
	bySeason := map[int][]model.EpisodeKey{}
	for _, k := range slices.SortedFunc(maps.Keys(want), model.CompareEpisodes) {
		bySeason[k.Season] = append(bySeason[k.Season], k)
	}
	for _, n := range slices.Sorted(maps.Keys(bySeason)) {
		ks := bySeason[n]
		se := s.SeasonByNumber(n)
		missing := 0
		for _, e := range se.Episodes {
			if e.File == nil && e.Aired(now) {
				missing++
			}
		}
		if n > 0 && len(ks) >= 2 && len(ks) >= missing {
			rels, res := a.Indexer.SearchTV(ctx, enabled, tvQuery(s, n, 0), nil)
			examined += countResults(res)
			process(decision.EvaluateEpisodes(rels, p, decision.EpisodeContext{Series: s, Wanted: ks, Blocklist: block, FreeSpace: free, Now: now}))
		}
		for _, k := range ks {
			if grabbed[k] || ctx.Err() != nil {
				continue
			}
			rels, res := a.Indexer.SearchTV(ctx, enabled, tvQuery(s, k.Season, k.Episode), nil)
			examined += countResults(res)
			// a release found here may also cover other selected episodes
			process(decision.EvaluateEpisodes(rels, p, decision.EpisodeContext{Series: s, Wanted: remaining(ks, grabbed), Searched: k, Blocklist: block, FreeSpace: free, Now: now}))
		}
	}

	var notFound []model.EpisodeKey
	for k := range want {
		if !grabbed[k] {
			notFound = append(notFound, k)
		}
	}
	if len(notFound) > 0 {
		msg := i18n.Tf("No acceptable release (%d results examined)", examined)
		a.Store.UpdateSeries(id, func(x *model.Series) {
			for _, k := range notFound {
				if e := x.Episode(k.Season, k.Episode); e != nil && e.DownloadHash == "" {
					e.StatusMessage = msg
				}
			}
		})
	}
	switch {
	case len(grabbed) == 0 && lastErr != nil:
		return lastErr
	case len(grabbed) == 0:
		return i18n.Errorf("no acceptable release for %s (%d results)", s.Title, examined)
	case len(notFound) > 0:
		a.seriesHistory(id, "warning", "%s: %d episodes found, %d without an acceptable release", s.Title, len(grabbed), len(notFound))
	}
	return nil
}

// single returns the only episode of keys, zero when there are several.
func single(keys []model.EpisodeKey) model.EpisodeKey {
	if len(keys) == 1 {
		return keys[0]
	}
	return model.EpisodeKey{}
}

func remaining(ks []model.EpisodeKey, grabbed map[model.EpisodeKey]bool) []model.EpisodeKey {
	var out []model.EpisodeKey
	for _, k := range ks {
		if !grabbed[k] {
			out = append(out, k)
		}
	}
	return out
}

// GrabEpisodes sends a release chosen in the manual search. keys are the
// episodes the search was for; the release keeps the ones it contains, or all
// of them when its name does not tell.
func (a *App) GrabEpisodes(ctx context.Context, id int, rel model.Release, keys []model.EpisodeKey) error {
	if !a.setSeriesBusy(id, "grab") {
		return i18n.New("an operation is already running for this series")
	}
	defer a.setSeriesBusy(id, "")
	s, ok := a.Store.Series(id)
	if !ok {
		return i18n.New("series not found")
	}
	ds := decision.EvaluateEpisodes([]model.Release{rel}, a.Store.Settings().Profile, decision.EpisodeContext{Series: s, Wanted: keys, Searched: single(keys)})
	d := ds[0]
	covered := d.Covered
	if len(covered) == 0 {
		// forced: take every episode of the series the release contains
		for e := range s.AllEpisodes() {
			k := model.EpisodeKey{Season: e.Season, Episode: e.Number}
			if d.Episode == nil && slices.Contains(keys, k) ||
				d.Episode != nil && d.Episode.Covers(e.Season, e.Number) && (e.Season > 0 || d.Episode.Special) {
				covered = append(covered, k)
			}
		}
	}
	if len(covered) == 0 {
		return i18n.New("this release does not contain any episode of the series")
	}
	return a.grabSeries(ctx, id, rel, covered, d.Label, decision.Decision{})
}

func (a *App) grabSeries(ctx context.Context, id int, rel model.Release, covered []model.EpisodeKey, label string, d decision.Decision) error {
	s, ok := a.Store.Series(id)
	if !ok {
		return i18n.New("series not found")
	}
	dl, err := a.send(ctx, SeriesRef(id), rel)
	if err != nil {
		return err
	}
	if label == "" {
		label = episodeLabel(covered)
	}
	a.Store.UpdateSeries(id, func(x *model.Series) {
		// a torrent already followed (same hash) is replaced
		x.Downloads = append(withoutDownload(x.Downloads, dl.Hash), model.SeriesDownload{Download: *dl, Episodes: covered, Label: label})
		for _, k := range covered {
			if e := x.Episode(k.Season, k.Episode); e != nil {
				e.DownloadHash = dl.Hash
				e.Status = model.StatusDownloading
				e.StatusMessage = ""
			}
		}
	})
	a.seriesHistory(id, "grabbed", "%s (%s) sent to %s from %s%s", rel.Title, s.Title+" "+label, a.Downloader().Name(), rel.Indexer, grabDetail(d))
	return nil
}

// episodeLabel describes a set of episodes: S02E01, S02E01-E03, S02 (3).
func episodeLabel(keys []model.EpisodeKey) string {
	if len(keys) == 0 {
		return ""
	}
	ks := slices.SortedFunc(slices.Values(keys), model.CompareEpisodes)
	first, last := ks[0], ks[len(ks)-1]
	if len(ks) == 1 {
		return fmt.Sprintf("S%02dE%02d", first.Season, first.Episode)
	}
	if first.Season == last.Season {
		if last.Episode-first.Episode == len(ks)-1 {
			return fmt.Sprintf("S%02dE%02d-E%02d", first.Season, first.Episode, last.Episode)
		}
		return fmt.Sprintf("S%02d (%d)", first.Season, len(ks))
	}
	return fmt.Sprintf("S%02d-S%02d (%d)", first.Season, last.Season, len(ks))
}

// CancelSeriesDownload removes a torrent of the series; its episodes go
// back to "wanted".
func (a *App) CancelSeriesDownload(ctx context.Context, id int, hash string, blocklist bool) error {
	s, ok := a.Store.Series(id)
	if !ok {
		return i18n.New("series not found")
	}
	d := s.DownloadByHash(hash)
	if d == nil {
		return i18n.New("no download in progress")
	}
	a.cancelDownload(ctx, SeriesRef(id), d.Download, blocklist)
	return nil
}

// dropSeriesDownload forgets a download and gives its episodes status
// (unless they have a file).
func (a *App) dropSeriesDownload(id int, hash, status, msg string) {
	a.Store.UpdateSeries(id, func(x *model.Series) {
		x.Downloads = withoutDownload(x.Downloads, hash)
		for e := range x.AllEpisodes() {
			if !strings.EqualFold(e.DownloadHash, hash) {
				continue
			}
			e.DownloadHash = ""
			if e.File != nil {
				e.Status = model.StatusAvailable
				e.StatusMessage = ""
			} else {
				e.Status = status
				e.StatusMessage = msg
			}
		}
	})
}

// withoutDownload returns the downloads except the one with hash.
func withoutDownload(list []model.SeriesDownload, hash string) []model.SeriesDownload {
	keep := make([]model.SeriesDownload, 0, len(list))
	for _, d := range list {
		if !strings.EqualFold(d.Hash, hash) {
			keep = append(keep, d)
		}
	}
	return keep
}
