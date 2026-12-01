package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
)

// The films and series sent to the interface leave out their alternative
// titles: it never shows them (they serve the searches and the scan), and
// a well-known film has dozens of them, a third of what the film list
// polled every three seconds weighs.

// movieRoutes adds the routes of the films of the library (their playback
// and subtitles are in media.go).
func (s *Server) movieRoutes(h handle) {
	h("GET /api/movies", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list := s.App.Store.Movies()
		for i := range list {
			list[i].AlternativeTitles = nil // not shown
		}
		return list, nil
	})
	h("POST /api/movies", s.addMovie)
	h("GET /api/movies/{id}", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		m, ok := s.App.Store.Movie(id)
		if !ok {
			return nil, i18n.New("film not found")
		}
		m.AlternativeTitles = nil // not shown
		return m, nil
	}))
	h("DELETE /api/movies/{id}", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		return nil, s.App.DeleteMovie(ctx, id, r.URL.Query().Get("files") == "1")
	}))
	h("POST /api/movies/{id}/refresh", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		return nil, s.App.RefreshMovie(ctx, id)
	}))
	h("POST /api/movies/{id}/search", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return s.App.SearchReleases(ctx, id, nil)
	}))
	h("POST /api/movies/{id}/autosearch", s.withID(func(_ context.Context, id int, r *http.Request) (any, error) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if err := s.App.AutoSearch(ctx, id); err != nil {
				s.App.Store.UpdateMovie(id, func(m *model.Movie) { m.StatusMessage = err.Error() })
			}
		}()
		return nil, nil
	}))
	h("POST /api/movies/{id}/grab", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		var rel model.Release
		if err := json.NewDecoder(r.Body).Decode(&rel); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		return nil, s.App.Grab(ctx, id, rel)
	}))
	h("POST /api/movies/{id}/cancel", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		return nil, s.App.CancelDownload(ctx, id, r.URL.Query().Get("blocklist") == "1")
	}))
	h("POST /api/movies/{id}/open-folder", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		m, ok := s.App.Store.Movie(id)
		if !ok || m.File == nil {
			return nil, i18n.New("no file")
		}
		return nil, openFolder(filepath.Dir(m.File.Path))
	}))
	h("POST /api/movies/{id}/subtitles/sync", s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
		return map[string]bool{"changed": s.App.SyncMovieSubtitles(id)}, nil
	}))
	s.mediaRoutes(h, "movies", func(id int, r *http.Request) app.Ref { return app.MovieRef(id) })
}

func (s *Server) addMovie(w http.ResponseWriter, r *http.Request) (any, error) {
	var v struct {
		TmdbID int  `json:"tmdbId"`
		Search bool `json:"search"`
	}
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		return nil, err
	}
	return s.App.AddMovie(r.Context(), v.TmdbID, v.Search)
}
