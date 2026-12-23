package app

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/crossseed"
	"cinearr/internal/diag"
	"cinearr/internal/model"
)

// The activity of the cross-seed: the reports of its searches, those made
// again after a failure, the catch-up of the existing downloads and the
// titles concerned.

// crossSeedTick is the pause between two rounds of the catch-up, and
// between two searches made again.
const crossSeedTick = 10 * time.Minute

// reportText is an error as a report keeps it: no link, no secret, short.
func reportText(err error) string {
	const most = 300
	r := []rune(diag.RedactLinks(err.Error()))
	if len(r) > most {
		return string(r[:most]) + "…"
	}
	return string(r)
}

// refTitle is the title of a film, with its year, or of a series; false
// when it is no longer in the library.
func (a *App) refTitle(r Ref) (string, bool) {
	if r.isSeries() {
		s, ok := a.Store.Series(r.Series)
		return s.Title, ok
	}
	m, ok := a.Store.Movie(r.Movie)
	return movieLabel(m), ok
}

// movieLabel is the title of a film with its year.
func movieLabel(m model.Movie) string {
	if m.Year == 0 {
		return m.Title
	}
	return m.Title + " (" + strconv.Itoa(m.Year) + ")"
}

// crossReports returns the reports of the searches (only read here: the
// file is made by the first search).
func (a *App) crossReports() *crossseed.Reports {
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	if a.cs.reports == nil {
		r, err := crossseed.OpenReports(a.Store.Dir())
		if err != nil {
			a.Log.Printf("[cross-seed] %s not read: %v", crossseed.ReportsFile, err)
		}
		a.cs.reports = r
	}
	return a.cs.reports
}

func (a *App) saveCrossReports(r *crossseed.Reports) {
	if err := r.Save(); err != nil {
		a.Log.Printf("[cross-seed] %s not saved: %v", crossseed.ReportsFile, err)
	}
}

// fileCrossReport keeps the report of a search. A search made again
// completes the report of the first one.
func (a *App) fileCrossReport(j csJob, rep crossseed.Report) {
	r := a.crossReports()
	rep.Date = time.Now()
	switch {
	case j.again == nil:
		r.Add(rep)
	case rep.Reason == "":
		r.Merge(rep)
	case rep.Reason == crossseed.Unreachable:
		for _, id := range j.again {
			a.retryLater(j, id)
		}
	default: // the source went: nothing to search again
		r.Forget(j.source, "")
	}
	a.saveCrossReports(r)
}

// retryLater plans a search that failed again on the indexer id, once the
// pause of a site that keeps failing is over, and returns when.
func (a *App) retryLater(j csJob, id string) time.Time {
	st, _ := a.Indexer.Status.Paused(id)
	return a.crossReports().Retry(crossseed.Retry{Source: j.source, IndexerID: id, Kind: j.kind, Movie: j.ref.Movie,
		Series: j.ref.Series, Season: j.season, Episode: j.episode, Origin: j.origin}, time.Now(), st.PausedUntil)
}

// crossSeedDue reports, every crossSeedTick, that a round may start; last
// is the time of the last one.
func (a *App) crossSeedDue(last *time.Time) bool {
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	if time.Since(*last) < crossSeedTick {
		return false
	}
	*last = time.Now()
	return true
}

// retryCrossSeeds makes one of the searches that failed again, every ten
// minutes, when its time has come and its site is not paused. They are not
// counted in the catch-up of the day.
func (a *App) retryCrossSeeds() {
	set, on := a.Store.Settings().CrossSeedOn()
	if !on || a.CrossSeedProblem() != "" || !a.crossSeedDue(&a.cs.retryAt) {
		return
	}
	r := a.crossReports()
	now := time.Now()
	enabled := map[string]bool{}
	for _, cfg := range a.Store.Settings().Indexers {
		enabled[cfg.ID] = cfg.Enabled
	}
	var j csJob
	for _, x := range r.Retries() {
		on, known := enabled[x.IndexerID]
		if !known || !slices.Contains(set.Indexers, x.IndexerID) {
			r.Forget(x.Source, x.IndexerID) // no longer ticked
			continue
		}
		if _, paused := a.Indexer.Status.Paused(x.IndexerID); !on || paused || x.At.After(now) {
			continue
		}
		if j.source == "" {
			j = csJob{ref: Ref{Movie: x.Movie, Series: x.Series}, source: x.Source, origin: x.Origin,
				season: x.Season, episode: x.Episode, kind: x.Kind}
		}
		if x.Source == j.source {
			j.again = append(j.again, x.IndexerID)
		}
	}
	if j.source != "" {
		a.enqueueCrossSeed(j)
	}
}

// backfillCrossSeeds puts in the queue, every ten minutes, the torrents of
// the library imported before not yet looked for, the most recent first,
// at most crossseed.BackfillPerDay a day. Only with the option and its
// catch-up turned on.
func (a *App) backfillCrossSeeds() {
	set, on := a.Store.Settings().CrossSeedOn()
	if !on || !set.Backfill || a.CrossSeedProblem() != "" {
		return
	}
	a.cs.mu.Lock()
	idle := len(a.cs.jobs) == 0
	a.cs.mu.Unlock()
	if !idle || !a.crossSeedDue(&a.cs.backAt) {
		return
	}
	type cand struct {
		j  csJob
		at time.Time
	}
	var cands []cand
	for _, m := range a.Store.Movies() {
		if m.File != nil && m.File.TorrentHash != "" {
			cands = append(cands, cand{csJob{ref: MovieRef(m.TmdbID), source: strings.ToUpper(m.File.TorrentHash), kind: crossseed.KindCatchUp}, m.File.Imported})
		}
	}
	for _, s := range a.Store.AllSeries() {
		for _, j := range seasonJobs(s, 0, crossseed.KindCatchUp) {
			var at time.Time
			for e := range s.AllEpisodes() {
				if e.File != nil && strings.EqualFold(e.File.TorrentHash, j.source) && e.File.Imported.After(at) {
					at = e.File.Imported
				}
			}
			cands = append(cands, cand{j, at})
		}
	}
	cands = slices.DeleteFunc(cands, func(c cand) bool { return !a.toCatchUp(c.j.source, set.Indexers) })
	if len(cands) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	seeding, err := a.seedingSources(ctx)
	if err != nil {
		return // the client does not answer: at the next round
	}
	cands = slices.DeleteFunc(cands, func(c cand) bool { return !seeding[c.j.source] })
	sort.Slice(cands, func(i, k int) bool { return cands[i].at.After(cands[k].at) })
	st := a.crossState()
	n := st.TakeBackfill(len(cands), time.Now())
	if n == 0 {
		return
	}
	a.saveCrossState(st)
	for _, c := range cands[:n] {
		a.enqueueCrossSeed(c.j)
	}
}

// toCatchUp reports a source not yet searched on one of the indexers
// ticked, leaving out those turned off or paused after failures, and the
// searches already planned again.
func (a *App) toCatchUp(source string, ticked []string) bool {
	st, r, now := a.crossState(), a.crossReports(), time.Now()
	for _, cfg := range a.Store.Settings().Indexers {
		if !cfg.Enabled || !slices.Contains(ticked, cfg.ID) || st.Searched(source, cfg.ID, now) || r.Retrying(source, cfg.ID) {
			continue
		}
		if _, paused := a.Indexer.Status.Paused(cfg.ID); !paused {
			return true
		}
	}
	return false
}

// seedingSources are the torrents of the library still seeding in the
// client, the sources of the cross-seed.
func (a *App) seedingSources(ctx context.Context) (map[string]bool, error) {
	var hashes []string
	for h := range a.libraryHashes() {
		hashes = append(hashes, h)
	}
	out := map[string]bool{}
	dc := a.Downloader()
	for part := range slices.Chunk(hashes, 100) { // the hashes go in an address for some clients
		list, err := dc.Torrents(ctx, part)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			if t.Completed && !t.SeedingDone {
				out[strings.ToUpper(t.Hash)] = true
			}
		}
	}
	return out, nil
}

// CrossSeedScope counts the films and the episodes of the library that the
// cross-seed can share (downloaded by Cinearr and still seeding), and the
// others.
type CrossSeedScope struct {
	Movies        int `json:"movies"`
	OtherMovies   int `json:"otherMovies"`
	Episodes      int `json:"episodes"`
	OtherEpisodes int `json:"otherEpisodes"`
}

// CrossSeedScope returns the titles concerned by the cross-seed.
func (a *App) CrossSeedScope(ctx context.Context) (CrossSeedScope, error) {
	var out CrossSeedScope
	seeding, err := a.seedingSources(ctx)
	if err != nil {
		return out, err
	}
	count := func(f *model.MovieFile, yes, no *int) {
		switch {
		case f == nil:
		case seeding[strings.ToUpper(f.TorrentHash)]:
			*yes++
		default:
			*no++
		}
	}
	for _, m := range a.Store.Movies() {
		count(m.File, &out.Movies, &out.OtherMovies)
	}
	for _, s := range a.Store.AllSeries() {
		for e := range s.AllEpisodes() {
			count(e.File, &out.Episodes, &out.OtherEpisodes)
		}
	}
	return out, nil
}

// CrossSeedActivity is what the cross-seed does and did.
type CrossSeedActivity struct {
	Running bool               `json:"running"`
	Waiting int                `json:"waiting"`
	Reports []crossseed.Report `json:"reports"`
}

// CrossSeedActivity returns the searches of the cross-seed.
func (a *App) CrossSeedActivity() CrossSeedActivity {
	out := CrossSeedActivity{Reports: a.crossReports().List()}
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	out.Running, out.Waiting = a.cs.current != nil, len(a.cs.jobs)
	return out
}

// CrossSeedReports returns the reports of the searches started from the
// page of r, and whether one is running or waiting.
func (a *App) CrossSeedReports(r Ref) (reports []crossseed.Report, searching bool) {
	a.cs.mu.Lock()
	for _, j := range a.cs.jobs {
		searching = searching || j.ref == r
	}
	searching = searching || a.cs.current != nil && a.cs.current.ref == r
	a.cs.mu.Unlock()
	reports = []crossseed.Report{}
	for _, x := range a.crossReports().List() {
		if x.Kind == crossseed.KindManual && x.Movie == r.Movie && x.Series == r.Series {
			reports = append(reports, x)
		}
	}
	return reports, searching
}
