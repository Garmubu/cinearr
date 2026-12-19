package lists

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"cinearr/internal/i18n"
)

var (
	guidTmdb = regexp.MustCompile(`^tmdb://(\d+)$`)
	guidTvdb = regexp.MustCompile(`^tvdb://(\d+)$`)
)

// fetchRSS reads an RSS or Atom feed (Radarr's RSS list and Plex watchlist
// RSS).
func fetchRSS(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
	body, _, err := get(ctx, env, s["url"], map[string]string{"Accept": "application/rss+xml, application/xml, text/xml"})
	if err != nil {
		return nil, err
	}
	return parseFeed(body)
}

// parseFeed reads the items of a feed. An item gives, in this order: a TMDB
// id (tmdb:movieId of Letterboxd, a guid "tmdb://…" of Plex, a number as
// guid, a link to themoviedb.org), an IMDb id (guid "imdb://…", a link to
// imdb.com), a TheTVDB id, or its title with the year. The category
// ("movie", "show") tells films from series.
func parseFeed(body []byte) ([]Item, error) {
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = false // missing end tags are added
	d.Entity = xml.HTMLEntity
	var out []Item
	var fields map[string][]string // the item being read
	var stack []string
	found := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if !found {
				return nil, i18n.New("this address is not an RSS feed")
			}
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if name == "rss" || name == "feed" || name == "rdf" {
				found = true
			}
			if name == "item" || name == "entry" {
				fields = map[string][]string{}
			} else if fields != nil {
				for _, a := range t.Attr {
					if a.Name.Local == "href" { // Atom links
						fields["link"] = append(fields["link"], a.Value)
					}
				}
			}
			stack = append(stack, name)
		case xml.CharData:
			if fields != nil && len(stack) > 0 {
				k := stack[len(stack)-1]
				if v := strings.TrimSpace(string(t)); v != "" {
					fields[k] = append(fields[k], v)
				}
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if (name == "item" || name == "entry") && fields != nil {
				if it, ok := feedItem(fields); ok {
					out = append(out, it)
				}
				fields = nil
			}
		}
	}
	if !found {
		return nil, i18n.New("this address is not an RSS feed")
	}
	return out, nil
}

func feedItem(f map[string][]string) (Item, bool) {
	first := func(k string) string {
		if v := f[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	it := Item{}
	for _, l := range f["link"] {
		if strings.Contains(l, "letterboxd.com/") && strings.Contains(l, "/list/") {
			return it, false // a list in a Letterboxd feed, not a film
		}
	}
	for _, c := range f["category"] {
		if m, ok := mediaOf(c); !ok {
			return it, false
		} else if m != "" {
			it.Media = m
		}
	}
	title := first("title")
	// IMDb feeds write the kind in the title (Radarr's RSSImportParser)
	for _, w := range []string{"TV Series", "Mini-Series", "Mini Series"} {
		if strings.Contains(title, w) {
			it.Media = TV
		}
	}
	if strings.Contains(title, "TV Episode") {
		return it, false
	}
	// Letterboxd: <tmdb:movieId>, <letterboxd:filmTitle>, <letterboxd:filmYear>
	if n, err := strconv.Atoi(first("movieid")); err == nil && n > 0 {
		it.Media, it.TmdbID = Movie, n
	}
	if n, err := strconv.Atoi(first("tvid")); err == nil && n > 0 && it.TmdbID == 0 {
		it.Media, it.TmdbID = TV, n
	}
	if t := first("filmtitle"); t != "" {
		it.Title = t
		it.Year, _ = strconv.Atoi(first("filmyear"))
	}
	refs := append(append(append([]string{}, f["guid"]...), f["link"]...), f["description"]...)
	for _, r := range refs {
		r = strings.TrimSpace(r)
		switch {
		case it.TmdbID > 0:
		case guidTmdb.MatchString(r):
			it.TmdbID, _ = strconv.Atoi(guidTmdb.FindStringSubmatch(r)[1])
		case tmdbURL.MatchString(r):
			m := tmdbURL.FindStringSubmatch(r)
			it.Media = m[1]
			it.TmdbID, _ = strconv.Atoi(m[2])
		}
		if it.ImdbID == "" {
			it.ImdbID = imdbID.FindString(r)
		}
		if it.TvdbID == 0 && guidTvdb.MatchString(r) {
			it.TvdbID, _ = strconv.Atoi(guidTvdb.FindStringSubmatch(r)[1])
		}
	}
	// a number as guid is a TMDB id (Radarr's RSS list)
	if g := first("guid"); it.TmdbID == 0 && it.ImdbID == "" && it.TvdbID == 0 {
		if n, err := strconv.Atoi(g); err == nil && n > 0 {
			it.TmdbID = n
		}
	}
	if it.TmdbID > 0 && it.Media == "" {
		it.Media = Movie
	}
	if it.Title == "" {
		t := title
		for _, w := range []string{"(TV Series)", "(TV Mini-Series)", "(TV Mini Series)", "(TV Movie)"} {
			t = strings.ReplaceAll(t, w, "")
		}
		// "Title, 2010 - ★★★★" (Letterboxd diary)
		if i := strings.Index(t, " - "); i > 0 {
			if _, y := splitTitle(t[:i]); y > 0 {
				t = t[:i]
			}
		}
		it.Title, it.Year = splitTitle(t)
	}
	return it, identity(it) != ""
}

// fetchCustom reads a JSON list (Radarr's and Sonarr's custom lists).
func fetchCustom(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
	body, _, err := get(ctx, env, s["url"], map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	return parseJSONList(body, "")
}

// fetchStevenLu reads the popular films of StevenLu (Radarr's StevenLu
// list): objects with title and imdb_id.
func fetchStevenLu(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
	body, _, err := get(ctx, env, s["url"], map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	return parseJSONList(body, Movie)
}

// fetchArr reads the films of a Radarr or the series of a Sonarr through
// its API (Radarr's "Radarr" list, Sonarr's "Sonarr" list).
func fetchArr(path, media string) func(context.Context, map[string]string, Env) ([]Item, error) {
	return func(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
		base := strings.TrimSuffix(strings.TrimSpace(s["url"]), "/")
		if !strings.Contains(base, "://") {
			base = "http://" + base
		}
		body, _, err := get(ctx, env, base+path, map[string]string{"Accept": "application/json", "X-Api-Key": s["apiKey"]})
		if err != nil {
			return nil, err
		}
		return parseJSONList(body, media)
	}
}

// parseJSONList reads an array of objects, or an object holding it
// ("results", "items", "movies", "shows"). Each object gives tmdbId (or
// "id", Radarr's custom list), imdbId, tvdbId, title and year, under the
// usual spellings, and optionally its kind; ids under "ids" (Trakt) work
// too. media is the kind of every title when the source has one only.
func parseJSONList(body []byte, media string) ([]Item, error) {
	var list []map[string]any
	if err := json.Unmarshal(body, &list); err != nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal(body, &obj) != nil {
			return nil, i18n.New("this address does not return a JSON list")
		}
		for _, k := range []string{"results", "items", "movies", "shows", "series", "data"} {
			if b, ok := obj[k]; ok && json.Unmarshal(b, &list) == nil {
				break
			}
		}
		if list == nil {
			return nil, i18n.New("this address does not return a JSON list")
		}
	}
	out := make([]Item, 0, len(list))
	for _, o := range list {
		it, ok := jsonItem(o, media)
		if ok {
			out = append(out, it)
		}
	}
	return out, nil
}

func jsonItem(o map[string]any, media string) (Item, bool) {
	// keys without case nor separators: "tmdb_id", "tmdbId" → "tmdbid"
	v := map[string]any{}
	for k, x := range o {
		v[strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(k))] = x
	}
	if ids, ok := v["ids"].(map[string]any); ok {
		for k, x := range ids {
			v[strings.ToLower(k)+"id"] = x
		}
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			switch x := v[k].(type) {
			case string:
				if s := strings.TrimSpace(x); s != "" {
					return s
				}
			case float64:
				return strconv.FormatFloat(x, 'f', -1, 64)
			}
		}
		return ""
	}
	num := func(keys ...string) int {
		n, _ := strconv.Atoi(str(keys...))
		return n
	}
	it := Item{Media: media}
	if it.Media == "" {
		m, ok := mediaOf(str("mediatype", "media", "type", "kind"))
		if !ok {
			return it, false
		}
		it.Media = m
	}
	it.TmdbID = num("tmdbid", "tmdb", "themoviedbid")
	if it.TmdbID == 0 && media != TV && v["imdbid"] == nil && v["tvdbid"] == nil {
		it.TmdbID = num("id") // Radarr's custom list: "id" is the TMDB id
	}
	it.ImdbID = imdbID.FindString(str("imdbid", "imdb"))
	it.TvdbID = num("tvdbid", "tvdb")
	it.Title = str("title", "name", "originaltitle")
	it.Year = num("year", "releaseyear")
	if it.Year == 0 {
		if d := str("releasedate", "firstairdate", "released"); len(d) >= 4 {
			it.Year, _ = strconv.Atoi(d[:4])
		}
	}
	if it.TmdbID > 0 && it.Media == "" {
		it.Media = Movie
	}
	return it, identity(it) != ""
}
