package api

import (
	"net/http"
	"os"
	"path/filepath"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/proxy"
)

// libraryRoutes adds the routes of the whole library: the reading of its
// folders and the reset of Cinearr.
func (s *Server) libraryRoutes(h handle) {
	// library scan (also run at each launch)
	h("GET /api/library/scan", func(w http.ResponseWriter, r *http.Request) (any, error) { return s.App.LastScan(), nil })
	h("POST /api/library/scan", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]bool{"started": s.App.StartScan()}, nil
	})
	h("POST /api/reset", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var v struct {
			Players bool `json:"players"`
		}
		if err := readJSON(r, &v); err != nil {
			return nil, err
		}
		var indexers []string
		for _, c := range s.App.Store.Settings().Indexers {
			indexers = append(indexers, c.ID)
		}
		if err := s.App.Store.Reset(); err != nil {
			return nil, err
		}
		s.App.ForgetState(indexers)
		proxy.Set(s.App.Store.Settings().Proxy)
		if v.Players {
			_ = os.RemoveAll(filepath.Join(s.App.Store.Dir(), "players"))
		}
		i18n.SetLanguage("")
		diag.Printf("[app] configuration reset (library emptied, players removed: %v)", v.Players)
		return nil, nil
	})
}
