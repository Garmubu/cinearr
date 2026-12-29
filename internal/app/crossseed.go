package app

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"cinearr/internal/backoff"
	"cinearr/internal/bt"
	"cinearr/internal/crossseed"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/store"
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
	reports *crossseed.Reports
	jobs    []csJob
	current *csJob // the source being searched
	running bool
	limit   crossseed.Limiter
	missing map[string]int // hash → polls without it in the client
	backAt  time.Time      // last catch-up of the existing downloads
	retryAt time.Time      // last look at the searches to make again
}

// csJob is a source to look for on the trackers.
type csJob struct {
	ref    Ref
	source string // info-hash of the torrent in the client
	origin string // indexer the source comes from (not searched), "" unknown
	// season and episode of a series: the episode, or the season (0)
	season, episode int
	kind            string // what started the search ("" the import)
	// again are the indexers whose search failed, when it is made again:
	// only those are asked.
	again []string
}

// manual: started from the page, the source is searched even if it was
// lately.
func (j csJob) manual() bool { return j.kind == crossseed.KindManual && j.again == nil }

// crossState returns the records of the cross-seed (empty while it was
// never used: the file is only read, never created, here).
func (a *App) crossState() *crossseed.State {
	a.cs.mu.Lock()
	defer a.cs.mu.Unlock()
	if a.cs.st == nil {
		st, _ := crossseed.Open(a.Store.Dir())
		a.ReportRecovery(st.Recovered)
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
		if q.source == j.source && !j.manual() {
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
		a.cs.jobs, a.cs.current = a.cs.jobs[1:], &j
		a.cs.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		a.crossSeedJob(ctx, j)
		cancel()
		a.cs.mu.Lock()
		a.cs.current = nil
		a.cs.mu.Unlock()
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
// it comes from, adds at most one cross-seed per indexer, and reports what
// each of them gave.
func (a *App) crossSeedJob(ctx context.Context, j csJob) {
	set, on := a.Store.Settings().CrossSeedOn()
	if !on || a.CrossSeedProblem() != "" {
		return
	}
	title, ok := a.refTitle(j.ref)
	if !ok { // deleted since
		a.crossReports().Forget(j.source, "")
		return
	}
	rep := crossseed.Report{Source: j.source, Kind: cmp.Or(j.kind, crossseed.KindImport), Movie: j.ref.Movie, Series: j.ref.Series,
		Season: j.season, Episode: j.episode, Title: title}
	a.crossSearchAll(ctx, j, set, &rep)
	a.fileCrossReport(j, rep)
}

// crossSearchAll fills the report rep of the source: why it could not be
// searched, or the result of each indexer ticked.
func (a *App) crossSearchAll(ctx context.Context, j csJob, set store.CrossSeedSettings, rep *crossseed.Report) {
	var ticked []indexer.Config
	for _, cfg := range a.Store.Settings().Indexers {
		if slices.Contains(set.Indexers, cfg.ID) && (j.again == nil || slices.Contains(j.again, cfg.ID)) {
			ticked = append(ticked, cfg)
		}
	}
	if len(ticked) == 0 {
		rep.Reason = crossseed.NoTracker
		return
	}
	dc := a.Downloader()
	seeder, _ := dc.(dlclient.Seeder)
	list, err := dc.Torrents(ctx, []string{j.source})
	switch {
	case err != nil:
		rep.Reason, rep.Detail = crossseed.Unreachable, reportText(err)
	case len(list) == 0:
		rep.Reason = crossseed.Absent
	case !list[0].Completed:
		rep.Reason = crossseed.Incomplete
	case list[0].SeedingDone: // a cross-seed would go at once with it
		rep.Reason = crossseed.Stopped
	}
	if rep.Reason != "" {
		return
	}
	src := csSource{Torrent: list[0]}
	cf, err := dc.Files(ctx, j.source)
	if err != nil {
		rep.Reason, rep.Detail = crossseed.Unreachable, reportText(err)
		return
	}
	if len(cf) == 0 {
		rep.Reason = crossseed.Incomplete
		return
	}
	for _, f := range cf {
		src.files = append(src.files, crossseed.File{Path: f.Path, Size: f.Size})
	}
	st := a.crossState()
	for _, cfg := range ticked {
		tr := crossseed.TrackerReport{IndexerID: cfg.ID, Indexer: cfg.Name}
		at := st.SearchedAt(j.source, cfg.ID, time.Now())
		switch {
		case !cfg.Enabled:
			tr.Outcome = crossseed.Disabled
		case j.origin != "" && cfg.Name == j.origin:
			tr.Outcome = crossseed.Origin
		case !j.manual() && !at.IsZero():
			tr.Outcome, tr.Searched = crossseed.Recent, at
		default:
			a.crossTracker(ctx, j, cfg, src, seeder, &tr)
		}
		rep.Trackers = append(rep.Trackers, tr)
		if _, on := a.Store.Settings().CrossSeedOn(); !on {
			return // turned off meanwhile
		}
	}
}

// csSource is the torrent searched, with its files.
type csSource struct {
	dlclient.Torrent
	files []crossseed.File
}

// crossTracker searches the source on one indexer and tries the releases of
// the same size, until one is added. A search that fails is not recorded as
// made: it is planned again.
func (a *App) crossTracker(ctx context.Context, j csJob, cfg indexer.Config, src csSource, seeder dlclient.Seeder, tr *crossseed.TrackerReport) {
	a.waitForSearches(ctx)
	err := a.csLimit(ctx, cfg.ID)
	var rels []model.Release
	if err == nil {
		rels, err = a.crossSearch(ctx, cfg, j)
	}
	if err != nil {
		tr.Outcome, tr.NextTry = crossseed.Failed, a.retryLater(j, cfg.ID)
		tr.Detail = strings.TrimPrefix(reportText(err), cfg.Name+": ")
		return
	}
	st := a.crossState()
	st.MarkSearched(j.source, cfg.ID, time.Now())
	a.saveCrossState(st)
	a.crossReports().Forget(j.source, cfg.ID)
	size := crossseed.Size(src.files)
	tr.Outcome, tr.Count = crossseed.NoResult, len(rels)
	for _, rel := range rels {
		tr.Better(crossseed.Sizes, "")
		switch {
		case rel.InfoHash != "" && strings.EqualFold(rel.InfoHash, j.source):
			tr.Better(crossseed.Present, "")
			continue
		case rel.Size != size: // the .torrent is only fetched for a size equal to the byte
			continue
		case rel.DownloadURL == "":
			tr.Better(crossseed.Fetch, "")
			continue
		}
		outcome, detail := a.crossCandidate(ctx, j, cfg, rel, src, seeder)
		tr.Better(outcome, detail)
		if outcome == crossseed.Added {
			return
		}
	}
}

// crossSearch searches the source on one indexer, as the automatic search
// does (the sites that keep failing are left alone).
func (a *App) crossSearch(ctx context.Context, cfg indexer.Config, j csJob) ([]model.Release, error) {
	ctx = backoff.Automatic(ctx)
	cfgs := []indexer.Config{cfg}
	var rels []model.Release
	var results []indexer.IndexerResult
	if j.ref.isSeries() {
		s, ok := a.Store.Series(j.ref.Series)
		if !ok {
			return nil, errNotInLibrary
		}
		rels, results = a.Indexer.SearchTV(ctx, cfgs, tvQuery(s, j.season, j.episode), nil)
	} else {
		m, ok := a.Store.Movie(j.ref.Movie)
		if !ok {
			return nil, errNotInLibrary
		}
		rels, results = a.Indexer.SearchMovie(ctx, cfgs, indexer.MovieQuery{Title: m.Title, OriginalTitle: m.OriginalTitle,
			EnglishTitle: m.EnglishTitle, Year: m.Year, ImdbID: m.ImdbID, TmdbID: m.TmdbID}, nil)
	}
	for _, r := range results {
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
	}
	return rels, nil
}

var errNotInLibrary = errors.New("no longer in the library")

// crossCandidate tries one release: its .torrent is fetched, checked like
// any download, compared with the source and, when it matches, added to
// the client over the data of the source. It returns how far it went.
func (a *App) crossCandidate(ctx context.Context, j csJob, cfg indexer.Config, rel model.Release, src csSource,
	seeder dlclient.Seeder) (outcome, detail string) {
	debug := func(format string, args ...any) {
		if a.Store.Settings().Debug {
			a.Log.Printf("[cross-seed] "+format, args...)
		}
	}
	data, err := a.crossFetch(ctx, cfg, rel)
	if err != nil {
		debug("%s: no .torrent file (%v)", rel.Title, err)
		return crossseed.Fetch, reportText(err)
	}
	info, err := torrent.Parse(data)
	if err != nil {
		return crossseed.Fetch, reportText(err)
	}
	if rep := torrent.Inspect(info.Files, a.Store.Settings().RejectedExtensions); !rep.OK {
		problems := strings.Join(rep.Problems, " ; ")
		debug("%s refused: %s", rel.Title, problems)
		return crossseed.Unsafe, problems
	}
	m, err := bt.ParseTorrent(data)
	if err != nil {
		return crossseed.Fetch, reportText(err)
	}
	hash := m.HexHash()
	st := a.crossState()
	if hash == j.source || st.Has(hash) {
		return crossseed.Present, ""
	}
	match := crossseed.Match(src.files, m)
	if !match.OK {
		debug("%s on %s: %s", rel.Title, cfg.Name, match.Reason)
		return crossseed.Files, ""
	}
	saveDir := dlclient.RemoteDir(src.ContentPath) // as the client sees it
	req := dlclient.SeedRequest{File: data, FileName: cleanFileName(rel.Title) + ".torrent", Hash: hash, SavePath: saveDir}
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
		links, err := makeLinks(seed.LinkDir, local, crossseed.Links(src.files, m))
		if err != nil {
			debug("%s on %s: hard links not made (%v)", rel.Title, cfg.Name, err)
			removeLinks(seed.LinkDir, links)
			if errors.Is(err, syscall.EXDEV) {
				return crossseed.NoLinks, "" // another disk: the text says it
			}
			if le := (*os.LinkError)(nil); errors.As(err, &le) {
				err = le.Err // without the paths
			}
			return crossseed.NoLinks, reportText(err)
		}
		seed.Links = links
		req.SavePath = dlclient.JoinRemote(dlclient.JoinRemote(saveDir, "cross-seed"), folder)
	}
	if err := seeder.SeedExisting(ctx, req); err != nil {
		removeLinks(seed.LinkDir, seed.Links)
		switch {
		case errors.Is(err, dlclient.ErrIncomplete):
			a.recordFor(j.ref, "cross-seed", "Cross-seed abandoned on %s: different data", cfg.Name)
			return crossseed.Data, ""
		case errors.Is(err, dlclient.ErrAlreadyThere):
			return crossseed.Present, ""
		}
		a.Log.Printf("[cross-seed] %s on %s: %v", rel.Title, cfg.Name, err)
		return crossseed.Client, reportText(err)
	}
	seed.Added = time.Now()
	st.Add(seed)
	a.saveCrossState(st)
	a.recordFor(j.ref, "cross-seed", "Cross-seed added on %s (%s)", cfg.Name, rel.Title)
	return crossseed.Added, ""
}

// crossFetch fetches the .torrent file of a release.
func (a *App) crossFetch(ctx context.Context, cfg indexer.Config, rel model.Release) ([]byte, error) {
	if err := a.csLimit(ctx, cfg.ID); err != nil {
		return nil, err
	}
	s, err := a.Indexer.Get(ctx, cfg)
	if err != nil {
		return nil, err
	}
	res, err := s.Download(ctx, rel.DownloadURL)
	if err != nil {
		return nil, err
	}
	if len(res.Torrent) == 0 {
		return nil, i18n.New("the site gives a magnet link instead of a .torrent file")
	}
	return res.Torrent, nil
}

// makeLinks makes in dir the hard links of pairs (path in dir, path in
// src). Nothing is overwritten; without a hard link (another disk), the
// candidate is left, with no copy.
func makeLinks(dir, src string, pairs [][2]string) ([]string, error) {
	var made []string
	for _, p := range pairs {
		dst := filepath.Join(dir, filepath.FromSlash(p[0]))
		if rel, err := filepath.Rel(dir, dst); err != nil || strings.HasPrefix(rel, "..") {
			return made, i18n.New("path outside the folder of the links")
		}
		if _, err := os.Lstat(dst); err == nil {
			return made, i18n.New("a file with this name is already there")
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
	State   string    `json:"state"`           // seeding, stopped, checking, missing, tracker (it answers an error)
	Error   string    `json:"error,omitempty"` // what the tracker answers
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
	dc := a.Downloader()
	list, _ := dc.Torrents(ctx, hashes)
	for i := range out {
		for _, t := range list {
			if strings.EqualFold(t.Hash, out[i].Hash) {
				out[i].State, out[i].Ratio = "seeding", max(t.Ratio, 0)
				switch {
				case t.Status == "queued":
					out[i].State = "checking"
				case t.SeedingDone || t.Status == "paused":
					out[i].State = "stopped"
				}
			}
		}
	}
	askTrackers(ctx, dc, out)
	return out
}

// askTrackers looks at the trackers of the cross-seeds that are seeding: a
// client goes on seeding a torrent its tracker refuses (client not allowed,
// account…), though nobody hears of it there. A client that does not answer
// changes nothing.
func askTrackers(ctx context.Context, dc dlclient.Client, seeds []CrossSeed) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4) // a series may have many
	for i := range seeds {
		x := &seeds[i]
		if x.State != "seeding" {
			continue
		}
		wg.Add(1)
		diag.Go("trackers of the cross-seeds", func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			list, err := dc.Trackers(ctx, x.Hash)
			if err != nil {
				return
			}
			if refused, message := trackersRefuse(list); refused {
				x.State, x.Error = "tracker", message
			}
		})
	}
	wg.Wait()
}

// trackersRefuse reports that every tracker of a torrent answers an error
// (or nothing), and the first message.
func trackersRefuse(list []dlclient.Tracker) (refused bool, message string) {
	for _, t := range list {
		switch t.Status {
		case dlclient.TrackerUnused: // the DHT
		case dlclient.TrackerError:
			refused, message = true, cmp.Or(message, t.Message)
		default: // working, or not known yet
			return false, ""
		}
	}
	return refused, message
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

// crossSeedable reports that the file of a film or an episode is one of the files
// of a torrent still seeding: one extracted from archives is not.
func crossSeedable(f *model.MovieFile) bool {
	return f != nil && f.TorrentHash != "" && !f.Archived
}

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
		if ok && crossSeedable(m.File) {
			jobs = append(jobs, csJob{ref: r, source: strings.ToUpper(m.File.TorrentHash), kind: crossseed.KindManual})
		}
	} else if s, ok := a.Store.Series(r.Series); ok {
		jobs = seasonJobs(s, season, crossseed.KindManual)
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
func seasonJobs(s model.Series, season int, kind string) []csJob {
	var jobs []csJob
	for _, t := range seasonTorrents(s, season) {
		if t.archived {
			continue
		}
		j := csJob{ref: SeriesRef(s.TmdbID), source: t.hash, season: t.keys[0].Season, kind: kind}
		if len(t.keys) == 1 {
			j.episode = t.keys[0].Episode
		}
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, k int) bool {
		return jobs[i].season < jobs[k].season || jobs[i].season == jobs[k].season && jobs[i].episode < jobs[k].episode
	})
	return jobs
}

// episodesTorrent is a torrent with the episodes of the library that come
// from it.
type episodesTorrent struct {
	hash     string
	keys     []model.EpisodeKey
	archived bool // it holds them in archives
}

// seasonTorrents lists the torrents the episodes of a season (every season
// for 0) come from.
func seasonTorrents(s model.Series, season int) []episodesTorrent {
	var out []episodesTorrent
	at := map[string]int{}
	for e := range s.AllEpisodes() {
		if e.File == nil || e.File.TorrentHash == "" || (season != 0 && e.Season != season) {
			continue
		}
		h := strings.ToUpper(e.File.TorrentHash)
		i, ok := at[h]
		if !ok {
			i = len(out)
			at[h] = i
			out = append(out, episodesTorrent{hash: h, archived: e.File.Archived})
		}
		out[i].keys = append(out[i].keys, model.EpisodeKey{Season: e.Season, Episode: e.Number})
	}
	return out
}
