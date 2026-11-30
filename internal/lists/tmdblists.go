package lists

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"cinearr/internal/i18n"
	"cinearr/internal/tmdb"
)

// tmdbPages is the most pages of 20 titles read from a TMDB list or
// discover query; the charts are read as five pages (100 titles).
const (
	tmdbPages      = 50
	tmdbChartPages = 5
)

// tmdbRef finds the number in what the user entered: "10", or an address
// such as https://www.themoviedb.org/collection/10-star-wars-collection.
var tmdbRef = regexp.MustCompile(`(?:^|/)(?:list|collection|person|company|keyword)/(\d+)|^\s*(\d+)\s*$`)

// fetchTMDB reads a TMDB list, collection, person, company, keyword or
// chart (Radarr's and Sonarr's TMDb lists).
func fetchTMDB(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
	if env.TMDB == nil || !env.TMDB.Configured() {
		return nil, i18n.New("TMDB key missing: enter it in Settings")
	}
	source := s["source"]
	id := ""
	if m := tmdbRef.FindStringSubmatch(s["id"]); m != nil {
		id = m[1] + m[2]
	}
	needsID := map[string]bool{"list": true, "collection": true, "person": true, "company": true, "keyword": true}
	if needsID[source] && id == "" {
		return nil, i18n.New("TMDB: enter the number or the address of the list")
	}
	pages := tmdbPages
	if env.Quick {
		pages = 1
	}
	var entries []tmdb.Entry
	var err error
	switch source {
	case "list":
		entries, err = env.TMDB.Entries(ctx, "/list/"+id, nil, "items", false, pages)
	case "collection":
		entries, err = env.TMDB.Entries(ctx, "/collection/"+id, nil, "parts", false, 1)
	case "person":
		// the films where the person plays, and those they directed
		entries, err = env.TMDB.Entries(ctx, "/person/"+id+"/movie_credits", nil, "cast", false, 1)
		if err == nil {
			var crew []tmdb.Entry
			crew, err = env.TMDB.Entries(ctx, "/person/"+id+"/movie_credits", nil, "crew", false, 1)
			for _, e := range crew {
				if e.Job == "Director" {
					entries = append(entries, e)
				}
			}
		}
	case "company", "keyword":
		param := map[string]string{"company": "with_companies", "keyword": "with_keywords"}[source]
		q := url.Values{"sort_by": {"popularity.desc"}, param: {id}}
		entries, err = env.TMDB.Entries(ctx, "/discover/movie", q, "results", false, pages)
	case "popular", "top_rated", "upcoming", "now_playing":
		entries, err = env.TMDB.Entries(ctx, "/movie/"+source, nil, "results", false, min(pages, tmdbChartPages))
	case "tv_popular", "tv_top_rated", "tv_on_the_air":
		entries, err = env.TMDB.Entries(ctx, "/tv/"+strings.TrimPrefix(source, "tv_"), nil, "results", true, min(pages, tmdbChartPages))
	default:
		return nil, i18n.Errorf("unknown kind of list: %s", source)
	}
	out := make([]Item, 0, len(entries))
	for _, e := range entries {
		out = append(out, Item{Media: e.Media, TmdbID: e.ID, Title: e.Title, Year: e.Year})
	}
	return out, err
}
