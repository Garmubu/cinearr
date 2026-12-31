package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/tmdb"
)

// discoverRoutes adds the routes of the Discover page and of the TMDB
// details of a film.
func (s *Server) discoverRoutes(h handle) {
	h("GET /api/discover", s.discover)
	h("GET /api/discover/rows", s.discoverRows)
	h("GET /api/discover/genre", s.discoverGenre)
	h("GET /api/discover/posters", s.discoverPosters)
	h("GET /api/lookup", s.lookup)
	h("GET /api/tmdb/tv/{id}", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		return s.App.TMDB().TV(ctx, id)
	}))
	h("GET /api/tmdb/{id}", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		return s.App.TMDB().Movie(ctx, id)
	}))
}

type summaryOut struct {
	tmdb.Summary
	InLibrary bool   `json:"inLibrary"`
	Status    string `json:"status,omitempty"`
	Upcoming  bool   `json:"upcoming,omitempty"` // not released yet
	Kind      string `json:"kind"`               // movie or tv
	// PosterWait: the poster is still to be asked (GET /api/discover/posters);
	// the one given here is only for when TMDB has no other
	PosterWait bool `json:"posterWait,omitempty"`
}

// annotate marks the titles already in the library and shows the posters
// in the original language of each title.
func (s *Server) annotate(ctx context.Context, list []tmdb.Summary, tv bool) []summaryOut {
	s.App.TMDB().OriginalPosters(ctx, tv, list)
	return s.mark(list, tv)
}

// mark marks the titles already in the library and those not released yet.
func (s *Server) mark(list []tmdb.Summary, tv bool) []summaryOut {
	lib := map[int]string{}
	if tv {
		for _, x := range s.App.Store.AllSeries() {
			lib[x.TmdbID] = "series"
		}
	} else {
		for _, m := range s.App.Store.Movies() {
			lib[m.TmdbID] = m.Status
		}
	}
	out := make([]summaryOut, 0, len(list))
	now := time.Now()
	for _, x := range list {
		st, ok := lib[x.ID]
		out = append(out, summaryOut{Summary: x, InLibrary: ok, Status: st, Upcoming: !x.Released(now), Kind: map[bool]string{true: "tv", false: "movie"}[tv]})
	}
	return out
}

// markPosters is mark with the posters already known: the others are left to be
// asked.
func (s *Server) markPosters(c *tmdb.Client, list []tmdb.Summary, tv bool) []summaryOut {
	out := s.mark(list, tv)
	for i := range out {
		path, known := c.Poster(tv, out[i].Summary)
		out[i].PosterPath, out[i].PosterWait = path, !known
	}
	return out
}

// discoverRows returns the rows of a tab of Discover (top 10 per genre, or the
// people), marked like the other lists, without waiting for the posters; when TMDB
// gave no row at all, its error. The first rows come alone: when more is true,
// rest=1 gives the others once they are known. With ahead=1, the tab is prepared,
// posters included, behind what the user is waiting for.
func (s *Server) discoverRows(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	tab := tmdb.Tab{Kind: "movie", Mode: "trending"}
	if kind := q.Get("kind"); kind == "tv" || kind == "person" {
		tab.Kind = kind
	}
	if q.Get("type") == "popular" {
		tab.Mode = "popular"
	}
	type rowOut struct {
		Key    string       `json:"key"`
		Title  string       `json:"title"`
		Items  []summaryOut `json:"items"`
		People []personOut  `json:"people"`
		Error  string       `json:"error,omitempty"`
	}
	c, d := s.App.TMDB(), s.App.Discover()
	var rows []tmdb.Row
	var more bool
	var err error
	switch {
	case q.Get("ahead") == "1":
		rows, err = d.Ahead(r.Context(), c, tab)
	case q.Get("rest") == "1":
		rows, err = d.Rest(r.Context(), c, tab)
	default:
		rows, more, err = d.Rows(r.Context(), c, tab)
	}
	if err != nil {
		return nil, err
	}
	out := make([]rowOut, 0, len(rows))
	var firstErr string
	ok := false
	for _, row := range rows {
		if row.Error != "" && firstErr == "" {
			firstErr = row.Error
		}
		if row.Error == "" {
			ok = true
		}
		out = append(out, rowOut{Key: row.Key, Title: row.Title, Items: s.markPosters(c, row.Items, tab.Kind == "tv"), People: peopleOut(row.People), Error: row.Error})
	}
	if !ok && firstErr != "" {
		return nil, errors.New(firstErr)
	}
	return map[string]any{"rows": out, "more": more}, nil
}

// discoverGenre returns a part of the titles of a genre (genre=action, sort=popularity,
// rating or date): the first one, or the one that the answer before named
// (next). Their posters are asked apart, like those of the rows.
func (s *Server) discoverGenre(w http.ResponseWriter, r *http.Request) (any, error) {
	q, c := r.URL.Query(), s.App.TMDB()
	tv := q.Get("kind") == "tv"
	p, err := c.Genre(r.Context(), tv, q.Get("genre"), q.Get("sort"), q.Get("next"), time.Now())
	if err != nil {
		return nil, err
	}
	return map[string]any{"title": p.Title, "results": s.markPosters(c, p.Items, tv), "next": p.Next}, nil
}

// maxPosters is the most posters given at once (a row has ten titles).
const maxPosters = 20

// discoverPosters gives the posters, in the original language, of titles of
// the rows (titles=129:ja,27205:en), by TMDB id. A title without such a
// poster, or that TMDB could not give, is left out.
func (s *Server) discoverPosters(w http.ResponseWriter, r *http.Request) (any, error) {
	tv := r.URL.Query().Get("kind") == "tv"
	var list []tmdb.Summary
	for _, t := range strings.Split(r.URL.Query().Get("titles"), ",") {
		id, language, _ := strings.Cut(t, ":")
		n, err := strconv.Atoi(id)
		if err != nil || n <= 0 || !languageCode.MatchString(language) || len(list) == maxPosters {
			return nil, i18n.New("invalid identifier")
		}
		list = append(list, tmdb.Summary{ID: n, OriginalLanguage: language})
	}
	s.App.TMDB().OriginalPosters(r.Context(), tv, list)
	out := map[string]string{}
	for _, x := range list {
		if x.PosterPath != "" {
			out[strconv.Itoa(x.ID)] = x.PosterPath
		}
	}
	return map[string]any{"posters": out}, nil
}

// languageCode is a language as TMDB gives it (ISO 639-1).
var languageCode = regexp.MustCompile(`^[a-z]{2,3}$`)

func (s *Server) discover(w http.ResponseWriter, r *http.Request) (any, error) {
	c := s.App.TMDB()
	pageNum, _ := strconv.Atoi(r.URL.Query().Get("page"))
	tv := r.URL.Query().Get("kind") == "tv"
	fetch := c.Trending
	switch {
	case tv && r.URL.Query().Get("type") == "popular":
		fetch = c.PopularTV
	case tv:
		fetch = c.TrendingTV
	case r.URL.Query().Get("type") == "popular":
		fetch = c.Popular
	}
	list, more, err := fetch(r.Context(), pageNum)
	if err != nil {
		return nil, err
	}
	// films not yet in cinemas (series not yet aired) cannot be
	// downloaded: leave them out
	now := time.Now()
	released := list[:0]
	for _, x := range list {
		if x.Released(now) {
			released = append(released, x)
		}
	}
	return map[string]any{"results": s.annotate(r.Context(), released, tv), "more": more}, nil
}

func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (any, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return map[string]any{"results": []summaryOut{}, "more": false}, nil
	}
	c := s.App.TMDB()
	pageNum, _ := strconv.Atoi(r.URL.Query().Get("page"))
	tv := r.URL.Query().Get("kind") == "tv"
	// IMDb id or IMDb URL
	if i := strings.Index(q, "tt"); i >= 0 && pageNum <= 1 {
		id := q[i:]
		end := 2
		for end < len(id) && id[end] >= '0' && id[end] <= '9' {
			end++
		}
		if end >= 9 {
			find := c.FindByImdb
			if tv {
				find = c.FindTVByImdb
			}
			if m, err := find(r.Context(), id[:end]); err == nil {
				list := []tmdb.Summary{}
				if c.Shows(*m) {
					list = append(list, *m)
				}
				return map[string]any{"results": s.annotate(r.Context(), list, tv), "more": false}, nil
			}
		}
	}
	year := 0
	if f := strings.Fields(q); len(f) > 1 {
		if y, err := strconv.Atoi(f[len(f)-1]); err == nil && y > 1880 && y < 2100 {
			year = y
			q = strings.Join(f[:len(f)-1], " ")
		}
	}
	list, hidden, more, err := c.LookupPage(r.Context(), tv, q, year, pageNum)
	if err != nil {
		return nil, err
	}
	// hidden: a page without anything new is not the end of the results
	return map[string]any{"results": s.annotate(r.Context(), list, tv), "hidden": hidden, "more": more}, nil
}
