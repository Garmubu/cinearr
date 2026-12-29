package api

import (
	"net/http"

	"cinearr/internal/i18n"
)

// recycleRoutes adds the routes of the Recycle bin tab: the content of the
// recycle bins of the library folders, the return of some of their items to
// the library, and the deletion for good of some of them or of all of them. The
// items are named by the ids of the listing, never by a path: nothing outside
// the bins can be moved or deleted.
func (s *Server) recycleRoutes(h handle) {
	h("GET /api/recycle", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.RecycleBin(), nil
	})
	h("POST /api/recycle/delete", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			IDs []string `json:"ids"`
			All bool     `json:"all"`
		}
		if err := readJSON(r, &req); err != nil {
			return nil, err
		}
		if !req.All && len(req.IDs) == 0 {
			return nil, i18n.New("nothing selected")
		}
		return s.App.DeleteRecycled(req.IDs, req.All)
	})
	// replace are the items that may take the place of a file of the library:
	// without them, the answer lists these and nothing is done
	h("POST /api/recycle/restore", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			IDs     []string `json:"ids"`
			Replace []string `json:"replace"`
		}
		if err := readJSON(r, &req); err != nil {
			return nil, err
		}
		return s.App.RestoreRecycled(r.Context(), req.IDs, req.Replace)
	})
}
