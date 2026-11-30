package lists

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"cinearr/internal/i18n"
)

// traktBase is the Trakt API (a variable for the tests).
var traktBase = "https://api.trakt.tv"

// traktPages is the most pages of 100 titles read from a watchlist or a
// list; the charts are read as one page of 100, as Radarr does.
const traktPages = 10

var traktListURL = regexp.MustCompile(`trakt\.tv/users/([^/?#]+)/lists/([^/?#]+)`)

// traktTitle is a film or a series in the answers of Trakt.
type traktTitle struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
	IDs   struct {
		Imdb string `json:"imdb"`
		Tmdb int    `json:"tmdb"`
		Tvdb int    `json:"tvdb"`
	} `json:"ids"`
}

// fetchTrakt reads a watchlist, a list or a chart of Trakt with the user's
// Client ID: public profiles and lists need no sign-in.
func fetchTrakt(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
	user, list := strings.TrimSpace(s["user"]), strings.TrimSpace(s["list"])
	if m := traktListURL.FindStringSubmatch(list); m != nil {
		user, list = m[1], m[2]
	}
	kinds := []string{"movies"}
	switch s["media"] {
	case "shows":
		kinds = []string{"shows"}
	case "both":
		kinds = []string{"movies", "shows"}
	}
	var out []Item
	for _, kind := range kinds {
		var path string
		pages := traktPages
		switch s["source"] {
		case "watchlist":
			if user == "" {
				return nil, i18n.New("Trakt: enter the user name of the watchlist")
			}
			path = "/users/" + url.PathEscape(user) + "/watchlist/" + kind
		case "list":
			if user == "" || list == "" {
				return nil, i18n.New("Trakt: enter the user name and the name of the list, or the address of the list")
			}
			path = "/users/" + url.PathEscape(user) + "/lists/" + url.PathEscape(traktSlug(list)) + "/items/" + kind
		case "popular", "trending", "anticipated":
			path, pages = "/"+kind+"/"+s["source"], 1
		default:
			return nil, i18n.Errorf("unknown kind of list: %s", s["source"])
		}
		media := Movie
		if kind == "shows" {
			media = TV
		}
		for page := 1; page <= pages; page++ {
			u := traktBase + path + "?limit=100&page=" + strconv.Itoa(page)
			body, h, err := get(ctx, env, u, map[string]string{"Content-Type": "application/json", "trakt-api-version": "2", "trakt-api-key": s["apiKey"]})
			if err != nil {
				return out, err
			}
			items, err := parseTrakt(body, media)
			if err != nil {
				return out, err
			}
			out = append(out, items...)
			total, _ := strconv.Atoi(h.Get("X-Pagination-Page-Count"))
			if page >= total || len(items) == 0 || env.Quick {
				break
			}
		}
	}
	return out, nil
}

// parseTrakt reads an answer of Trakt: entries holding a "movie" or a
// "show" (watchlists, lists, trending), or the titles themselves (popular).
func parseTrakt(body []byte, media string) ([]Item, error) {
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, i18n.New("Trakt: unexpected answer")
	}
	var out []Item
	for _, e := range raw {
		var t traktTitle
		m := media
		switch {
		case e["movie"] != nil:
			_ = json.Unmarshal(e["movie"], &t)
			m = Movie
		case e["show"] != nil:
			_ = json.Unmarshal(e["show"], &t)
			m = TV
		case e["ids"] != nil:
			b, _ := json.Marshal(e)
			_ = json.Unmarshal(b, &t)
		default:
			continue // a season, an episode or a person of a list
		}
		out = append(out, Item{Media: m, TmdbID: t.IDs.Tmdb, ImdbID: t.IDs.Imdb, TvdbID: t.IDs.Tvdb, Title: t.Title, Year: t.Year})
	}
	return out, nil
}

// traktSlug writes a list name the way Trakt writes it in its addresses
// (Radarr's ToUrlSlug: other characters become one dash).
func traktSlug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r > 127 {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}
