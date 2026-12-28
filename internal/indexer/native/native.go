// Package native holds the indexers ported from the C# of Prowlarr
// (src/NzbDrone.Core/Indexers/Definitions): sites that have no YAML
// definition for the Cardigann engine, often large private trackers. Each
// family of sites is a file of this package; UPSTREAM.json gives, for each
// one, the files of Prowlarr it comes from and the commit it was ported
// from (the weekly workflow veille-prowlarr.yml reports the later changes).
//
// A native indexer answers like the other kinds (indexer.Searcher): it
// takes a cardigann.Query and returns model.Release values, which then go
// through the decision engine, the blocklist and the score as any other.
package native

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

// Caps are the searches of an indexer (Prowlarr's search params): films,
// series, and the ids it can search by.
type Caps struct {
	Movie, TV            bool
	MovieImdb, MovieTmdb bool
	TVImdb, TVTvdb       bool
}

// Definition describes a native indexer: what the interface shows and
// how the site is searched.
type Definition struct {
	ID          string
	Name        string
	Description string
	Language    string
	Private     bool
	SemiPrivate bool     // an account is needed; each .torrent tells whether it is private
	Links       []string // the default address first
	// Settings are the fields of its configuration, in the format of the
	// Cardigann definitions (text, password, checkbox, select, info).
	Settings []cardigann.SettingsField
	Caps     Caps
	// RateLimit is Prowlarr's least time between two requests to the site.
	RateLimit time.Duration
	// Upstream is the entry of UPSTREAM.json the code comes from.
	Upstream string
	// required are the settings that must be filled in.
	required []string
	// noLatest: the site gives nothing without a title (SupportsRss false).
	noLatest bool
	search   func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error)
	// download fetches a .torrent (nil: a plain GET of the link)
	download func(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error)
}

// Type is the type shown with the definitions of Cardigann.
func (d *Definition) Type() string {
	switch {
	case d.Private:
		return "private"
	case d.SemiPrivate:
		return "semi-private"
	}
	return "public"
}

var registry = map[string]*Definition{}

func register(defs ...*Definition) {
	for _, d := range defs {
		registry[d.ID] = d
	}
}

// All returns the native indexers.
func All() []*Definition {
	out := make([]*Definition, 0, len(registry))
	for _, d := range registry {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b *Definition) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// Get returns a native indexer by id, nil when there is none.
func Get(id string) *Definition { return registry[id] }

// Indexer is a configured native indexer.
type Indexer struct {
	ID       string
	Name     string
	BaseURL  string // empty: the default address of the definition
	Priority int
	Def      *Definition
	Settings map[string]string

	client *http.Client
	mu     sync.Mutex
	token  string   // session of the sites that log in first (AvistaZ)
	member *Indexer // this indexer with the cookies of its session (account)
}

// New creates an instance of a native indexer.
func New(def *Definition, id, name string, settings map[string]string, baseURL string) *Indexer {
	if name == "" {
		name = def.Name
	}
	if settings == nil {
		settings = map[string]string{}
	}
	return &Indexer{ID: id, Name: name, BaseURL: baseURL, Def: def, Settings: settings,
		client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: noMagnetRedirect}}
}

// noMagnetRedirect stops at a redirection to a magnet link (a download
// that answers with one), at any redirection when the request asks for it
// (withoutRedirects), and after ten redirections.
func noMagnetRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" || req.Context().Value(noRedirectKey{}) != nil {
		return http.ErrUseLastResponse
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}

// SetTransport sets the route of the requests (proxy or direct).
func (ix *Indexer) SetTransport(rt http.RoundTripper) { ix.client.Transport = rt }

// Private reports whether the site is a private tracker.
func (ix *Indexer) Private() bool { return ix.Def.Private }

// base is the address of the site, ending with a slash.
func (ix *Indexer) base() string {
	b := strings.TrimSpace(ix.BaseURL)
	if b == "" && len(ix.Def.Links) > 0 {
		b = ix.Def.Links[0]
	}
	if !strings.HasSuffix(b, "/") {
		b += "/"
	}
	return b
}

func (ix *Indexer) setting(name string) string { return strings.TrimSpace(ix.Settings[name]) }

// flag reads a checkbox, with the default of the definition when unset.
func (ix *Indexer) flag(name string) bool {
	v, ok := ix.Settings[name]
	if !ok {
		for _, f := range ix.Def.Settings {
			if f.Name == name {
				v = f.Default
			}
		}
	}
	return v == "true"
}

// number reads a numeric setting, with a default.
func (ix *Indexer) number(name string, def int) int {
	if n, err := strconv.Atoi(ix.setting(name)); err == nil {
		return n
	}
	for _, f := range ix.Def.Settings {
		if f.Name == name {
			if n, err := strconv.Atoi(f.Default); err == nil {
				return n
			}
		}
	}
	return def
}

// TestQuery is the search that checks the settings: the latest films, or
// the latest episodes on a site for series only, else any title.
func (ix *Indexer) TestQuery() cardigann.Query {
	if c := ix.Def.Caps; c.TV && !c.Movie {
		return cardigann.Query{TV: true, Categories: []int{catTV}}
	}
	if ix.Def.noLatest {
		return cardigann.Query{Keywords: "test", Categories: []int{catMovies}} // the word of Prowlarr
	}
	return cardigann.Query{Categories: []int{catMovies}}
}

// Search runs a search and returns the releases of the site. A series
// search on a site without series, or a film search on a site for series
// only, returns nothing (Prowlarr does not send them).
func (ix *Indexer) Search(ctx context.Context, q cardigann.Query) ([]model.Release, error) {
	if c := ix.Def.Caps; q.TV && !c.TV || !q.TV && !c.Movie && c.TV {
		return nil, nil
	}
	for _, name := range ix.Def.required {
		if ix.setting(name) == "" {
			label := name
			for _, f := range ix.Def.Settings {
				if f.Name == name {
					label = i18n.T(f.Label)
				}
			}
			return nil, i18n.Errorf("%s: fill in “%s” in the settings of the indexer", ix.Name, label)
		}
	}
	rels, err := ix.Def.search(ctx, ix, q)
	if err != nil {
		return nil, err
	}
	for i := range rels {
		r := &rels[i]
		r.Indexer, r.IndexerID, r.IndexerPriority, r.Private = ix.Name, ix.ID, ix.Priority, ix.Def.Private
		if r.GUID == "" {
			r.GUID = r.DownloadURL
		}
	}
	return rels, nil
}

// Download fetches the .torrent of a release (or returns its magnet).
func (ix *Indexer) Download(ctx context.Context, link string) (*cardigann.DownloadResult, error) {
	if strings.HasPrefix(link, "magnet:") {
		return &cardigann.DownloadResult{Magnet: link}, nil
	}
	if ix.Def.download != nil {
		return ix.Def.download(ctx, ix, link)
	}
	resp, body, err := ix.do(ctx, http.MethodGet, link, nil, nil)
	if err != nil {
		return nil, err
	}
	return ix.torrentFrom(resp, body)
}

// torrentFrom checks the answer to a download: a .torrent, or a magnet link.
func (ix *Indexer) torrentFrom(resp *http.Response, body []byte) (*cardigann.DownloadResult, error) {
	if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "magnet:") {
		return &cardigann.DownloadResult{Magnet: loc}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: download refused (HTTP %d)", ix.Name, resp.StatusCode)
	}
	if len(body) == 0 || body[0] != 'd' {
		if s := strings.TrimSpace(string(body)); strings.HasPrefix(s, "magnet:") {
			return &cardigann.DownloadResult{Magnet: s}, nil
		}
		return nil, i18n.New("the file received is not a valid .torrent (HTML page or unexpected content)")
	}
	return &cardigann.DownloadResult{Torrent: body}, nil
}

// ---------------------------------------------------------------------------
// Requests

// testNoWait skips the rate limits in the tests.
var testNoWait bool

// gates space the requests to a site by its RateLimit, whatever the
// instance (the test of the settings included).
var gates sync.Map

type gate struct {
	mu   sync.Mutex
	next time.Time
}

func (ix *Indexer) wait(ctx context.Context, host string) error {
	if ix.Def.RateLimit <= 0 || testNoWait {
		return nil
	}
	v, _ := gates.LoadOrStore(ix.Def.ID+"|"+host, &gate{})
	g := v.(*gate)
	g.mu.Lock()
	start := time.Now()
	if g.next.After(start) {
		start = g.next
	}
	g.next = start.Add(ix.Def.RateLimit)
	g.mu.Unlock()
	if d := time.Until(start); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// do sends a request (a form when form is not nil) and reads the answer.
func (ix *Indexer) do(ctx context.Context, method, link string, form url.Values, hdr http.Header) (*http.Response, []byte, error) {
	if form == nil {
		return ix.send(ctx, method, link, nil, hdr)
	}
	h := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	for k, v := range hdr {
		h[k] = v
	}
	return ix.send(ctx, method, link, strings.NewReader(form.Encode()), h)
}

// send sends a request after the rate limit of the site and reads the
// answer (32 MB at most).
func (ix *Indexer) send(ctx context.Context, method, link string, body io.Reader, hdr http.Header) (*http.Response, []byte, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, nil, err
	}
	if err := ix.wait(ctx, u.Host); err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, link, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", cardigann.UserAgent)
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := ix.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, nil, err
	}
	return resp, data, nil
}

// params is a query string in a fixed order, with keys written as they
// are ("discount[]") and values encoded as Prowlarr does (GetQueryString).
type params [][2]string

func (p *params) add(k, v string) { *p = append(*p, [2]string{k, v}) }

func (p params) encode() string {
	parts := make([]string, 0, len(p))
	for _, kv := range p {
		parts = append(parts, kv[0]+"="+url.QueryEscape(kv[1]))
	}
	return strings.Join(parts, "&")
}

// ---------------------------------------------------------------------------
// Categories

// Newznab standard categories (Prowlarr's NewznabStandardCategory).
const (
	catConsole           = 1000
	catConsoleNDS        = 1010
	catConsolePSP        = 1020
	catConsoleWii        = 1030
	catConsoleXBox       = 1040
	catConsoleXBox360    = 1050
	catConsoleWiiware    = 1060
	catConsoleXBox360DLC = 1070
	catConsolePS3        = 1080
	catConsoleOther      = 1090
	catConsole3DS        = 1110
	catConsolePSVita     = 1120
	catConsoleWiiU       = 1130
	catConsoleXBoxOne    = 1140
	catConsolePS4        = 1180
	catMovies            = 2000
	catMoviesForeign     = 2010
	catMoviesOther       = 2020
	catMoviesSD          = 2030
	catMoviesHD          = 2040
	catMoviesUHD         = 2045
	catMoviesBluRay      = 2050
	catMovies3D          = 2060
	catMoviesDVD         = 2070
	catMoviesWEBDL       = 2080
	catMoviesx265        = 2090
	catAudio             = 3000
	catAudioMP3          = 3010
	catAudioVideo        = 3020
	catAudioAudiobook    = 3030
	catAudioLossless     = 3040
	catAudioOther        = 3050
	catAudioForeign      = 3060
	catPC                = 4000
	catPC0day            = 4010
	catPCISO             = 4020
	catPCMac             = 4030
	catPCMobileOther     = 4040
	catPCGames           = 4050
	catPCMobileiOS       = 4060
	catPCMobileAndroid   = 4070
	catTV                = 5000
	catTVWEBDL           = 5010
	catTVForeign         = 5020
	catTVSD              = 5030
	catTVHD              = 5040
	catTVUHD             = 5045
	catTVOther           = 5050
	catTVSport           = 5060
	catTVAnime           = 5070
	catTVDocumentary     = 5080
	catTVx265            = 5090
	catXXX               = 6000
	catXXXDVD            = 6010
	catXXXWMV            = 6020
	catXXXXviD           = 6030
	catXXXx264           = 6040
	catXXXUHD            = 6045
	catXXXPack           = 6050
	catXXXImageSet       = 6060
	catXXXOther          = 6070
	catXXXSD             = 6080
	catXXXWEBDL          = 6090
	catBooks             = 7000
	catBooksMags         = 7010
	catBooksEBook        = 7020
	catBooksComics       = 7030
	catBooksTechnical    = 7040
	catBooksOther        = 7050
	catBooksForeign      = 7060
	catOther             = 8000
	catOtherMisc         = 8010
	catOtherHashed       = 8020
)

// catMap is the category mapping of a site (Prowlarr's AddCategoryMapping).
type catMap []struct {
	tracker string
	newznab int
	desc    string
}

func (m *catMap) add(tracker string, newznab int) { m.addDesc(tracker, newznab, "") }

func (m *catMap) addDesc(tracker string, newznab int, desc string) {
	*m = append(*m, struct {
		tracker string
		newznab int
		desc    string
	}{tracker, newznab, desc})
}

// trackers gives the categories of the site for the Newznab categories of
// a query, a parent category taking its sub-categories
// (MapTorznabCapsToTrackers).
func (m catMap) trackers(query []int) []string {
	var out []string
	for _, c := range m {
		for _, q := range query {
			if (c.newznab == q || q%1000 == 0 && c.newznab/1000 == q/1000) && !slices.Contains(out, c.tracker) {
				out = append(out, c.tracker)
			}
		}
	}
	return out
}

// all gives every category of the site (GetTrackerCategories).
func (m catMap) all() []string {
	var out []string
	for _, c := range m {
		if !slices.Contains(out, c.tracker) {
			out = append(out, c.tracker)
		}
	}
	return out
}

// newznab gives the Newznab categories of a category of the site
// (MapTrackerCatToNewznab).
func (m catMap) newznab(tracker string) []int {
	var out []int
	for _, c := range m {
		if strings.EqualFold(c.tracker, tracker) && !slices.Contains(out, c.newznab) {
			out = append(out, c.newznab)
		}
	}
	return out
}

// byDesc gives the Newznab categories of the name of a category of the
// site (MapTrackerCatDescToNewznab).
func (m catMap) byDesc(desc string) []int {
	var out []int
	for _, c := range m {
		if c.desc != "" && strings.EqualFold(c.desc, desc) && !slices.Contains(out, c.newznab) {
			out = append(out, c.newznab)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Helpers

var (
	// ParseUtil.ImdbIdRegex
	imdbID = rx.MustCompile(`^(?:tt)?(\d{1,8})$`, 0)
	// SearchCriteriaBase.StandardizeDashesRegex
	dashes = rx.MustCompile(`\p{Pd}+`, rx.IgnoreCase)
)

// fullImdb writes an IMDb id as tt0000000 (Prowlarr's GetFullImdbId), ""
// when there is none.
func fullImdb(s string) string {
	m := imdbID.FindStringMatch(s)
	if m == nil {
		return ""
	}
	n, _ := strconv.Atoi(m.GroupNum(1).Value)
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("tt%07d", n)
}

// sanitize keeps the characters of a search the sites accept (Prowlarr's
// SanitizedSearchTerm).
func sanitize(term string) string {
	term = dashes.ReplaceAllString(term, "-")
	term = strings.NewReplacer("`", "'", "´", "'", "‘", "'", "’", "'").Replace(term)
	var b strings.Builder
	for _, r := range term {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) || strings.ContainsRune("-._()@/'[]+%", r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// tvTerm is the search of an episode: "title S02E05" (SanitizedTvSearchString).
func tvTerm(q cardigann.Query) string {
	return strings.TrimSpace(sanitize(q.Keywords) + " " + q.EpisodeString())
}

// windows1252 decodes a text in Windows-1252 when it is not UTF-8.
func windows1252(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	high := []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")
	var out bytes.Buffer
	for _, c := range b {
		switch {
		case c < 0x80:
			out.WriteByte(c)
		case c < 0xa0:
			out.WriteRune(high[c-0x80])
		default:
			out.WriteRune(rune(c))
		}
	}
	return out.Bytes()
}

// commonWords are left out of the terms of filterByQuery.
var commonWords = []string{"and", "the", "an", "of"}

// IndexerBase.FilterReleasesByQuery: the terms of a search
var querySplit = rx.MustCompile(`[^\w]+`, 0)

// filterByQuery keeps, for a search by title, the releases whose title
// holds a term of the search, or two of them when it has several
// (IndexerBase.FilterReleasesByQuery).
func filterByQuery(rels []model.Release, q cardigann.Query) []model.Release {
	if strings.TrimSpace(q.Keywords) == "" || q.ImdbID != "" || q.TmdbID > 0 || q.TvdbID > 0 {
		return rels
	}
	var terms []string
	for _, t := range querySplit.Split(q.Keywords) {
		if len([]rune(t)) > 1 && !slices.ContainsFunc(commonWords, func(w string) bool { return strings.EqualFold(w, t) }) {
			terms = append(terms, strings.ToLower(t))
		}
	}
	out := rels[:0:0]
	for _, r := range rels {
		title, n := strings.ToLower(r.Title), 0
		for _, t := range terms {
			if strings.Contains(title, t) {
				n++
			}
		}
		if len(terms) > 1 && n > 1 || len(terms) == 1 && n > 0 {
			out = append(out, r)
		}
	}
	return out
}

// flexBool reads a JSON boolean, or a number or text (1, "1", "true").
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.ToLower(strings.Trim(string(data), `"`))
	*b = s == "true" || s == "1" || s == "yes"
	return nil
}

type noRedirectKey struct{}

// withoutRedirects makes the requests of ctx stop at a redirection, which
// is then returned as the answer.
func withoutRedirects(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRedirectKey{}, true)
}
