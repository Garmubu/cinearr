// Package app wires the services together: library, searches, grabs,
// download monitoring, import, subtitles and playback.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cinearr/internal/bt"
	"cinearr/internal/bt/mse"
	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/player"
	"cinearr/internal/proxy"
	"cinearr/internal/store"
	"cinearr/internal/subtitles"
	"cinearr/internal/tmdb"
)

// App is the application service.
type App struct {
	Store   *store.Store
	Indexer *indexer.Manager
	Log     *log.Logger
	// Notify shows a notification of the system; nil when it shows none (see
	// announce).
	Notify func(Notification)

	mu              sync.Mutex
	dc              dlclient.Client
	dcKey           string
	engine          *bt.Session // the integrated torrent client, once chosen
	tm              *tmdb.Client
	tmKey           string
	discover        *tmdb.Discover
	subProvs        []subtitles.Provider
	subKey          string
	busy            map[int]string       // movie id -> running task
	busySeries      map[int]string       // series id -> running task
	missing         map[string]int       // torrent hash -> consecutive polls not found
	imported        map[string]time.Time // torrent hash -> last import attempt
	importing       map[string]bool      // torrent hash -> an import is running
	lastSync        time.Time
	syncError       string
	lastProbe       time.Time // last connection check while idle
	lastSeriesCheck time.Time
	lastListCheck   time.Time
	listRuns        map[string]*listRun // import lists being read, by id
	fileImport      *ListInfo           // last file imported
	lastRecycle     time.Time           // last cleanup of the recycle bins
	meta            MetadataReport      // reload of the pages after a language change
	metaAgain       bool
	scan            ScanReport             // last library scan
	scanning        sync.Mutex             // held while the library is read, whole or not
	folders         map[string]os.FileInfo // the library folders, seen with something in them
	own             ownFiles
	tv              television    // cast.go
	second          time.Duration // of the watch of the library and of the televisions
	startScan       bool          // the scan of the launch is done
	probeKey        string
	cs              crossSeeds        // the cross-seed (crossseed.go), idle while it is off
	playings        map[*playing]bool // open in the Cinearr player
	following       sync.WaitGroup    // their goroutines
}

// New creates the service.
func New(st *store.Store, logger *log.Logger) *App {
	proxy.Set(st.Settings().Proxy)
	// a path of "Other player" that is in fact a player of the list (left
	// by an older version) is removed, so the field starts empty
	if s := st.Settings(); s.Player.Path != "" {
		if own := player.OwnPath(s.Player.Kind, s.Player.Path, st.Dir()); own != s.Player.Path {
			s.Player.Path = own
			if err := st.SaveSettings(s); err != nil {
				logger.Printf("[player] settings not saved: %v", err)
			}
		}
	}
	return &App{
		Store:      st,
		Indexer:    indexer.NewManager(indexer.NewRepository(st.Dir())),
		Log:        logger,
		busy:       map[int]string{},
		busySeries: map[int]string{},
		missing:    map[string]int{},
		imported:   map[string]time.Time{},
		importing:  map[string]bool{},
		playings:   map[*playing]bool{},
		folders:    map[string]os.FileInfo{},
		second:     time.Second,
		// in a folder of its own: the backups do not need it
		discover: tmdb.NewDiscover(filepath.Join(st.Dir(), "cache", "discover.json"), logger.Printf),
	}
}

// ForgetState drops what the service remembers of the configuration before
// a reset: the report of the last library scan (it named the old folders),
// the download polling counters, the pauses of the sources and the reload
// of the pages. The caches of clients follow the new settings by themselves.
func (a *App) ForgetState(indexers []string) {
	a.mu.Lock()
	if !a.scan.Running {
		a.scan = ScanReport{}
	}
	a.meta = MetadataReport{}
	a.metaAgain = false
	a.missing = map[string]int{}
	a.imported = map[string]time.Time{}
	a.syncError = ""
	a.mu.Unlock()
	for _, id := range indexers {
		a.Indexer.Forget(id)
	}
	for name := range subtitles.Pauses.All() {
		subtitles.Pauses.OK(name)
	}
}

// Downloader returns the torrent client built from the current settings.
// The integrated client is started the first time it is the one chosen.
func (a *App) Downloader() dlclient.Client {
	st := a.Store.Settings()
	s := st.Client
	key := fmt.Sprintf("%+v", s)
	var cfg bt.Config
	if s.Kind == dlclient.Builtin {
		cfg = engineConfig(st)
		key += fmt.Sprintf("|%+v", cfg)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dc == nil || a.dcKey != key {
		if s.Kind == dlclient.Builtin {
			e := a.engineLocked()
			e.Configure(cfg)
			started := e.Started()
			if err := e.Start(); err != nil {
				a.Log.Printf("[bt] not started: %v", err)
			}
			if !started {
				a.ReportRecovery(e.Recovered())
			}
			a.dc = dlclient.NewBuiltin(e, s, a.keepFile)
		} else {
			if a.engine != nil {
				a.engine.LeaveRouter() // its torrents go on, without a port opened for them
			}
			a.dc = dlclient.New(s)
		}
		a.dcKey = key
	}
	return a.dc
}

// engineConfig is the configuration of the integrated client from the
// settings: its port, limits, seeding rules and, when chosen, the proxy.
func engineConfig(st store.Settings) bt.Config {
	c := st.Client
	cfg := bt.Config{Port: c.Port, DownLimit: int64(max(c.DownLimit, 0)) << 10, UpLimit: int64(max(c.UpLimit, 0)) << 10,
		MaxPeers: 50, RatioLimit: c.RatioLimit, DHT: !c.NoDHT, UTP: !c.NoUTP, PortMap: !c.NoPortMap}
	if cfg.Port <= 0 {
		cfg.Port = dlclient.DefaultPort
	}
	switch c.Encryption {
	case dlclient.EncryptionRequired:
		cfg.Encryption = mse.Required
	case dlclient.EncryptionOff:
		cfg.Encryption = mse.Disabled
	}
	if c.RatioLimit == -2 { // "setting of the client": a ratio of 1
		cfg.RatioLimit = 1
	}
	if c.SeedingTimeLimit > 0 {
		cfg.SeedTime = time.Duration(c.SeedingTimeLimit) * time.Minute
	}
	if st.Proxy.Torrents && st.Proxy.URL() != nil {
		cfg.Proxy = st.Proxy
	}
	return cfg
}

func (a *App) engineLocked() *bt.Session {
	if a.engine == nil {
		a.engine = bt.NewSession(filepath.Join(a.Store.Dir(), "torrents"), a.Log.Printf)
		a.engine.Protected = a.keepFile
	}
	return a.engine
}

// Engine returns the integrated client (nil until it is chosen).
func (a *App) Engine() *bt.Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.engine
}

// TestClient tests the settings of a torrent client before they are saved.
func (a *App) TestClient(ctx context.Context, s dlclient.Settings) (dlclient.Client, dlclient.TestResult, error) {
	var c dlclient.Client
	if s.Kind == dlclient.Builtin {
		a.mu.Lock()
		c = dlclient.NewBuiltin(a.engineLocked(), s, a.keepFile)
		a.mu.Unlock()
	} else {
		c = dlclient.New(s)
	}
	res, err := c.Test(ctx)
	return c, res, err
}

// Close stops the work in progress and the integrated client, if it runs:
// the trackers are told and the state of its torrents is saved.
func (a *App) Close() {
	_ = a.Store.Flush() // first: Cinearr may be stopped before the rest is done
	a.discover.Close()
	a.StopCast()
	a.stopFollowing()
	if e := a.Engine(); e != nil {
		e.Close()
	}
}

// TMDB returns a client built from the current settings.
func (a *App) TMDB() *tmdb.Client {
	s := a.Store.Settings()
	key := fmt.Sprintf("%s|%s|%v", s.TMDBKey, s.Language, s.IncludeAdult)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tm == nil || a.tmKey != key {
		a.tm = tmdb.New(s.TMDBKey, s.Language).ShowAdult(s.IncludeAdult)
		a.tmKey = key
	}
	return a.tm
}

// Discover gives the rows of the Discover page.
func (a *App) Discover() *tmdb.Discover { return a.discover }

// SubtitleProviders returns the configured providers.
func (a *App) SubtitleProviders() []subtitles.Provider {
	cfgs := a.Store.Settings().Subtitles.Providers
	b, _ := json.Marshal(cfgs)
	key := string(b) + "|" + subtitles.BuiltinOpenSubtitlesKey
	a.mu.Lock()
	defer a.mu.Unlock()
	// providers are kept between searches (OpenSubtitles keeps its login)
	if a.subKey != key {
		a.subProvs, _ = subtitles.Build(cfgs)
		a.subKey = key
	}
	return a.subProvs
}

// SubtitleSetupProblem explains why no subtitle provider can be used.
func SubtitleSetupProblem(s store.SubtitleSettings) string {
	provs, errs := subtitles.Build(s.Providers)
	if len(provs) > 0 {
		return ""
	}
	if len(errs) > 0 {
		return errs[0].Error()
	}
	return i18n.T("No subtitle provider enabled: add one in Settings › Subtitles.")
}

// KeyProblem is a key provided with Cinearr that its service no longer
// accepts, while the user has not entered a key of their own.
type KeyProblem struct {
	Service string `json:"service"` // TMDB or OpenSubtitles.com
	Message string `json:"message"`
	Tab     string `json:"tab"` // settings tab where the user enters their key
}

// KeyProblems lists the built-in keys refused by their service.
func KeyProblems(s store.Settings) []KeyProblem {
	out := []KeyProblem{}
	if strings.TrimSpace(s.TMDBKey) == "" && tmdb.BuiltinRefused() {
		out = append(out, KeyProblem{"TMDB", tmdb.ErrBuiltinRefused.Error(), "general"})
	}
	if subtitles.BuiltinKeyRefused() {
		for _, p := range s.Subtitles.Providers {
			if p.ID == "opensubtitles" && p.Enabled && strings.TrimSpace(p.Settings["apiKey"]) == "" {
				out = append(out, KeyProblem{"OpenSubtitles.com", subtitles.ErrBuiltinKeyRefused.Error(), "subtitles"})
				break
			}
		}
	}
	return out
}

// history records an event of a film (a series with seriesHistory).
func (a *App) history(id int, kind, format string, args ...any) {
	a.record(model.HistoryEvent{TmdbID: id, Kind: kind}, format, args...)
}

func (a *App) seriesHistory(id int, kind, format string, args ...any) {
	a.record(model.HistoryEvent{SeriesID: id, Kind: kind}, format, args...)
}

func (a *App) record(e model.HistoryEvent, format string, args ...any) {
	a.recordIn(a.Store, e, format, args...)
}

func (a *App) recordIn(to interface{ AddHistory(model.HistoryEvent) }, e model.HistoryEvent, format string, args ...any) {
	e.Message = i18n.Tf(format, args...)
	to.AddHistory(e)
	a.Log.Printf("[%s] %s", e.Kind, e.Message)
}

// claim marks a task as running for a film or a series (one at a time);
// an empty task releases it.
func (a *App) claim(busy map[int]string, id int, task string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if task == "" {
		delete(busy, id)
		return true
	}
	if _, running := busy[id]; running {
		return false
	}
	busy[id] = task
	return true
}

func (a *App) setBusy(id int, task string) bool       { return a.claim(a.busy, id, task) }
func (a *App) setSeriesBusy(id int, task string) bool { return a.claim(a.busySeries, id, task) }

func (a *App) tasks(busy map[int]string) map[int]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[int]string, len(busy))
	for k, v := range busy {
		out[k] = v
	}
	return out
}

// Busy returns the tasks in progress per film.
func (a *App) Busy() map[int]string { return a.tasks(a.busy) }

// BusySeries returns the tasks in progress per series.
func (a *App) BusySeries() map[int]string { return a.tasks(a.busySeries) }

// SyncStatus reports the last download-client poll.
func (a *App) SyncStatus() (time.Time, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastSync, a.syncError
}

// ---------------------------------------------------------------------------
// Indexers

// TestIndexer runs a search on one indexer configuration.
func (a *App) TestIndexer(ctx context.Context, cfg indexer.Config) (int, error) {
	a.Indexer.Forget(cfg.ID)
	s, err := a.Indexer.Get(ctx, cfg)
	if err != nil {
		return 0, err
	}
	rels, err := testSearch(ctx, s)
	return len(rels), err
}

// ---------------------------------------------------------------------------
// Background loop

// Run polls the download client until ctx is cancelled.
func (a *App) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	a.resumeImports()
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		watchLibrary(ctx, a.folderWatches())
	}()
	defer func() { <-watched }()
	for {
		func() {
			defer diag.Recover("download monitoring")
			a.syncDownloads(ctx)
		}()
		if !a.startScan {
			a.startScan = true
			for _, rc := range a.Store.Recovered() {
				a.ReportRecovery(&rc)
			}
			if a.Store.Settings().SetupDone {
				// the folders are read at each launch: files added, moved or
				// deleted by hand while Cinearr was closed are taken into account
				a.StartScan()
				diag.Go("original posters", a.originalPosters)
				diag.Go("countries of origin", a.originCountries)
				diag.Go("HDR of the library", a.libraryHDR)
			}
		}
		if time.Since(a.lastRecycle) > 6*time.Hour {
			a.lastRecycle = time.Now()
			diag.Go("recycle bin cleanup", a.cleanRecycle)
		}
		if time.Since(a.lastListCheck) > 10*time.Minute && a.Store.Settings().SetupDone {
			a.lastListCheck = time.Now()
			diag.Go("import lists", func() { a.syncDueLists(ctx) })
		}
		a.retryCrossSeeds()    // only with the cross-seed on
		a.backfillCrossSeeds() // only with the cross-seed and its catch-up on
		if time.Since(a.lastSeriesCheck) > time.Hour {
			a.lastSeriesCheck = time.Now()
			diag.Go("series refresh", func() { a.refreshStaleSeries(ctx) })
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// SearchResult is returned to the interactive search.
type SearchResult struct {
	Decisions []decision.Decision     `json:"decisions"`
	Indexers  []indexer.IndexerResult `json:"indexers"`
}

// SearchProgress is a manual search while the indexers answer: the
// releases found so far, evaluated and ranked as in the final list, and the
// number of indexers still searching.
type SearchProgress struct {
	SearchResult
	Pending int  `json:"pending"`
	Done    bool `json:"done"`
}

// progressOf turns a progress of the interface into one of the indexers,
// each answer evaluated with the rules of the final list.
func progressOf(progress func(SearchProgress), evaluate func([]model.Release) []decision.Decision) indexer.Progress {
	if progress == nil {
		return nil
	}
	return func(rels []model.Release, results []indexer.IndexerResult, pending int) {
		progress(SearchProgress{SearchResult: SearchResult{Decisions: evaluate(rels), Indexers: results}, Pending: pending})
	}
}

// enabledIndexers returns the indexers to query.
func (a *App) enabledIndexers() ([]indexer.Config, error) {
	var enabled []indexer.Config
	for _, c := range a.Store.Settings().Indexers {
		if c.Enabled {
			enabled = append(enabled, c)
		}
	}
	if len(enabled) == 0 {
		return nil, i18n.New("no indexer enabled: add one in Indexers")
	}
	return enabled, nil
}

func countResults(rs []indexer.IndexerResult) int {
	n := 0
	for _, r := range rs {
		n += r.Count
	}
	return n
}
