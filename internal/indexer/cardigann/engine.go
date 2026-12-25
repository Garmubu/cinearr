package cardigann

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
)

// Category is a Newznab category.
type Category struct {
	ID   int
	Name string
}

// CategoryByName resolves "Movies/HD" to its id.
func CategoryByName(name string) (int, bool) {
	for _, c := range standardCategories {
		if strings.EqualFold(c.Name, name) {
			return c.ID, true
		}
	}
	return 0, false
}

type catMapping struct {
	tracker string
	newznab int
	desc    string
}

// Query is a search request.
type Query struct {
	Keywords   string
	ImdbID     string // tt1234567
	TmdbID     int
	Year       int
	Categories []int
	// series search (Prowlarr's TvSearchCriteria)
	TV      bool
	TvdbID  int
	Season  int
	Episode int // 0 with Season set: the whole season
}

// EpisodeString is Prowlarr's EpisodeSearchString: S02E05, or S02 for a
// season.
func (q Query) EpisodeString() string {
	if !q.TV || q.Season <= 0 {
		return ""
	}
	if q.Episode > 0 {
		return fmt.Sprintf("S%02dE%02d", q.Season, q.Episode)
	}
	return fmt.Sprintf("S%02d", q.Season)
}

// Indexer runs one Cardigann definition with user settings.
type Indexer struct {
	ID       string // instance id (user side)
	Name     string
	Def      *Definition
	Settings map[string]string
	BaseURL  string
	Priority int

	client      *http.Client
	noRedirect  *http.Client
	mu          sync.Mutex
	lastRequest time.Time
	delay       time.Duration
	cats        []catMapping
	defaultCats []string
	loggedIn    bool
	userAgent   string
}

// UserAgent sent to trackers (a common browser string, as Prowlarr does).
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"

// SetTransport sets the route of the requests (proxy or direct).
func (ix *Indexer) SetTransport(rt http.RoundTripper) {
	ix.client.Transport = rt
	ix.noRedirect.Transport = rt
}

// New creates an indexer instance.
func New(id string, def *Definition, settings map[string]string, baseURL string) *Indexer {
	jar, _ := cookiejar.New(nil)
	ix := &Indexer{ID: id, Name: def.Name, Def: def, Settings: settings, BaseURL: baseURL, userAgent: UserAgent}
	if ix.Settings == nil {
		ix.Settings = map[string]string{}
	}
	ix.client = &http.Client{Jar: jar, Timeout: 45 * time.Second}
	ix.noRedirect = &http.Client{Jar: jar, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	ix.delay = time.Duration(def.RequestDelay * float64(time.Second))
	// the route (proxy or direct) is set by the manager with SetTransport
	if ix.delay < 500*time.Millisecond {
		ix.delay = 500 * time.Millisecond
	}
	for _, kv := range def.Caps.Categories {
		if id, ok := CategoryByName(kv.Value); ok {
			ix.cats = append(ix.cats, catMapping{tracker: kv.Key, newznab: id})
		}
	}
	for _, cm := range def.Caps.Categorymappings {
		id, ok := 0, true
		if cm.Cat != "" {
			id, ok = CategoryByName(cm.Cat)
		}
		if !ok {
			continue
		}
		ix.cats = append(ix.cats, catMapping{tracker: cm.ID, newznab: id, desc: cm.Desc})
		if cm.Default {
			ix.defaultCats = append(ix.defaultCats, cm.ID)
		}
	}
	return ix
}

// SiteLink returns the base URL in use (ResolveSiteLink).
func (ix *Indexer) SiteLink() string {
	if ix.BaseURL != "" {
		for _, l := range ix.Def.Legacylinks {
			if strings.TrimRight(l, "/") == strings.TrimRight(ix.BaseURL, "/") {
				return ix.Def.Links[0]
			}
		}
		u := ix.BaseURL
		if !strings.HasSuffix(u, "/") {
			u += "/"
		}
		return u
	}
	return ix.Def.Links[0]
}

func (ix *Indexer) resolve(path string, base string) (string, error) {
	if base == "" {
		base = ix.SiteLink()
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(strings.TrimSpace(path))
	if err != nil {
		return "", err
	}
	return b.ResolveReference(r).String(), nil
}

// baseVars ports GetBaseTemplateVariables.
func (ix *Indexer) baseVars() Vars {
	v := Vars{
		".Config.sitelink": ix.SiteLink(),
		".True":            "True",
		".False":           nil,
		".Today.Year":      strconv.Itoa(time.Now().Year()),
	}
	for _, s := range ix.Def.Settings {
		name := ".Config." + s.Name
		val, has := ix.Settings[s.Name]
		switch s.Type {
		case "text", "password":
			if !has {
				val = s.Default
			}
			v[name] = val
		case "checkbox":
			if !has {
				val = s.Default
			}
			if b, _ := strconv.ParseBool(val); b {
				v[name] = ".True"
			} else {
				v[name] = nil
			}
		case "select":
			if !has || val == "" {
				val = s.Default
			}
			if _, ok := s.Options.Get(val); !ok && len(s.Options) > 0 {
				keys := make([]string, len(s.Options))
				for i, kv := range s.Options {
					keys[i] = kv.Key
				}
				sort.Strings(keys)
				if idx, err := strconv.Atoi(val); err == nil && idx >= 0 && idx < len(keys) {
					val = keys[idx]
				} else {
					val = keys[0]
				}
			}
			v[name] = val
		case "multi-select":
			var list []string
			if has && val != "" {
				list = strings.Split(val, ",")
			} else {
				list = s.Defaults
			}
			v[name] = list
		}
	}
	return v
}

func (ix *Indexer) headers(h HeaderMap, vars Vars) (http.Header, error) {
	out := http.Header{}
	for k, vals := range h {
		if len(vals) == 0 {
			continue
		}
		s, err := ApplyTemplate(vals[0], vars, nil)
		if err != nil {
			return nil, err
		}
		out.Set(k, s)
	}
	return out, nil
}

// do performs an HTTP request with rate limiting and the indexer cookies.
func (ix *Indexer) do(ctx context.Context, method, rawURL string, form url.Values, hdr http.Header, follow bool) (*http.Response, []byte, error) {
	return ix.request(ctx, method, rawURL, form, hdr, follow, false)
}

func (ix *Indexer) request(ctx context.Context, method, rawURL string, form url.Values, hdr http.Header, follow, raw bool) (*http.Response, []byte, error) {
	ix.mu.Lock()
	wait := time.Until(ix.lastRequest.Add(ix.delay))
	ix.lastRequest = time.Now().Add(max(wait, 0))
	ix.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	var body io.Reader
	if method == http.MethodPost && form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", ix.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "fr-FR,fr;q=0.9,en;q=0.8")
	if method == http.MethodPost && form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	if c := ix.Settings["cookie"]; c != "" && ix.Def.Login != nil && ix.Def.Login.Method == "cookie" {
		req.Header.Set("Cookie", c)
	}
	client := ix.noRedirect
	if follow || ix.Def.Followredirect {
		client = ix.client
	}
	resp, err := client.Do(req)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return nil, nil, i18n.Errorf("%s: address %s not found. The site may be blocked by your internet provider (DNS blocking) or this mirror no longer exists: choose another address in the settings of the indexer, or use a public DNS (1.1.1.1, 9.9.9.9)", ix.Name, req.URL.Hostname())
		}
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, nil, err
	}
	if raw {
		return resp, data, nil
	}
	return resp, DecodeCharset(data, ix.Def.Encoding), nil
}

// ---------------------------------------------------------------------------
// Search

func (ix *Indexer) mapCategories(query []int) []string {
	if len(query) == 0 {
		return nil
	}
	expanded := map[int]bool{}
	for _, q := range query {
		expanded[q] = true
		if q < 100000 && q%1000 == 0 {
			for _, c := range standardCategories {
				if c.ID/1000 == q/1000 {
					expanded[c.ID] = true
				}
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range ix.cats {
		if expanded[m.newznab] && !seen[m.tracker] {
			out = append(out, m.tracker)
			seen[m.tracker] = true
		}
	}
	return out
}

func (ix *Indexer) trackerCatToNewznab(v string, byDesc bool) []int {
	var out []int
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		for _, m := range ix.cats {
			key := m.tracker
			if byDesc {
				key = m.desc
			}
			if key != "" && strings.EqualFold(key, part) && !containsInt(out, m.newznab) {
				out = append(out, m.newznab)
			}
		}
	}
	return out
}

func containsInt(l []int, v int) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// Search runs a query and returns parsed releases.
func (ix *Indexer) Search(ctx context.Context, q Query) ([]model.Release, error) {
	if err := ix.ensureLogin(ctx); err != nil {
		return nil, err
	}
	reqs, err := ix.buildRequests(q)
	if err != nil {
		return nil, err
	}
	var all []model.Release
	var firstErr error
	for _, r := range reqs {
		resp, body, err := ix.do(ctx, r.method, r.url, r.form, r.header, r.path.Followredirect)
		if err != nil {
			firstErr = err
			continue
		}
		if ix.loginNeeded(resp, body) {
			ix.loggedIn = false
			if err := ix.ensureLogin(ctx); err != nil {
				return nil, err
			}
			resp, body, err = ix.do(ctx, r.method, r.url, r.form, r.header, r.path.Followredirect)
			if err != nil {
				firstErr = err
				continue
			}
		}
		rels, err := ix.parseResponse(resp, body, r)
		if err != nil {
			diag.Debugf("[%s] unusable answer from %s: %v (start: %.300q)", ix.Name, diag.RedactURL(r.url), err, string(body))
			firstErr = err
			continue
		}
		diag.Debugf("[%s] %d results from %s", ix.Name, len(rels), diag.RedactURL(r.url))
		all = append(all, rels...)
	}
	if len(all) == 0 && firstErr != nil {
		return nil, firstErr
	}
	for i := range all {
		all[i].Indexer = ix.Name
		all[i].IndexerID = ix.ID
		all[i].IndexerPriority = ix.Priority
		all[i].Private = ix.Def.Type == "private"
	}
	return all, nil
}
