package api

import (
	"encoding/json"
	"io"
	"net/http"

	"cinearr/internal/i18n"
)

// recycleRoutes adds the routes of the Recycle bin tab: the content of the
// recycle bins of the library folders, and the deletion for good of some
// of their items or of all of them. The items are named by the ids of the
// listing, never by a path: nothing outside the bins can be deleted.
func (s *Server) recycleRoutes(h handle) {
	h("GET /api/recycle", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.RecycleBin(), nil
	})
	h("POST /api/recycle/delete", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			IDs []string `json:"ids"`
			All bool     `json:"all"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			return nil, i18n.New("invalid request")
		}
		if !req.All && len(req.IDs) == 0 {
			return nil, i18n.New("nothing selected")
		}
		return s.App.DeleteRecycled(req.IDs, req.All)
	})
}
