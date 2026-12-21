package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"cinearr/internal/backoff"
	"cinearr/internal/bt"
	"cinearr/internal/crossseed"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/torrent"
)

// The cross-seed (internal/crossseed): after the import of a download, the
// same release is looked for on the trackers the user ticked, and shared
// from the files already there, without ever downloading. While the option
// is off nothing here runs: no search, no file, no change in the torrent
// client. Only the cross-seeds added before keep following their source
// until it goes, without any new search.

// crossSeeds is the state of the cross-seed in the service.
type crossSeeds struct {
	mu      sync.Mutex
	st      *crossseed.State
	jobs    []csJob
	running bool
	limit   crossseed.Limiter
	missing map[string]int // hash → polls without it in the client
	backAt  time.Time      // last catch-up of the existing downloads
}

// csJob is a source to look for on the trackers.
type csJob struct {
	ref    Ref
	source string // info-hash of the torrent in the client
	origin string // indexer the source comes from (not searched), "" unknown
	// season and episode of a series: the episode, or the season (0)
	season, episode int
	manual          bool // the button of the page: searched even if searched lately
}

// crossState returns the records of the cross-seed (empty while it was
// never used: the file is only read, never created, here).
func (a *App) crossState() *crossseed.State {
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	if a.cs.st == nil {
		st, err := crossseed.Open(a.Store.Dir())
		if err != nil {
			a.Log.Printf("[cross-seed] %s not read: %v", crossseed.FileName, err)
		}
		a.cs.st = st
	}
	return a.cs.st
}

func (a *App) saveCrossState(st *crossseed.State) {
	if err := st.Save(); err != nil {
		a.Log.Printf("[cross-seed] %s not saved: %v", crossseed.FileName, err)
	}
}

// CrossSeedProblem tells why the cross-seed cannot run with the current
// settings ("" when it can): the import mode "move", or a client that
// cannot share existing data.
func (a *App) CrossSeedProblem() string {
	s := a.Store.Settings()
	switch {
	case s.ImportMode == "move":
		return i18n.T("The cross-seed needs the import mode Hard link or Copy.")
	case !dlclient.CanSeed(a.Downloader()):
		return i18n.Tf("%s cannot share the files of another torrent: the cross-seed is not available with it.", dlclient.Name(s.Client.Kind))
	}
	return ""
}

// crossSeedOn reports that the cross-seed is turned on and can run.
func (a *App) crossSeedOn() bool {
	if _, on := a.Store.Settings().CrossSeedOn(); !on {
		return false
	}
	return a.CrossSeedProblem() == ""
}

// crossSeedAfterImport looks for the torrent just imported on the other
// trackers, when the cross-seed is on.
func (a *App) crossSeedAfterImport(r Ref, hash, origin string, keys []model.EpisodeKey) {
	if hash == "" || !a.crossSeedOn() {
		return
	}
	j := csJob{ref: r, source: strings.ToUpper(hash), origin: origin}
	if len(keys) > 0 {
		j.season = keys[0].Season
		if len(keys) == 1 {
			j.episode = keys[0].Episode
		}
	}
	a.enqueueCrossSeed(j)
}

func (a *App) enqueueCrossSeed(j csJob) {
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	for _, q := range a.cs.jobs {
		if q.source == j.source && !j.manual {
			return
		}
	}
	a.cs.jobs = append(a.cs.jobs, j)
	if !a.cs.running {
		a.cs.running = true
		diag.Go("cross-seed", a.crossSeedLoop)
	}
}

// crossSeedLoop searches the sources one after the other.
func (a *App) crossSeedLoop() {
	for {
		a.cs.mu.Lock()
		if len(a.cs.jobs) == 0 {
			a.cs.running = false
			a.cs.mu.Unlock()
			return
		}
		j := a.cs.jobs[0]
		a.cs.jobs = a.cs.jobs[1:]
		a.cs.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		a.crossSeedJob(ctx, j)
		cancel()
	}
}

// waitForSearches lets the searches of films and episodes go first.
func (a *App) waitForSearches(ctx context.Context) {
	for {
		busy := false
		for _, m := range []map[int]string{a.Busy(), a.BusySeries()} {
			for _, task := range m {
				busy = busy || task == "search" || task == "grab"
			}
		}
		if !busy {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (a *App) csLimit(ctx context.Context, id string) error {
	a.cs.mu.Lock()
	if a.cs.limit.Every == 0 {
		a.cs.limit.Every = crossseed.Every
	}
	a.cs.mu.Unlock()
	return a.cs.limit.Wait(ctx, id)
}

// crossSeedJob searches one source on every indexer ticked, except the one
// it comes from, and adds at most one cross-seed per indexer.
func (a *App) crossSeedJob(ctx context.Context, j csJob) {
	set, on := a.Store.Settings().CrossSeedOn()
	if !on || a.CrossSeedProblem() != "" {
		return
	}
	dc := a.Downloader()
	seeder, _ := dc.(dlclient.Seeder)
	list, err := dc.Torrents(ctx, []string{j.source})
	if err != nil || len(list) == 0 || !list[0].Completed {
		return // removed since, or not complete
	}
	src := list[0]
	cf, err := dc.Files(ctx, j.source)
	if err != nil || len(cf) == 0 {
		return
	}
	files := make([]crossseed.File, len(cf))
	for i, f := range cf {
		files[i] = crossseed.File{Path: f.Path, Size: f.Size}
	}
	size := crossseed.Size(files)
	st := a.crossState()
	for _, cfg := range a.Store.Settings().Indexers {
		if !cfg.Enabled || !slices.Contains(set.Indexers, cfg.ID) || (j.origin != "" && cfg.Name == j.origin) {
			continue
		}
		if !j.manual && st.Searched(j.source, cfg.ID, time.Now()) {
			continue
		}
		a.waitForSearches(ctx)
		if a.csLimit(ctx, cfg.ID) != nil {
			return
		}
		rels := a.crossSearch(ctx, cfg, j)
		st.MarkSearched(j.source, cfg.ID, time.Now())
		a.saveCrossState(st)
		for _, rel := range rels {
			// the .torrent is only fetched for a size equal to the byte
			if rel.Size != size || rel.DownloadURL == "" || strings.EqualFold(rel.InfoHash, j.source) {
				continue
			}
			if a.crossCandidate(ctx, j, cfg, rel, src, files, seeder) {
				break
			}
		}
		if _, on := a.Store.Settings().CrossSeedOn(); !on {
			return // turned off meanwhile
		}
	}
}

// crossSearch searches the source on one indexer, as the automatic search
// does (the sites that keep failing are left alone).
func (a *App) crossSearch(ctx context.Context, cfg indexer.Config, j csJob) []model.Release {
	ctx = backoff.Automatic(ctx)
	cfgs := []indexer.Config{cfg}
	if j.ref.isSeries() {
		s, ok := a.Store.Series(j.ref.Series)
		if !ok {
			return nil
		}
		rels, _ := a.Indexer.SearchTV(ctx, cfgs, tvQuery(s, j.season, j.episode), nil)
		return rels
	}
	m, ok := a.Store.Movie(j.ref.Movie)
	if !ok {
		return nil
	}
	rels, _ := a.Indexer.SearchMovie(ctx, cfgs, indexer.MovieQuery{Title: m.Title, OriginalTitle: m.OriginalTitle,
		EnglishTitle: m.EnglishTitle, Year: m.Year, ImdbID: m.ImdbID, TmdbID: m.TmdbID}, nil)
	return rels
}

// crossCandidate tries one release: its .torrent is fetched, checked like
// any download, compared with the source and, when it matches, added to
// the client over the data of the source.
func (a *App) crossCandidate(ctx context.Context, j csJob, cfg indexer.Config, rel model.Release, src dlclient.Torrent,
	files []crossseed.File, seeder dlclient.Seeder) bool {
	debug := func(format string, args ...any) {
		if a.Store.Settings().Debug {
			a.Log.Printf("[cross-seed] "+format, args...)
		}
	}
	if a.csLimit(ctx, cfg.ID) != nil {
		return false
	}
	s, err := a.Indexer.Get(ctx, cfg)
	if err != nil {
		return false
	}
	res, err := s.Download(ctx, rel.DownloadURL)
	if err != nil || len(res.Torrent) == 0 {
		debug("%s: no .torrent file (%v)", rel.Title, err)
		return false
	}
	info, err := torrent.Parse(res.Torrent)
	if err != nil {
		return false
	}
	if rep := torrent.Inspect(info.Files, a.Store.Settings().RejectedExtensions); !rep.OK {
		debug("%s refused: %s", rel.Title, strings.Join(rep.Problems, " ; "))
		return false
	}
	m, err := bt.ParseTorrent(res.Torrent)
	if err != nil {
		return false
	}
	hash := m.HexHash()
	st := a.crossState()
	if hash == j.source || st.Has(hash) {
		return false
	}
	match := crossseed.Match(files, m)
	if !match.OK {
		debug("%s on %s: %s", rel.Title, cfg.Name, match.Reason)
		return false
	}
	saveDir := dlclient.RemoteDir(src.ContentPath) // as the client sees it
	req := dlclient.SeedRequest{File: res.Torrent, FileName: cleanFileName(rel.Title) + ".torrent", Hash: hash, SavePath: saveDir}
	if tag := indexerTag(cfg.Name, a.Indexer.IsPrivate(ctx, cfg)); tag != "" {
		req.Labels = []string{tag}
	}
	seed := crossseed.Seed{Hash: hash, Source: j.source, IndexerID: cfg.ID, Indexer: cfg.Name, Name: m.Name,
		Movie: j.ref.Movie, Series: j.ref.Series}
	if match.Renamed() {
		// the names the torrent expects, as hard links beside the data
		local := a.mapPath(saveDir)
		folder := cleanFileName(cfg.Name)
		seed.LinkDir = filepath.Join(local, "cross-seed", folder)
		links, err := makeLinks(seed.LinkDir, local, crossseed.Links(files, m))
		if err != nil {
			debug("%s on %s: hard links not made (%v)", rel.Title, cfg.Name, err)
			removeLinks(seed.LinkDir, links)
			return false
		}
		seed.Links = links
		req.SavePath = dlclient.JoinRemote(dlclient.JoinRemote(saveDir, "cross-seed"), folder)
	}
	err = seeder.SeedExisting(ctx, req)
	if err != nil {
		removeLinks(seed.LinkDir, seed.Links)
		switch {
		case errors.Is(err, dlclient.ErrIncomplete):
			a.recordFor(j.ref, "cross-seed", "Cross-seed abandoned on %s: different data", cfg.Name)
		case errors.Is(err, dlclient.ErrAlreadyThere):
		default:
			a.Log.Printf("[cross-seed] %s on %s: %v", rel.Title, cfg.Name, err)
		}
		return false
	}
	seed.Added = time.Now()
	st.Add(seed)
	a.saveCrossState(st)
	a.recordFor(j.ref, "cross-seed", "Cross-seed added on %s (%s)", cfg.Name, rel.Title)
	return true
}

// makeLinks makes in dir the hard links of pairs (path in dir, path in
// src). Nothing is overwritten; without a hard link (another disk), the
// candidate is left, with no copy.
func makeLinks(dir, src string, pairs [][2]string) ([]string, error) {
	var made []string
	for _, p := range pairs {
		dst := filepath.Join(dir, filepath.FromSlash(p[0]))
		if rel, err := filepath.Rel(dir, dst); err != nil || strings.HasPrefix(rel, "..") {
			return made, errors.New("path outside the folder of the links")
		}
		if _, err := os.Lstat(dst); err == nil {
			return made, errors.New("file already there: " + dst)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return made, err
		}
		if err := os.Link(filepath.Join(src, filepath.FromSlash(p[1])), dst); err != nil {
			return made, err
		}
		made = append(made, dst)
	}
	return made, nil
}

// removeLinks removes the hard links made for a cross-seed, then the
// folders left empty up to cross-seed/: only those, never another file.
func removeLinks(dir string, links []string) {
	if dir == "" {
		return
	}
	for _, l := range links {
		if rel, err := filepath.Rel(dir, l); err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if fi, err := os.Lstat(l); err == nil && fi.Mode().IsRegular() {
			_ = os.Remove(l)
		}
	}
	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, d := range dirs {
		_ = os.Remove(d) // only when empty
	}
	_ = os.Remove(filepath.Dir(dir)) // cross-seed/, when empty
}

// libraryHashes are the torrents of the library still seeding, with the
// film or series they belong to.
func (a *App) libraryHashes() map[string]Ref {
	out := map[string]Ref{}
	for _, m := range a.Store.Movies() {
		if m.File != nil && m.File.TorrentHash != "" {
			out[strings.ToUpper(m.File.TorrentHash)] = MovieRef(m.TmdbID)
		}
	}
	for _, s := range a.Store.AllSeries() {
		for e := range s.AllEpisodes() {
			if e.File != nil && e.File.TorrentHash != "" {
				out[strings.ToUpper(e.File.TorrentHash)] = SeriesRef(s.TmdbID)
			}
		}
	}
	return out
}

// followCrossSeeds removes the cross-seeds whose source went (end of its
// seeding, film or episode deleted or replaced, torrent removed), those
// whose data no longer check, and those removed from the client by the
// user. Without cross-seeds, nothing is asked to the client.
func (a *App) followCrossSeeds(ctx context.Context, dc dlclient.Client) {
	st := a.crossState()
	seeds := st.Seeds()
	if len(seeds) == 0 {
		return
	}
	var hashes []string
	for _, x := range seeds {
		hashes = append(hashes, x.Hash, x.Source)
	}
	list, err := dc.Torrents(ctx, hashes)
	if err != nil {
		return
	}
	by := map[string]dlclient.Torrent{}
	for _, t := range list {
		by[strings.ToUpper(t.Hash)] = t
	}
	library := a.libraryHashes()
	removeAfter := a.Store.Settings().RemoveAfterImport
	for _, x := range seeds {
		t, ok := by[strings.ToUpper(x.Hash)]
		src, srcOK := by[strings.ToUpper(x.Source)]
		_, inLibrary := library[strings.ToUpper(x.Source)]
		switch {
		case a.csGone(x.Hash, ok):
			a.dropCrossSeed(ctx, dc, x, false, "Cross-seed on %s removed from %s", x.Indexer, dc.Name())
		case !ok:
		case !inLibrary:
			a.dropCrossSeed(ctx, dc, x, true, "Cross-seed on %s removed with its source", x.Indexer)
		case a.csGone(x.Source, srcOK), srcOK && src.SeedingDone:
			a.dropCrossSeed(ctx, dc, x, true, "Cross-seed on %s removed with its source", x.Indexer)
		case !srcOK:
		case t.Status == "error" || t.Progress < 1 && (t.Status == "downloading" || t.Status == "stalled" || t.Status == "paused"):
			// its data no longer check: never completed from the peers
			a.dropCrossSeed(ctx, dc, x, true, "Cross-seed abandoned on %s: different data", x.Indexer)
		case removeAfter && t.SeedingDone:
			a.dropCrossSeed(ctx, dc, x, true, "Cross-seed on %s removed after seeding", x.Indexer)
		}
	}
}

// csGone reports a torrent missing from the client for about a minute.
func (a *App) csGone(hash string, present bool) bool {
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	h := strings.ToUpper(hash)
	if present {
		delete(a.cs.missing, h)
		return false
	}
	if a.cs.missing == nil {
		a.cs.missing = map[string]int{}
	}
	a.cs.missing[h]++
	if a.cs.missing[h] < 12 {
		return false
	}
	delete(a.cs.missing, h)
	return true
}

// dropCrossSeed removes a cross-seed: from the client when it is there
// (never with its data), its hard links, its record; the history says why.
func (a *App) dropCrossSeed(ctx context.Context, dc dlclient.Client, x crossseed.Seed, inClient bool, format string, args ...any) error {
	if inClient {
		if err := dc.Remove(ctx, x.Hash, false); err != nil {
			a.Log.Printf("[cross-seed] %s not removed: %v", x.Name, err)
			return err
		}
	}
	removeLinks(x.LinkDir, x.Links)
	st := a.crossState()
	if _, ok := st.Remove(x.Hash); ok {
		a.saveCrossState(st)
	}
	a.recordFor(seedRef(x), "cross-seed", format, args...)
	return nil
}

func seedRef(x crossseed.Seed) Ref {
	if x.Series != 0 {
		return SeriesRef(x.Series)
	}
	return MovieRef(x.Movie)
}

// CrossSeed is a cross-seed for the page of its film or series.
type CrossSeed struct {
	Hash    string    `json:"hash"`
	Indexer string    `json:"indexer"`
	Name    string    `json:"name"`
	Source  string    `json:"source"`
	State   string    `json:"state"`           // seeding, stopped, checking, missing
	Ratio   float64   `json:"ratio,omitempty"` // when the client tells it
	Added   time.Time `json:"added"`
}

// CrossSeedsOf lists the cross-seeds of a film or a series, with their
// state in the client.
func (a *App) CrossSeedsOf(ctx context.Context, r Ref) []CrossSeed {
	out := []CrossSeed{}
	var hashes []string
	for _, x := range a.crossState().Seeds() {
		if seedRef(x) == r {
			out = append(out, CrossSeed{Hash: x.Hash, Indexer: x.Indexer, Name: x.Name, Source: x.Source, Added: x.Added, State: "missing"})
			hashes = append(hashes, x.Hash)
		}
	}
	if len(out) == 0 {
		return out
	}
	list, _ := a.Downloader().Torrents(ctx, hashes)
	for i := range out {
		for _, t := range list {
			if strings.EqualFold(t.Hash, out[i].Hash) {
				out[i].State, out[i].Ratio = "seeding", t.Ratio
				switch {
				case t.Status == "queued":
					out[i].State = "checking"
				case t.SeedingDone || t.Status == "paused":
					out[i].State = "stopped"
				}
			}
		}
	}
	return out
}

// RemoveCrossSeed removes one cross-seed, without its data.
func (a *App) RemoveCrossSeed(ctx context.Context, hash string) error {
	for _, x := range a.crossState().Seeds() {
		if strings.EqualFold(x.Hash, hash) {
			return a.dropCrossSeed(ctx, a.Downloader(), x, true, "Cross-seed on %s removed", x.Indexer)
		}
	}
	return i18n.New("this cross-seed no longer exists")
}

// RemoveAllCrossSeeds removes every cross-seed (after the option is turned
// off), without their data, and returns how many went.
func (a *App) RemoveAllCrossSeeds(ctx context.Context) (int, error) {
	dc := a.Downloader()
	n := 0
	var last error
	for _, x := range a.crossState().Seeds() {
		if err := a.dropCrossSeed(ctx, dc, x, true, "Cross-seed on %s removed", x.Indexer); err != nil {
			last = err
			continue
		}
		n++
	}
	return n, last
}

// CrossSeedCount is the number of cross-seeds recorded.
func (a *App) CrossSeedCount() int { return len(a.crossState().Seeds()) }

// SearchCrossSeeds looks for the torrents of a film, or of a season of a
// series, on the trackers ticked, even when searched lately (the button of
// the page). It returns the number of torrents looked for.
func (a *App) SearchCrossSeeds(r Ref, season int) (int, error) {
	if _, on := a.Store.Settings().CrossSeedOn(); !on {
		return 0, i18n.New("the cross-seed is turned off")
	}
	if p := a.CrossSeedProblem(); p != "" {
		return 0, errors.New(p)
	}
	var jobs []csJob
	if !r.isSeries() {
		m, ok := a.Store.Movie(r.Movie)
		if ok && m.File != nil && m.File.TorrentHash != "" {
			jobs = append(jobs, csJob{ref: r, source: strings.ToUpper(m.File.TorrentHash), manual: true})
		}
	} else if s, ok := a.Store.Series(r.Series); ok {
		jobs = seasonJobs(s, season, true)
	}
	if len(jobs) == 0 {
		return 0, i18n.New("nothing to share: no file of the library is still seeding in the torrent client")
	}
	for _, j := range jobs {
		a.enqueueCrossSeed(j)
	}
	return len(jobs), nil
}

// seasonJobs are the torrents of the episodes of a season (every season
// for 0) still seeding: a season pack is searched as a season, a single
// episode as an episode.
func seasonJobs(s model.Series, season int, manual bool) []csJob {
	type src struct{ keys []model.EpisodeKey }
	by := map[string]*src{}
	for e := range s.AllEpisodes() {
		if e.File == nil || e.File.TorrentHash == "" || (season != 0 && e.Season != season) {
			continue
		}
		h := strings.ToUpper(e.File.TorrentHash)
		if by[h] == nil {
			by[h] = &src{}
		}
		by[h].keys = append(by[h].keys, model.EpisodeKey{Season: e.Season, Episode: e.Number})
	}
	var jobs []csJob
	for h, x := range by {
		j := csJob{ref: SeriesRef(s.TmdbID), source: h, season: x.keys[0].Season, manual: manual}
		if len(x.keys) == 1 {
			j.episode = x.keys[0].Episode
		}
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, k int) bool {
		return jobs[i].season < jobs[k].season || jobs[i].season == jobs[k].season && jobs[i].episode < jobs[k].episode
	})
	return jobs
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
	due := time.Since(a.cs.backAt) > 10*time.Minute
	if due {
		a.cs.backAt = time.Now()
	}
	idle := len(a.cs.jobs) == 0
	a.cs.mu.Unlock()
	if !due || !idle {
		return
	}
	type cand struct {
		j  csJob
		at time.Time
	}
	var cands []cand
	for _, m := range a.Store.Movies() {
		if m.File != nil && m.File.TorrentHash != "" {
			cands = append(cands, cand{csJob{ref: MovieRef(m.TmdbID), source: strings.ToUpper(m.File.TorrentHash)}, m.File.Imported})
		}
	}
	for _, s := range a.Store.AllSeries() {
		for _, j := range seasonJobs(s, 0, false) {
			var at time.Time
			for e := range s.AllEpisodes() {
				if e.File != nil && strings.EqualFold(e.File.TorrentHash, j.source) && e.File.Imported.After(at) {
					at = e.File.Imported
				}
			}
			cands = append(cands, cand{j, at})
		}
	}
	sort.Slice(cands, func(i, k int) bool { return cands[i].at.After(cands[k].at) })
	st := a.crossState()
	now := time.Now()
	var todo []csJob
	for _, c := range cands {
		for _, id := range set.Indexers {
			if !st.Searched(c.j.source, id, now) {
				todo = append(todo, c.j)
				break
			}
		}
	}
	n := st.TakeBackfill(len(todo), now)
	if n == 0 {
		return
	}
	a.saveCrossState(st)
	for _, j := range todo[:n] {
		a.enqueueCrossSeed(j)
	}
}
