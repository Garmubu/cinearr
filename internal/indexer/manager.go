package indexer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"cinearr/internal/backoff"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/indexer/native"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/proxy"
)

// Config is a configured indexer (persisted in settings).
type Config struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"` // "cardigann", "torznab" or "native"
	DefinitionID string            `json:"definitionId,omitempty"`
	Name         string            `json:"name"`
	Enabled      bool              `json:"enabled"`
	Priority     int               `json:"priority"` // lower is preferred (Radarr: 1-50, default 25)
	BaseURL      string            `json:"baseUrl,omitempty"`
	APIKey       string            `json:"apiKey,omitempty"`
	Settings     map[string]string `json:"settings,omitempty"`
	// NoProxy reaches this site directly even when a proxy is set (some
	// private trackers refuse VPN addresses).
	NoProxy bool `json:"noProxy,omitempty"`
	// Private marks a Torznab feed as a private tracker (its type is not
	// known otherwise); a Cardigann site is private by its definition.
	Private bool `json:"private,omitempty"`
}

// defaultPriority is that of Radarr and Prowlarr.
const defaultPriority = 25

// Check completes the configuration of an indexer and reports what it lacks.
func (c *Config) Check() error {
	c.Kind = cmp.Or(c.Kind, "cardigann")
	c.Priority = cmp.Or(c.Priority, defaultPriority)
	switch {
	case c.Kind == "cardigann" && c.DefinitionID == "":
		return i18n.New("definition missing")
	case c.Kind == "torznab" && c.BaseURL == "":
		return i18n.New("Torznab URL missing")
	case c.Kind == "native" && native.Get(c.DefinitionID) == nil:
		return i18n.Errorf("unknown built-in indexer: %s", c.DefinitionID)
	case c.Kind != "cardigann" && c.Kind != "torznab" && c.Kind != "native":
		return i18n.Errorf("unknown indexer type: %s", c.Kind)
	}
	return nil
}

// NewID returns an id for a new indexer, that none of the others has.
func (c *Config) NewID(others []Config) string {
	name := strings.ToLower(strings.ReplaceAll(cmp.Or(c.DefinitionID, "torznab"), " ", "-"))
	for n := time.Now().UnixNano() % 1e9; ; n++ {
		id := fmt.Sprintf("%s-%d", name, n)
		if !slices.ContainsFunc(others, func(o Config) bool { return o.ID == id }) {
			return id
		}
	}
}

// IsPrivate reports whether an indexer is a private tracker: the type of
// its definition (Cardigann and built-in indexers), or the choice of the
// user (Torznab).
func (m *Manager) IsPrivate(ctx context.Context, cfg Config) bool {
	switch cfg.Kind {
	case "torznab":
		return cfg.Private
	case "native":
		d := native.Get(cfg.DefinitionID)
		return d != nil && d.Private
	}
	return m.Repo != nil && m.Repo.Type(ctx, cfg.DefinitionID) == "private"
}

// Sorted returns the indexers from the most preferred to the least
// (priority 1 first, then by name).
func Sorted(cfgs []Config) []Config {
	out := slices.Clone(cfgs)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Searcher is implemented by Cardigann, Torznab and built-in indexers.
type Searcher interface {
	Search(ctx context.Context, q cardigann.Query) ([]model.Release, error)
	Download(ctx context.Context, link string) (*cardigann.DownloadResult, error)
}

// Manager builds and caches indexer instances.
type Manager struct {
	Repo *Repository
	mu   sync.Mutex
	inst map[string]cachedInstance
	// Status pauses the indexers that keep failing (automatic searches).
	Status backoff.Book
}

type cachedInstance struct {
	cfg Config
	s   Searcher
}

// NewManager creates a manager.
func NewManager(repo *Repository) *Manager {
	return &Manager{Repo: repo, inst: map[string]cachedInstance{}}
}

func sameConfig(a, b Config) bool {
	if a.Kind != b.Kind || a.NoProxy != b.NoProxy || a.DefinitionID != b.DefinitionID || a.BaseURL != b.BaseURL || a.APIKey != b.APIKey || a.Priority != b.Priority || a.Name != b.Name || len(a.Settings) != len(b.Settings) {
		return false
	}
	for k, v := range a.Settings {
		if b.Settings[k] != v {
			return false
		}
	}
	return true
}

// Get returns (and caches) the instance for cfg.
func (m *Manager) Get(ctx context.Context, cfg Config) (Searcher, error) {
	m.mu.Lock()
	if c, ok := m.inst[cfg.ID]; ok && sameConfig(c.cfg, cfg) {
		m.mu.Unlock()
		return c.s, nil
	}
	m.mu.Unlock()
	var s Searcher
	switch cfg.Kind {
	case "torznab":
		t := NewTorznab(cfg.ID, cfg.Name, cfg.BaseURL, cfg.APIKey)
		t.Priority = cfg.Priority
		t.SetTransport(proxy.Transport(proxy.Indexers, !cfg.NoProxy))
		s = t
	case "cardigann", "":
		def, err := m.Repo.Get(ctx, cfg.DefinitionID)
		if err != nil {
			return nil, err
		}
		ix := cardigann.New(cfg.ID, def, cfg.Settings, cfg.BaseURL)
		if cfg.Name != "" {
			ix.Name = cfg.Name
		}
		ix.Priority = cfg.Priority
		ix.SetTransport(proxy.Transport(proxy.Indexers, !cfg.NoProxy))
		s = ix
	case "native":
		def := native.Get(cfg.DefinitionID)
		if def == nil {
			return nil, i18n.Errorf("unknown built-in indexer: %s", cfg.DefinitionID)
		}
		ix := native.New(def, cfg.ID, cfg.Name, cfg.Settings, cfg.BaseURL)
		ix.Priority = cfg.Priority
		ix.SetTransport(proxy.Transport(proxy.Indexers, !cfg.NoProxy))
		s = ix
	default:
		return nil, i18n.Errorf("unknown indexer type: %s", cfg.Kind)
	}
	m.mu.Lock()
	m.inst[cfg.ID] = cachedInstance{cfg, s}
	m.mu.Unlock()
	return s, nil
}

// Forget drops a cached instance (after a settings change or removal).
func (m *Manager) Forget(id string) {
	m.mu.Lock()
	delete(m.inst, id)
	m.mu.Unlock()
}

// IndexerResult summarises one indexer's answer.
type IndexerResult struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Count    int           `json:"count"`
	Error    string        `json:"error,omitempty"`
	Paused   bool          `json:"paused,omitempty"`  // skipped: too many failures in a row
	Private  bool          `json:"private,omitempty"` // a private tracker
	Duration time.Duration `json:"duration"`
}

// Progress follows a search as the indexers answer: every release found so
// far (without duplicates), the answers so far and the number of indexers
// still searching. It is called once before the first answer, then after
// each one, by one indexer at a time.
type Progress func(rels []model.Release, results []IndexerResult, pending int)

// MovieQuery describes the film to look for.
type MovieQuery struct {
	Title         string
	OriginalTitle string
	EnglishTitle  string
	Year          int
	ImdbID        string
	TmdbID        int
}

// SearchMovie queries every enabled indexer concurrently. Indexers that
// support IMDb ids are searched by id; the others by "title year" (local
// title and original title when they differ), as Radarr does. progress,
// when not nil, follows the answers.
func (m *Manager) SearchMovie(ctx context.Context, cfgs []Config, mq MovieQuery, progress Progress) ([]model.Release, []IndexerResult) {
	return m.searchAll(ctx, cfgs, func(ctx context.Context, s Searcher) ([]model.Release, error) { return searchOne(ctx, s, mq) }, progress)
}

// TVQuery describes the episode (or the season, Episode 0) to look for.
type TVQuery struct {
	Title         string
	OriginalTitle string
	EnglishTitle  string
	ImdbID        string
	TvdbID        int
	TmdbID        int
	Season        int
	Episode       int
	// For an episode of an anime or a soap: the Japanese title in Latin
	// letters and the number of the episode since the first one, searched too.
	RomajiTitle string
	Number      int
}

// SearchTV queries every enabled indexer for an episode or a season, by id
// when the site supports it, otherwise by "title S02E05" (Sonarr through
// Prowlarr). progress, when not nil, follows the answers.
func (m *Manager) SearchTV(ctx context.Context, cfgs []Config, tq TVQuery, progress Progress) ([]model.Release, []IndexerResult) {
	return m.searchAll(ctx, cfgs, func(ctx context.Context, s Searcher) ([]model.Release, error) { return searchOneTV(ctx, s, tq) }, progress)
}

func (m *Manager) searchAll(ctx context.Context, cfgs []Config, one func(context.Context, Searcher) ([]model.Release, error), progress Progress) ([]model.Release, []IndexerResult) {
	var (
		mu      sync.Mutex
		all     []model.Release
		results []IndexerResult
		wg      sync.WaitGroup
		pending int
	)
	report := func() { // under mu
		if progress != nil {
			progress(dedupe(all), append([]IndexerResult(nil), results...), pending)
		}
	}
	mu.Lock() // the goroutines report once the first report is made
	for _, cfg := range cfgs {
		if !cfg.Enabled {
			continue
		}
		if st, paused := m.Status.Paused(cfg.ID); paused && backoff.IsAutomatic(ctx) {
			results = append(results, IndexerResult{ID: cfg.ID, Name: cfg.Name, Paused: true,
				Error: i18n.Tf("paused until %s after %d failures in a row", st.PausedUntil.Format("15:04"), st.Failures)})
			continue
		}
		wg.Add(1)
		pending++
		go func(cfg Config) {
			defer wg.Done()
			defer diag.Recover("indexer " + cfg.Name)
			start := time.Now()
			res := IndexerResult{ID: cfg.ID, Name: cfg.Name, Private: cfg.Kind == "torznab" && cfg.Private}
			cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			s, err := m.Get(cctx, cfg)
			var rels []model.Release
			if err == nil {
				switch ix := s.(type) {
				case *cardigann.Indexer:
					res.Private = ix.Def.Type == "private"
				case *native.Indexer:
					res.Private = ix.Private()
				}
				rels, err = one(cctx, s)
			}
			for i := range rels {
				rels[i].Private = rels[i].Private || res.Private
			}
			res.Duration = time.Since(start)
			switch {
			case err != nil && ctx.Err() != nil:
				res.Error = err.Error() // search cancelled: not the site's fault
			case err != nil:
				res.Error = err.Error()
				st := m.Status.Fail(cfg.ID, err.Error())
				diag.Printf("[indexer] %s: %s (failure %d in a row, automatic searches paused until %s)", cfg.Name,
					diag.RedactText(err.Error()), st.Failures, st.PausedUntil.Format("15:04:05"))
			default:
				m.Status.OK(cfg.ID)
				diag.Debugf("[indexer] %s: %d results in %s", cfg.Name, len(rels), res.Duration.Round(time.Millisecond))
			}
			res.Count = len(rels)
			mu.Lock()
			all = append(all, rels...)
			results = append(results, res)
			pending--
			report()
			mu.Unlock()
		}(cfg)
	}
	report()
	mu.Unlock()
	wg.Wait()
	return dedupe(all), results
}

// searchOne searches a film by IMDb id (or TMDB id) when the site supports
// it and, in any case, by "title year" for the local, English and original
// titles (titleKeywords).
func searchOne(ctx context.Context, s Searcher, mq MovieQuery) ([]model.Release, error) {
	cats := []int{2000}
	var idQueries []cardigann.Query
	switch ix := s.(type) {
	case *cardigann.Indexer:
		if mq.ImdbID != "" && ix.Def.SupportsImdbMovieSearch() {
			idQueries = append(idQueries, cardigann.Query{ImdbID: mq.ImdbID, TmdbID: mq.TmdbID, Categories: cats})
		}
	case *native.Indexer:
		// only the ids the site searches by: Prowlarr skips a search with another
		q := cardigann.Query{Categories: cats}
		if mq.ImdbID != "" && ix.Def.Caps.MovieImdb {
			q.ImdbID = mq.ImdbID
		}
		if mq.TmdbID > 0 && ix.Def.Caps.MovieTmdb {
			q.TmdbID = mq.TmdbID
		}
		if q.ImdbID != "" || q.TmdbID > 0 {
			idQueries = append(idQueries, q)
		}
	case *Torznab:
		if mq.ImdbID != "" {
			idQueries = append(idQueries, cardigann.Query{ImdbID: mq.ImdbID, TmdbID: mq.TmdbID, Keywords: kw(parser.RemoveAccent(mq.Title), mq.Year), Categories: cats})
		}
	}
	var keywordQueries []cardigann.Query
	for _, k := range titleKeywords(mq.Year, mq.Title, mq.EnglishTitle, mq.OriginalTitle) {
		keywordQueries = append(keywordQueries, cardigann.Query{Keywords: k, Categories: cats})
	}
	return runQueries(ctx, s, idQueries, keywordQueries)
}

// tvCategories are the Newznab series categories (TV and its sub-categories
// are mapped by the definitions).
var tvCategories = []int{5000}

func searchOneTV(ctx context.Context, s Searcher, tq TVQuery) ([]model.Release, error) {
	base := cardigann.Query{TV: true, Season: tq.Season, Episode: tq.Episode, Categories: tvCategories}
	var idQueries []cardigann.Query
	switch ix := s.(type) {
	case *cardigann.Indexer:
		q := base
		byID := false
		if tq.ImdbID != "" && ix.Def.SupportsTVSearch("imdbid") {
			q.ImdbID, byID = tq.ImdbID, true
		}
		if tq.TvdbID > 0 && ix.Def.SupportsTVSearch("tvdbid") {
			q.TvdbID, byID = tq.TvdbID, true
		}
		if byID {
			idQueries = append(idQueries, q)
		}
	case *native.Indexer:
		q := base
		if tq.ImdbID != "" && ix.Def.Caps.TVImdb {
			q.ImdbID = tq.ImdbID
		}
		if tq.TvdbID > 0 && ix.Def.Caps.TVTvdb {
			q.TvdbID = tq.TvdbID
		}
		if q.ImdbID != "" || q.TvdbID > 0 {
			idQueries = append(idQueries, q)
		}
	case *Torznab:
		q := base
		q.ImdbID, q.TvdbID, q.TmdbID, q.Keywords = tq.ImdbID, tq.TvdbID, tq.TmdbID, kw(parser.RemoveAccent(tq.Title), 0)
		idQueries = append(idQueries, q)
	}
	var keywordQueries []cardigann.Query
	for _, k := range titleKeywords(0, tq.Title, tq.EnglishTitle, tq.OriginalTitle, tq.RomajiTitle) {
		q := base
		q.Keywords = k
		keywordQueries = append(keywordQueries, q)
	}
	if tq.Number > 0 {
		// "Title 2031", as Sonarr searches the animes; the title in Latin letters
		// stands for the Japanese one, which few names have
		for _, k := range titleKeywords(0, tq.Title, tq.EnglishTitle, cmp.Or(tq.RomajiTitle, tq.OriginalTitle)) {
			keywordQueries = append(keywordQueries, cardigann.Query{TV: true, Keywords: fmt.Sprintf("%s %02d", k, tq.Number), Categories: tvCategories})
		}
	}
	return runQueries(ctx, s, idQueries, keywordQueries)
}

// runQueries runs the id queries and the title queries: a site may index
// only some releases under the IMDb id (the others, often those named with
// the English title, are found by title), or ignore an id it does not know
// and return unrelated releases. The titles the sites send damaged are
// repaired (CleanTitle).
func runQueries(ctx context.Context, s Searcher, idQueries, keywordQueries []cardigann.Query) ([]model.Release, error) {
	var out []model.Release
	var errs []error
	run := func(qs []cardigann.Query) {
		for _, q := range qs {
			r, err := s.Search(ctx, q)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for i := range r {
				r[i].Title = CleanTitle(r[i].Title)
			}
			out = append(out, r...)
		}
	}
	run(idQueries)
	run(keywordQueries)
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

func kw(title string, year int) string {
	// characters most trackers choke on
	t := strings.NewReplacer(":", " ", "'", " ", "’", " ", "&", "and", "!", "", "?", "").Replace(title)
	t = strings.Join(strings.Fields(t), " ")
	if year > 0 {
		return fmt.Sprintf("%s %d", t, year)
	}
	return t
}

// dedupe keeps one copy of each release: the same torrent found on several
// sites is kept from a public one rather than from a private tracker, so it
// is not hidden with the results of the private indexers.
func dedupe(rels []model.Release) []model.Release {
	seen := map[string]int{}
	var out []model.Release
	for _, r := range rels {
		key := r.IndexerID + "|" + r.GUID
		if r.InfoHash != "" {
			key = "hash|" + strings.ToUpper(r.InfoHash)
		}
		if i, ok := seen[key]; ok {
			if out[i].Private && !r.Private {
				out[i] = r
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, r)
	}
	return out
}
