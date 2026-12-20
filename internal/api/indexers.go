package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/indexer/native"
	"cinearr/internal/proxy"
	"cinearr/internal/subtitles"
)

// indexerRoutes adds the routes of the indexers, the proxy test and the
// sources paused after failures.
func (s *Server) indexerRoutes(h handle) {
	h("GET /api/indexers/definitions", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := s.App.Indexer.Repo.List(r.Context())
		if list == nil {
			list = []indexer.Meta{}
		}
		resp := map[string]any{"definitions": list, "customDir": s.App.Indexer.Repo.CustomDir()}
		if err != nil {
			resp["warning"] = err.Error()
		}
		return resp, nil
	})
	h("GET /api/indexers/definitions/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if r.URL.Query().Get("kind") == "native" {
			return nativeDefinition(r.PathValue("id"))
		}
		def, err := s.App.Indexer.Repo.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		login := ""
		captcha := false
		if def.Login != nil {
			login = def.Login.Method
			captcha = def.Login.Captcha != nil
		}
		return map[string]any{"id": def.ID, "name": def.Name, "description": def.Description, "type": def.Type,
			"language": def.Language, "links": def.Links, "settings": def.Settings, "login": login, "captcha": captcha,
			"imdbSearch": def.SupportsImdbMovieSearch()}, nil
	})
	h("POST /api/indexers/test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var c indexer.Config
		if err := readJSON(r, &c); err != nil {
			return nil, err
		}
		if c.ID == "" {
			c.ID = "test"
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		n, err := s.App.TestIndexer(ctx, c)
		if err != nil {
			return nil, err
		}
		s.App.Indexer.Status.OK(c.ID) // a successful test ends the pause
		return map[string]int{"results": n}, nil
	})
	h("POST /api/proxy/test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var p proxy.Settings
		if err := readJSON(r, &p); err != nil {
			return nil, err
		}
		p, err := proxy.Normalize(p)
		if err != nil {
			return nil, err
		}
		if p.Password == "" && p.Username != "" {
			if cur := s.App.Store.Settings().Proxy; cur.Username == p.Username {
				p.Password = cur.Password
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		through, direct, err := proxy.Test(ctx, p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"through": through, "direct": direct, "same": direct.IP != "" && direct.IP == through.IP}, nil
	})
	// indexers and subtitle providers paused after failures in a row
	h("GET /api/sources/status", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"indexers": s.App.Indexer.Status.All(), "subtitles": subtitles.Pauses.All()}, nil
	})
	h("POST /api/sources/resume", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id := r.URL.Query().Get("id")
		if r.URL.Query().Get("kind") == "subtitles" {
			subtitles.Pauses.OK(id)
		} else {
			s.App.Indexer.Status.OK(id)
		}
		return nil, nil
	})
	// the indexers of the settings, from the most preferred to the least,
	// with whether each one is a private tracker
	h("GET /api/indexers", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		list := indexer.Sorted(s.App.Store.Settings().Indexers)
		for i := range list {
			list[i].Private = s.App.Indexer.IsPrivate(ctx, list[i])
		}
		if list == nil {
			list = []indexer.Config{}
		}
		return list, nil
	})
	h("POST /api/indexers", s.saveIndexer)
	h("DELETE /api/indexers/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id := r.PathValue("id")
		st := s.App.Store.Settings()
		var keep []indexer.Config
		for _, c := range st.Indexers {
			if c.ID != id {
				keep = append(keep, c)
			}
		}
		st.Indexers = keep
		s.App.Indexer.Forget(id)
		return nil, s.App.Store.SaveSettings(st)
	})
}

func (s *Server) saveIndexer(w http.ResponseWriter, r *http.Request) (any, error) {
	var c indexer.Config
	if err := readJSON(r, &c); err != nil {
		return nil, err
	}
	if c.Kind == "" {
		c.Kind = "cardigann"
	}
	if c.Kind == "cardigann" && c.DefinitionID == "" {
		return nil, i18n.New("definition missing")
	}
	if c.Kind == "torznab" && c.BaseURL == "" {
		return nil, i18n.New("Torznab URL missing")
	}
	if c.Kind == "native" && native.Get(c.DefinitionID) == nil {
		return nil, i18n.Errorf("unknown built-in indexer: %s", c.DefinitionID)
	}
	if c.Priority == 0 {
		c.Priority = 25
	}
	st := s.App.Store.Settings()
	if c.ID == "" {
		c.ID = fmt.Sprintf("%s-%d", strings.ToLower(strings.ReplaceAll(firstNonEmpty(c.DefinitionID, "torznab"), " ", "-")), time.Now().UnixNano()%1e9)
		st.Indexers = append(st.Indexers, c)
	} else {
		found := false
		for i := range st.Indexers {
			if st.Indexers[i].ID == c.ID {
				st.Indexers[i] = c
				found = true
			}
		}
		if !found {
			st.Indexers = append(st.Indexers, c)
		}
	}
	s.App.Indexer.Forget(c.ID)
	return c, s.App.Store.SaveSettings(st)
}

// nativeDefinition describes a built-in indexer as the Cardigann
// definitions are described, with its labels translated.
func nativeDefinition(id string) (any, error) {
	d := native.Get(id)
	if d == nil {
		return nil, i18n.Errorf("unknown built-in indexer: %s", id)
	}
	settings := make([]cardigann.SettingsField, len(d.Settings))
	for i, f := range d.Settings {
		f.Label = i18n.T(f.Label)
		if f.Type == "info" {
			f.Default = i18n.T(f.Default)
		}
		if len(f.Options) > 0 {
			opts := make(cardigann.OrderedStrings, len(f.Options))
			for j, kv := range f.Options {
				opts[j] = cardigann.KV{Key: kv.Key, Value: i18n.T(kv.Value)}
			}
			f.Options = opts
		}
		settings[i] = f
	}
	return map[string]any{"id": d.ID, "name": d.Name, "description": d.Description, "type": d.Type(),
		"language": d.Language, "links": d.Links, "settings": settings, "login": "", "captcha": false,
		"imdbSearch": d.Caps.MovieImdb, "native": true}, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
