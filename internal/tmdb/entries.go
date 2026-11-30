package tmdb

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

// Entry is a title of a TMDB list: a user list, a collection, the credits
// of a person, a chart or a discover query (the import lists of Radarr and
// Sonarr).
type Entry struct {
	ID    int    `json:"id"`
	Media string `json:"media"` // "movie" or "tv"
	Title string `json:"title"`
	Year  int    `json:"year"`
	Job   string `json:"job,omitempty"` // crew credits
}

type rawEntry struct {
	ID           int    `json:"id"`
	MediaType    string `json:"media_type"`
	Title        string `json:"title"`
	Name         string `json:"name"`
	ReleaseDate  string `json:"release_date"`
	FirstAirDate string `json:"first_air_date"`
	Job          string `json:"job"`
}

// Entries returns the titles of the JSON array field ("results", "items",
// "parts", "cast", "crew") at path, reading the next pages while there are
// some, up to maxPages. Entries without a media type are films, or series
// when tv is set; people are left out.
func (c *Client) Entries(ctx context.Context, path string, q url.Values, field string, tv bool, maxPages int) ([]Entry, error) {
	var out []Entry
	for p := 1; p <= max(maxPages, 1); p++ {
		v := url.Values{}
		for k, x := range q {
			v[k] = x
		}
		if p > 1 {
			v.Set("page", strconv.Itoa(p))
		}
		var raw map[string]json.RawMessage
		if err := c.get(ctx, path, v, &raw); err != nil {
			return out, err
		}
		var list []rawEntry
		if b, ok := raw[field]; ok {
			if err := json.Unmarshal(b, &list); err != nil {
				return out, err
			}
		}
		for _, r := range list {
			e := Entry{ID: r.ID, Media: r.MediaType, Title: r.Title, Job: r.Job}
			if e.Media == "" {
				e.Media = "movie"
				if tv {
					e.Media = "tv"
				}
			}
			if e.Media != "movie" && e.Media != "tv" || e.ID <= 0 {
				continue // a person in a mixed list
			}
			date := r.ReleaseDate
			if e.Media == "tv" {
				e.Title, date = r.Name, r.FirstAirDate
			}
			if len(date) >= 4 {
				e.Year, _ = strconv.Atoi(date[:4])
			}
			out = append(out, e)
		}
		var pages struct {
			TotalPages int `json:"total_pages"`
		}
		if b, ok := raw["total_pages"]; ok {
			_ = json.Unmarshal(b, &pages.TotalPages)
		}
		if p >= pages.TotalPages || len(list) == 0 {
			break
		}
	}
	return out, nil
}

// Find gives the films and the series of an id of another site: source is
// "imdb_id" or "tvdb_id". Nothing found is not an error.
func (c *Client) Find(ctx context.Context, id, source string) (movies, series []Summary, err error) {
	var r struct {
		MovieResults []Summary   `json:"movie_results"`
		TVResults    []tvSummary `json:"tv_results"`
	}
	if err := c.get(ctx, "/find/"+url.PathEscape(id), url.Values{"external_source": {source}}, &r); err != nil {
		return nil, nil, err
	}
	for i := range r.MovieResults {
		r.MovieResults[i].fill()
	}
	for _, t := range r.TVResults {
		series = append(series, t.summary())
	}
	return r.MovieResults, series, nil
}
