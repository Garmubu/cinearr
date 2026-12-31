package api

import (
	"context"
	"net/http"
	"time"

	"cinearr/internal/indexer"
)

// indexerListRoutes adds the export and the import of the list of the
// indexers, in a file (docs/indexer-list.md). It holds their passwords: the
// interface makes the file and reads it, so that neither goes through an
// address, a log or a cache.
func (s *Server) indexerListRoutes(h handle) {
	h("POST /api/indexers/export", func(w http.ResponseWriter, r *http.Request) (any, error) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		return s.App.Indexer.Export(ctx, s.App.Store.Settings().Indexers, "Cinearr "+Version, time.Now()), nil
	})
	// what the file holds; nothing is changed
	h("POST /api/indexers/import/check", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, items, _, err := s.openIndexerList(r)
		if err != nil {
			return nil, err
		}
		indexer.CompareList(items, s.App.Store.Settings().Indexers)
		return map[string]any{"exportedBy": list.ExportedBy, "exportedAt": list.ExportedAt, "indexers": items}, nil
	})
	// the import, in a single change of the settings
	h("POST /api/indexers/import", func(w http.ResponseWriter, r *http.Request) (any, error) {
		_, items, replace, err := s.openIndexerList(r)
		if err != nil {
			return nil, err
		}
		st := s.App.Store.Settings()
		indexer.CompareList(items, st.Indexers)
		st.Indexers = indexer.MergeList(items, st.Indexers, replace)
		return map[string]any{"indexers": items}, s.App.Store.SaveSettings(st)
	})
}

// openIndexerList reads the file sent by the interface, and whether the
// indexers configured already are to be replaced.
func (s *Server) openIndexerList(r *http.Request) (*indexer.List, []indexer.ListItem, bool, error) {
	var in struct {
		File    string `json:"file"`
		Replace bool   `json:"replace"`
	}
	if err := readJSON(r, &in); err != nil {
		return nil, nil, false, err
	}
	list, err := indexer.ReadList([]byte(in.File))
	if err != nil {
		return nil, nil, false, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	items, err := s.App.Indexer.CheckList(ctx, list)
	return list, items, in.Replace, err
}
