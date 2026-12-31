// Package tmdb is a client for The Movie Database API v3, the metadata
// source used by Radarr. It also provides the IMDb identifier of every film,
// which indexers and subtitle providers use for exact matching.
package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/proxy"
)

// APIBase is the TMDB endpoint (a variable so tests can point it elsewhere).
var APIBase = "https://api.themoviedb.org/3"

// BuiltinKey is the application key given at build time
// (-ldflags "-X cinearr/internal/tmdb.BuiltinKey=…", from the TMDB_API_KEY
// secret of the release workflow). It is used when the user has not entered
// a key of their own. TMDB limits requests per address, so every user has
// their own share.
var BuiltinKey = ""

// builtinRefused is set when TMDB refuses the built-in key (revoked or
// suspended), and cleared by the next request it accepts.
var builtinRefused atomic.Bool

// BuiltinRefused reports whether TMDB refused the built-in key at the last
// request made with it.
func BuiltinRefused() bool { return builtinRefused.Load() }

// ErrBuiltinRefused is returned when TMDB no longer accepts the built-in key.
var ErrBuiltinRefused error = builtinError{}

type builtinError struct{}

func (builtinError) Error() string {
	return i18n.T("TMDB no longer accepts the key provided with Cinearr (it may have been revoked or suspended). To keep using Cinearr, enter your own free TMDB key in Settings › General.")
}

// Client queries TMDB.
type Client struct {
	key      string
	builtin  bool // key is BuiltinKey
	language string
	adult    bool // ShowAdult
	http     *http.Client
	mu       sync.Mutex
	cache    map[string]cached
	rated    ratedLists
}

type cached struct {
	at   time.Time
	data []byte
}

// New creates a client. key is either a v3 API key or a v4 read token;
// without one, the built-in key is used.
func New(key, language string) *Client {
	if language == "" {
		language = "en-US"
	}
	key = strings.TrimSpace(key)
	builtin := false
	if key == "" && BuiltinKey != "" {
		key, builtin = strings.TrimSpace(BuiltinKey), true
	}
	return &Client{key: key, builtin: builtin, language: language, http: proxy.Client(proxy.Metadata, http.Client{Timeout: 20 * time.Second}), cache: map[string]cached{}}
}

// ShowAdult sets whether the search of the interface and the Discover page
// also give the titles TMDB marks as adult (pornographic); they do not
// otherwise. To be called before the client is used.
func (c *Client) ShowAdult(show bool) *Client {
	c.adult = show
	return c
}

// Shows reports whether a title may be shown in the search and in Discover.
func (c *Client) Shows(s Summary) bool { return c.adult || !s.Adult }

// shown removes the titles that must not be shown from a page of a list:
// TMDB may give some even when it is asked not to.
func (c *Client) shown(list []Summary, more bool, err error) ([]Summary, bool, error) {
	return slices.DeleteFunc(list, func(s Summary) bool { return !c.Shows(s) }), more, err
}

// Configured reports whether a key is set (the user's or the built-in one).
func (c *Client) Configured() bool { return c.key != "" }

func errNoKey() error { return i18n.New("TMDB key missing: enter it in Settings") }

// Builtin reports whether the client uses the built-in key.
func (c *Client) Builtin() bool { return c.builtin }

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	return c.read(ctx, path, q, out, true)
}

// read is get for an answer that is not to be kept in memory when keep is false.
func (c *Client) read(ctx context.Context, path string, q url.Values, out any, keep bool) error {
	if !c.Configured() {
		return errNoKey()
	}
	if q == nil {
		q = url.Values{}
	}
	if q.Get("language") == "" {
		q.Set("language", c.language)
	}
	bearer := strings.HasPrefix(c.key, "eyJ")
	if !bearer {
		q.Set("api_key", c.key)
	}
	u := APIBase + path + "?" + q.Encode()
	c.mu.Lock()
	if e, ok := c.cache[u]; ok && time.Since(e.at) < 30*time.Minute {
		c.mu.Unlock()
		return json.Unmarshal(e.data, out)
	}
	c.mu.Unlock()
	var status int
	var data []byte
	for try := 1; ; try++ {
		var err error
		if status, data, err = c.request(ctx, u, bearer); err != nil {
			return err
		}
		if status != http.StatusTooManyRequests || try == maxTries {
			break
		}
	}
	switch status {
	case http.StatusOK:
		if c.builtin {
			builtinRefused.Store(false)
		}
	case http.StatusUnauthorized:
		// invalid, revoked or suspended key (TMDB status codes 3, 7, 10)
		if c.builtin {
			builtinRefused.Store(true)
			return ErrBuiltinRefused
		}
		return i18n.New("TMDB key refused")
	case http.StatusNotFound:
		return i18n.New("not found on TMDB")
	default:
		return fmt.Errorf("TMDB: HTTP %d", status)
	}
	if keep {
		c.mu.Lock()
		if len(c.cache) > 500 {
			c.cache = map[string]cached{}
		}
		c.cache[u] = cached{time.Now(), data}
		c.mu.Unlock()
	}
	return json.Unmarshal(data, out)
}

// request sends one request, when the gate lets it through.
func (c *Client) request(ctx context.Context, u string, bearer bool) (status int, data []byte, err error) {
	leave, err := requests.enter(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer leave()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if bearer {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, diag.Quiet(i18n.T("TMDB unreachable"), err) // the address holds the key
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		requests.hold(retryAfter(resp.Header))
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, data, err
}

// Summary is a search result.
type Summary struct {
	ID               int     `json:"id"`
	Title            string  `json:"title"`
	OriginalTitle    string  `json:"original_title"`
	OriginalLanguage string  `json:"original_language"`
	Overview         string  `json:"overview"`
	ReleaseDate      string  `json:"release_date"`
	PosterPath       string  `json:"poster_path"`
	BackdropPath     string  `json:"backdrop_path"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
	Popularity       float64 `json:"popularity"`
	Year             int     `json:"year"`
	Adult            bool    `json:"adult,omitempty"` // pornographic, says TMDB
}

func (s *Summary) fill() {
	if len(s.ReleaseDate) >= 4 {
		s.Year, _ = strconv.Atoi(s.ReleaseDate[:4])
	}
}

type page struct {
	Results    []Summary `json:"results"`
	Page       int       `json:"page"`
	TotalPages int       `json:"total_pages"`
}

// Search finds films by title (optionally restricted to a year).
func (c *Client) Search(ctx context.Context, query string, year int) ([]Summary, error) {
	list, _, err := c.SearchPage(ctx, query, year, 1)
	return list, err
}

// SearchPage returns one page (20 films) of search results and whether
// more pages exist. It identifies files and titles of import lists:
// ShowAdult changes nothing to it. The interface uses LookupPage.
func (c *Client) SearchPage(ctx context.Context, query string, year, pageNum int) ([]Summary, bool, error) {
	return c.searchPage(ctx, query, year, pageNum, false)
}

func (c *Client) searchPage(ctx context.Context, query string, year, pageNum int, adult bool) ([]Summary, bool, error) {
	q := url.Values{"query": {query}, "include_adult": {strconv.FormatBool(adult)}}
	if year > 0 {
		q.Set("year", strconv.Itoa(year))
	}
	return c.list(ctx, "/search/movie", q, pageNum)
}

// LookupPage is the search of the interface, for films or series: one page
// of results without the titles that must not be shown, how many of them
// were removed, and whether more pages exist (a page may be empty and not
// the last one).
func (c *Client) LookupPage(ctx context.Context, tv bool, query string, year, pageNum int) (list []Summary, hidden int, more bool, err error) {
	search := c.searchPage
	if tv {
		search = c.searchTVPage
	}
	all, more, err := search(ctx, query, year, pageNum, c.adult)
	n := len(all)
	list, more, err = c.shown(all, more, err)
	return list, n - len(list), more, err
}

// Trending returns a page of the films trending this week.
func (c *Client) Trending(ctx context.Context, pageNum int) ([]Summary, bool, error) {
	return c.shown(c.list(ctx, "/trending/movie/week", nil, pageNum))
}

// Popular returns a page of popular films.
func (c *Client) Popular(ctx context.Context, pageNum int) ([]Summary, bool, error) {
	return c.shown(c.list(ctx, "/movie/popular", nil, pageNum))
}

func (c *Client) list(ctx context.Context, path string, q url.Values, pageNum int) ([]Summary, bool, error) {
	if q == nil {
		q = url.Values{}
	}
	if pageNum < 1 {
		pageNum = 1
	}
	if pageNum > 500 { // TMDB limit
		return nil, false, nil
	}
	if pageNum > 1 {
		q.Set("page", strconv.Itoa(pageNum))
	}
	var p page
	if err := c.get(ctx, path, q, &p); err != nil {
		return nil, false, err
	}
	for i := range p.Results {
		p.Results[i].fill()
	}
	return p.Results, pageNum < p.TotalPages && pageNum < 500, nil
}

// Released reports whether the film has come out (its release date, the
// first cinema release for most films, is today or earlier).
func (s Summary) Released(now time.Time) bool {
	if len(s.ReleaseDate) < 10 {
		return false
	}
	d, err := time.Parse("2006-01-02", s.ReleaseDate[:10])
	return err == nil && !d.After(now)
}

// Details is the full record of a film.
type Details struct {
	Summary
	Origin
	ImdbID  string `json:"imdb_id"`
	Runtime int    `json:"runtime"`
	Tagline string `json:"tagline"`
	Status  string `json:"status"`
	Genres  []struct {
		Name string `json:"name"`
	} `json:"genres"`
	AlternativeTitles struct {
		Titles []altTitle `json:"titles"`
	} `json:"alternative_titles"`
	Translations struct {
		Translations []translation `json:"translations"`
	} `json:"translations"`
	Credits Credits `json:"credits"`
	Videos  videos  `json:"videos"`
}

// Origin are the countries of a film or a series: of origin, else of
// production.
type Origin struct {
	OriginCountry       []string `json:"origin_country"`
	ProductionCountries []struct {
		Code string `json:"iso_3166_1"`
	} `json:"production_countries"`
}

// Countries gives the countries of origin (ISO 3166-1 codes), else the
// countries of production.
func (o Origin) Countries() []string {
	out := []string{}
	for _, c := range o.OriginCountry {
		if c = strings.ToUpper(strings.TrimSpace(c)); c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		for _, c := range o.ProductionCountries {
			if code := strings.ToUpper(strings.TrimSpace(c.Code)); code != "" && !slices.Contains(out, code) {
				out = append(out, code)
			}
		}
	}
	return out
}

// Person is an actor or a crew member, with the path of the photo.
type Person struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character,omitempty"`
	Job         string `json:"job,omitempty"`
	ProfilePath string `json:"profile_path,omitempty"`
}

// Credits are the cast and crew of a film or an episode.
type Credits struct {
	Cast       []Person `json:"cast"`
	GuestStars []Person `json:"guest_stars,omitempty"`
	Crew       []Person `json:"crew"`
}

// Movie returns the details of a film, with alternative titles,
// translations, credits and videos.
func (c *Client) Movie(ctx context.Context, id int) (*Details, error) {
	var d Details
	q := url.Values{"append_to_response": {"alternative_titles,translations,credits,videos"}}
	if err := c.get(ctx, "/movie/"+strconv.Itoa(id), q, &d); err != nil {
		return nil, err
	}
	d.fill()
	d.PosterPath = c.OriginalPoster(ctx, false, id, d.OriginalLanguage, d.PosterPath)
	return &d, nil
}

// AllTitles returns every known title (local, original, alternative,
// translations), used to match release names.
func (d *Details) AllTitles() []string {
	return allTitles(d.Title, d.OriginalTitle, d.AlternativeTitles.Titles, d.Translations.Translations)
}

// EnglishTitle returns the English title (the one most trackers use).
func (d *Details) EnglishTitle() string {
	return englishTitle(d.OriginalTitle, d.OriginalLanguage, d.AlternativeTitles.Titles, d.Translations.Translations)
}

// FindByImdb resolves an IMDb id (tt...) to a TMDB film.
func (c *Client) FindByImdb(ctx context.Context, imdb string) (*Summary, error) {
	var r struct {
		MovieResults []Summary `json:"movie_results"`
	}
	if err := c.get(ctx, "/find/"+url.PathEscape(imdb), url.Values{"external_source": {"imdb_id"}}, &r); err != nil {
		return nil, err
	}
	if len(r.MovieResults) == 0 {
		return nil, i18n.Errorf("no film for %s", imdb)
	}
	r.MovieResults[0].fill()
	return &r.MovieResults[0], nil
}
