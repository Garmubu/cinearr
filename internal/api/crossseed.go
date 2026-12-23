package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/i18n"
)

// crossSeedRoutes adds the routes of the cross-seed: the cross-seeds of a
// film or a series, the search from its page with its result, their
// removal, and the reports of all the searches (Activity). The
// interface only calls them when the option is on (or, to offer their
// removal, right after it was turned off).
func (s *Server) crossSeedRoutes(h handle) {
	h("GET /api/crossseeds", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ref, err := crossRef(r)
		if err != nil {
			return nil, err
		}
		reports, searching := s.App.CrossSeedReports(ref)
		return map[string]any{"seeds": s.App.CrossSeedsOf(r.Context(), ref), "reports": reports, "searching": searching}, nil
	})
	h("GET /api/crossseeds/activity", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.CrossSeedActivity(), nil
	})
	h("GET /api/crossseeds/scope", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.CrossSeedScope(r.Context())
	})
	h("GET /api/crossseeds/state", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"count": s.App.CrossSeedCount(), "problem": s.App.CrossSeedProblem()}, nil
	})
	h("POST /api/crossseeds/search", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ref, err := crossRef(r)
		if err != nil {
			return nil, err
		}
		season, _ := strconv.Atoi(r.URL.Query().Get("season"))
		at := time.Now()
		n, err := s.App.SearchCrossSeeds(ref, season)
		if err != nil {
			return nil, err
		}
		return map[string]any{"count": n, "at": at}, nil
	})
	h("POST /api/crossseeds/{hash}/remove", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if err := s.App.RemoveCrossSeed(r.Context(), r.PathValue("hash")); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
	h("POST /api/crossseeds/remove-all", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		n, err := s.App.RemoveAllCrossSeeds(ctx)
		if err != nil && n == 0 {
			return nil, err
		}
		return map[string]int{"removed": n}, nil
	})
}

func crossRef(r *http.Request) (app.Ref, error) {
	q := r.URL.Query()
	if id, err := strconv.Atoi(q.Get("movie")); err == nil && id > 0 {
		return app.MovieRef(id), nil
	}
	if id, err := strconv.Atoi(q.Get("series")); err == nil && id > 0 {
		return app.SeriesRef(id), nil
	}
	return app.Ref{}, i18n.New("invalid request")
}
