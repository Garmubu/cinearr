package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/tmdb"
)

// discoverRoutes adds the routes of the Discover page and of the TMDB
// details of a film.
func (s *Server) discoverRoutes(h handle) {
	h("GET /api/discover", s.discover)
	h("GET /api/discover/rows", s.discoverRows)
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
}

// annotate marks the titles already in the library and shows the posters
// in the original language of each title.
func (s *Server) annotate(ctx context.Context, list []tmdb.Summary, tv bool) []summaryOut {
	s.App.TMDB().OriginalPosters(ctx, tv, list)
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

// discoverRows returns the rows of a tab of Discover (top 10 per genre),
// marked like the other lists; when TMDB gave no row at all, its error.
func (s *Server) discoverRows(w http.ResponseWriter, r *http.Request) (any, error) {
	tv := r.URL.Query().Get("kind") == "tv"
	mode := "popular"
	if r.URL.Query().Get("type") != "popular" {
		mode = "trending"
	}
	type rowOut struct {
		Key   string       `json:"key"`
		Title string       `json:"title"`
		Items []summaryOut `json:"items"`
		Error string       `json:"error,omitempty"`
	}
	rows := s.App.TMDB().DiscoverRows(r.Context(), tv, mode, time.Now())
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
		out = append(out, rowOut{Key: row.Key, Title: row.Title, Items: s.annotate(r.Context(), row.Items, tv), Error: row.Error})
	}
	if !ok && firstErr != "" {
		return nil, errors.New(firstErr)
	}
	return map[string]any{"rows": out}, nil
}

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
