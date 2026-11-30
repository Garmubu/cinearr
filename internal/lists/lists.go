// Package lists reads the lists that fill the library, as the import lists
// of Radarr and Sonarr do: Letterboxd, Trakt, TMDB, RSS feeds, JSON lists,
// another Radarr or Sonarr, and the CSV files exported by these sites.
// Each list gives items with whatever ids its source knows; Resolve finds
// their TMDB id.
package lists

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/proxy"
	"cinearr/internal/tmdb"
)

// Media of an item.
const (
	Movie = "movie"
	TV    = "tv"
)

// MaxItems is the most titles read from one list.
const MaxItems = 1000

// Item is a title of a list. Only some of its ids are known, depending on
// the source.
type Item struct {
	Media  string `json:"media,omitempty"` // Movie, TV, or "" when the source does not say
	TmdbID int    `json:"tmdbId,omitempty"`
	ImdbID string `json:"imdbId,omitempty"`
	TvdbID int    `json:"tvdbId,omitempty"`
	Title  string `json:"title,omitempty"`
	Year   int    `json:"year,omitempty"`
}

// Key identifies a title found on TMDB ("movie:27205").
func (it Item) Key() string { return it.Media + ":" + strconv.Itoa(it.TmdbID) }

// Label is the title shown to the user: "Title (Year)", or an id.
func (it Item) Label() string {
	switch {
	case it.Title != "" && it.Year > 0:
		return fmt.Sprintf("%s (%d)", it.Title, it.Year)
	case it.Title != "":
		return it.Title
	case it.ImdbID != "":
		return it.ImdbID
	case it.TvdbID > 0:
		return "TVDB " + strconv.Itoa(it.TvdbID)
	}
	return "TMDB " + strconv.Itoa(it.TmdbID)
}

// Field is a setting of a list.
type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // text, password, select
	Required bool     `json:"required,omitempty"`
	Hint     string   `json:"hint,omitempty"`
	Options  []Option `json:"options,omitempty"` // select
	Default  string   `json:"default,omitempty"`
}

// Option is a choice of a select field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Info describes a kind of list.
type Info struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	Description string  `json:"description"`
	Films       bool    `json:"films"`
	Series      bool    `json:"series"`
	Fields      []Field `json:"fields"`
	// SignUp tells where to get the key.
	SignUp string `json:"signUp,omitempty"`

	fetch func(ctx context.Context, s map[string]string, env Env) ([]Item, error)
}

// Config is a list chosen by the user.
type Config struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// Search starts the automatic search of the films added by the list.
	Search   bool              `json:"search"`
	Settings map[string]string `json:"settings,omitempty"`
}

// Env is what the lists need to be read.
type Env struct {
	HTTP *http.Client
	TMDB *tmdb.Client
	// Memo keeps answers from one sync to the next (the TMDB id of a
	// Letterboxd film, of an IMDb id…); it may be nil.
	Memo map[string]string
	// Quick reads the first page only, without looking titles up (Test).
	Quick bool
}

// Catalog lists the kinds of lists, in the order shown to the user.
func Catalog() []Info {
	return []Info{
		{
			ID: "letterboxd", Name: "Letterboxd", URL: "https://letterboxd.com", Films: true,
			Description: "The watchlist, a list or the films of a Letterboxd member. The list must be public.",
			Fields: []Field{{Key: "url", Label: "Address of the list, or user name", Type: "text", Required: true,
				Hint: "E.g. https://letterboxd.com/name/watchlist/, https://letterboxd.com/name/list/my-list/, or just the user name for the watchlist."}},
			fetch: fetchLetterboxd,
		},
		{
			ID: "trakt", Name: "Trakt", URL: "https://trakt.tv", Films: true, Series: true,
			Description: "The watchlist or a list of a Trakt member (public profile), or the popular, trending or anticipated titles.",
			SignUp:      "https://trakt.tv/oauth/applications/new",
			Fields: []Field{
				{Key: "apiKey", Label: "Client ID", Type: "password", Required: true,
					Hint: "On trakt.tv, Settings › Your API Apps › New application (redirect URI: urn:ietf:wg:oauth:2.0:oob), then copy its Client ID."},
				{Key: "source", Label: "List", Type: "select", Default: "watchlist", Options: []Option{
					{"watchlist", "Watchlist of a member"}, {"list", "List of a member"}, {"popular", "Popular"},
					{"trending", "Trending"}, {"anticipated", "Anticipated"}}},
				{Key: "user", Label: "User name", Type: "text", Hint: "For a watchlist or a list."},
				{Key: "list", Label: "Name or address of the list", Type: "text", Hint: "For a list: e.g. https://trakt.tv/users/name/lists/my-list."},
				{Key: "media", Label: "Titles", Type: "select", Default: "movies", Options: []Option{
					{"movies", "Films"}, {"shows", "Series"}, {"both", "Films and series"}}},
			},
			fetch: fetchTrakt,
		},
		{
			ID: "tmdb", Name: "TMDB", URL: "https://www.themoviedb.org", Films: true, Series: true,
			Description: "A TMDB list, a collection, the films of a person, of a company or of a keyword, or a chart.",
			Fields: []Field{
				{Key: "source", Label: "List", Type: "select", Default: "list", Options: []Option{
					{"list", "List"}, {"collection", "Collection"}, {"person", "Films of a person (actor or director)"},
					{"company", "Films of a company"}, {"keyword", "Films of a keyword"}, {"popular", "Popular films"},
					{"top_rated", "Top rated films"}, {"upcoming", "Upcoming films"}, {"now_playing", "Films now in cinemas"},
					{"tv_popular", "Popular series"}, {"tv_top_rated", "Top rated series"}, {"tv_on_the_air", "Series on the air"}}},
				{Key: "id", Label: "Number or address", Type: "text",
					Hint: "For a list, a collection, a person, a company or a keyword: e.g. https://www.themoviedb.org/collection/10 or 10."},
			},
			fetch: fetchTMDB,
		},
		{
			ID: "rss", Name: "RSS feed", Films: true, Series: true,
			Description: "Any feed whose items carry TMDB or IMDb ids or titles with their year: the Plex watchlist, the diary of a Letterboxd member, IMDb lists…",
			Fields: []Field{{Key: "url", Label: "Address of the feed", Type: "text", Required: true,
				Hint: "Plex watchlist: on app.plex.tv, Settings › Watchlist › RSS feed."}},
			fetch: fetchRSS,
		},
		{
			ID: "custom", Name: "JSON list", Films: true, Series: true,
			Description: "A JSON list at any address, as the custom lists of Radarr and Sonarr: objects with tmdbId, imdbId, tvdbId, or title and year.",
			Fields:      []Field{{Key: "url", Label: "Address", Type: "text", Required: true}},
			fetch:       fetchCustom,
		},
		{
			ID: "stevenlu", Name: "StevenLu", URL: "https://github.com/sjlu/popular-movies", Films: true,
			Description: "Popular films, as Radarr's StevenLu list.",
			Fields:      []Field{{Key: "url", Label: "Address", Type: "text", Default: "https://popular-movies-data.stevenlu.com/movies.json"}},
			fetch:       fetchStevenLu,
		},
		{
			ID: "radarr", Name: "Radarr", URL: "https://radarr.video", Films: true,
			Description: "The films of another Radarr.",
			Fields: []Field{{Key: "url", Label: "Address", Type: "text", Required: true, Hint: "E.g. http://192.168.1.20:7878"},
				{Key: "apiKey", Label: "API key", Type: "password", Required: true, Hint: "In Radarr, Settings › General › Security."}},
			fetch: fetchArr("/api/v3/movie", Movie),
		},
		{
			ID: "sonarr", Name: "Sonarr", URL: "https://sonarr.tv", Series: true,
			Description: "The series of another Sonarr.",
			Fields: []Field{{Key: "url", Label: "Address", Type: "text", Required: true, Hint: "E.g. http://192.168.1.20:8989"},
				{Key: "apiKey", Label: "API key", Type: "password", Required: true, Hint: "In Sonarr, Settings › General › Security."}},
			fetch: fetchArr("/api/v3/series", TV),
		},
	}
}

// Lookup finds a kind of list.
func Lookup(kind string) (Info, bool) {
	for _, i := range Catalog() {
		if i.ID == kind {
			return i, true
		}
	}
	return Info{}, false
}

// Fetch reads a list: its items, without duplicates.
func Fetch(ctx context.Context, cfg Config, env Env) ([]Item, error) {
	info, ok := Lookup(cfg.Kind)
	if !ok {
		return nil, i18n.Errorf("unknown kind of list: %s", cfg.Kind)
	}
	s := map[string]string{}
	for _, f := range info.Fields {
		v := strings.TrimSpace(cfg.Settings[f.Key])
		if v == "" {
			v = f.Default
		}
		if f.Required && v == "" {
			return nil, i18n.Errorf("%s: “%s” is missing", info.Name, i18n.T(f.Label))
		}
		s[f.Key] = v
	}
	if env.HTTP == nil {
		env.HTTP = httpClient
	}
	if env.Memo == nil {
		env.Memo = map[string]string{}
	}
	items, err := info.fetch(ctx, s, env)
	seen := map[string]bool{}
	out := make([]Item, 0, len(items))
	for _, it := range items {
		k := identity(it)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, it)
		if len(out) == MaxItems {
			break
		}
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
}

// identity is the first id of an item, its key in Memo.
func identity(it Item) string {
	switch {
	case it.TmdbID > 0:
		return it.Media + ":" + strconv.Itoa(it.TmdbID)
	case it.ImdbID != "":
		return "imdb:" + it.ImdbID
	case it.TvdbID > 0:
		return "tvdb:" + strconv.Itoa(it.TvdbID)
	case strings.TrimSpace(it.Title) != "":
		return "title:" + it.Media + ":" + strings.ToLower(strings.TrimSpace(it.Title)) + ":" + strconv.Itoa(it.Year)
	}
	return ""
}

var httpClient = proxy.Client(proxy.Metadata, http.Client{Timeout: 30 * time.Second})

// browserAgent is sent to the sites made for browsers (Letterboxd).
const browserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"

// maxBody is the largest answer read.
const maxBody = 16 << 20

// statusError is an answer other than 200; its message is translated.
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

// isNotFound reports whether a page or a list does not exist.
func isNotFound(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.status == http.StatusNotFound
}

// get downloads an address with headers; errors are short and translated,
// the technical detail goes to the log.
func get(ctx context.Context, env Env, u string, header map[string]string) ([]byte, http.Header, error) {
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" || (pu.Scheme != "http" && pu.Scheme != "https") {
		return nil, nil, i18n.Errorf("invalid address: %s", u)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Cinearr")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := env.HTTP.Do(req)
	if err != nil {
		var ne net.Error
		if ctx.Err() != nil || errors.As(err, &ne) && ne.Timeout() {
			return nil, nil, diag.Quiet(i18n.Tf("%s does not answer", pu.Host), err)
		}
		return nil, nil, diag.Quiet(i18n.Tf("%s cannot be reached", pu.Host), err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, nil, diag.Quiet(i18n.Tf("%s cannot be reached", pu.Host), err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return data, resp.Header, nil
	case http.StatusNotFound:
		return nil, nil, &statusError{resp.StatusCode, i18n.Tf("%s: not found (HTTP 404), check the address", pu.Host)}
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, nil, &statusError{resp.StatusCode, i18n.Tf("%s refused the access (HTTP %d): check the key, or that the list is public", pu.Host, resp.StatusCode)}
	}
	return nil, nil, &statusError{resp.StatusCode, i18n.Tf("%s answered with an error (HTTP %d)", pu.Host, resp.StatusCode)}
}

var (
	imdbID  = regexp.MustCompile(`\btt\d{7,9}\b`)
	tmdbURL = regexp.MustCompile(`themoviedb\.org/(movie|tv)/(\d+)`)
	// "Title (2010)" or "Title, 2010"
	titleYear = regexp.MustCompile(`^\s*(.+?)\s*(?:\((\d{4})\)|,\s*(\d{4}))\s*$`)
)

// splitTitle separates a title from its year.
func splitTitle(s string) (string, int) {
	s = strings.TrimSpace(s)
	if m := titleYear.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[2] + m[3])
		if y >= 1870 && y <= 2200 {
			return m[1], y
		}
	}
	return s, 0
}

// mediaOf reads a kind of title written by a site.
func mediaOf(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "movie", "movies", "film", "films", "tv movie", "tvmovie", "short", "video", "feature":
		return Movie, true
	case "tv", "show", "shows", "series", "tv series", "tvseries", "tv mini series", "tv mini-series", "tvminiseries", "tv miniseries", "mini-series", "miniseries":
		return TV, true
	case "tv episode", "tvepisode", "episode", "video game", "videogame", "podcast episode", "podcast series", "person", "season":
		return "", false // not a film nor a series
	}
	return "", true
}
