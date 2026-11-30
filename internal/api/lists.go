package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/i18n"
	"cinearr/internal/lists"
)

// listRoutes adds the routes of the import lists: the kinds of lists, their
// state, the test of a list, a sync now and the import of a file.
func (s *Server) listRoutes(h handle) {
	h("GET /api/lists/kinds", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list := lists.Catalog()
		for i := range list {
			k := &list[i]
			k.Name, k.Description = i18n.T(k.Name), i18n.T(k.Description)
			fields := make([]lists.Field, len(k.Fields))
			for j, f := range k.Fields {
				f.Label, f.Hint = i18n.T(f.Label), i18n.T(f.Hint)
				opts := make([]lists.Option, len(f.Options))
				for n, o := range f.Options {
					opts[n] = lists.Option{Value: o.Value, Label: i18n.T(o.Label)}
				}
				f.Options = opts
				fields[j] = f
			}
			k.Fields = fields
		}
		return list, nil
	})
	h("GET /api/lists", func(w http.ResponseWriter, r *http.Request) (any, error) {
		out := s.App.Lists()
		if out == nil {
			out = []app.ListInfo{}
		}
		return out, nil
	})
	h("POST /api/lists/test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var c lists.Config
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		if err := s.App.TestList(ctx, c); err != nil {
			return nil, err
		}
		return map[string]string{"message": i18n.T("the list can be read")}, nil
	})
	h("POST /api/lists/{id}/sync", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.App.SyncList(r.PathValue("id"))
	})
	h("POST /api/lists/file", func(w http.ResponseWriter, r *http.Request) (any, error) {
		data, err := readUpload(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		return nil, s.App.ImportListFile(q.Get("name"), data, q.Get("search") == "1")
	})
}
