package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/i18n"
	"cinearr/internal/player"
	"cinearr/internal/subtitles"
)

// mediaRoutes adds the routes shared by films ("movies") and episodes
// ("series", with season and episode in the query): playback and
// subtitles. ref gives the film or the episode of a request.
func (s *Server) mediaRoutes(h handle, base string, ref func(id int, r *http.Request) app.Ref) {
	route := func(method, path string, fn func(ctx context.Context, m app.Ref, r *http.Request) (any, error)) {
		h(method+" /api/"+base+"/{id}"+path, s.withID(func(ctx context.Context, id int, r *http.Request) (any, error) {
			return fn(ctx, ref(id, r), r)
		}))
	}
	route("POST", "/play", func(ctx context.Context, m app.Ref, r *http.Request) (any, error) {
		if s.ServerMode {
			return nil, errServerMode()
		}
		choice, err := app.ParseSubtitleChoice(r.URL.Query().Get("sub"))
		if err != nil {
			return nil, err
		}
		err = s.App.Play(m, r.URL.Query().Get("live") == "1", choice, r.URL.Query().Get("player"))
		var failed *app.PlayerError
		if errors.As(err, &failed) && failed.Other != "" {
			// the interface offers the other player
			return map[string]string{"failed": failed.Error(), "other": failed.Other, "otherName": player.Name(failed.Other)}, nil
		}
		return nil, err
	})
	route("POST", "/cast", s.startCast)
	route("POST", "/watched", func(_ context.Context, m app.Ref, r *http.Request) (any, error) {
		on, err := readWatched(r)
		if err != nil {
			return nil, err
		}
		return nil, s.App.SetWatched(m, on)
	})
	route("GET", "/subtitles", func(ctx context.Context, m app.Ref, r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		cs, errs, err := s.App.SearchSubtitles(ctx, m)
		return s.subtitleResult(cs, errs, err, s.App.SubtitleLinks(m))
	})
	route("POST", "/subtitles", func(ctx context.Context, m app.Ref, r *http.Request) (any, error) {
		var c subtitles.Candidate
		if err := readJSON(r, &c); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return nil, s.App.DownloadSubtitle(ctx, m, c)
	})
	route("POST", "/subtitles/import", func(ctx context.Context, m app.Ref, r *http.Request) (any, error) {
		data, err := readUpload(r)
		if err != nil {
			return nil, err
		}
		return nil, s.App.ImportSubtitle(m, data, r.URL.Query().Get("name"), r.URL.Query().Get("lang"))
	})
}

// readWatched reads the body {"watched": true} of the marks.
func readWatched(r *http.Request) (bool, error) {
	var v struct {
		Watched bool `json:"watched"`
	}
	err := readJSON(r, &v)
	return v.Watched, err
}

// subtitleResult is the answer of a subtitle search: candidates, provider
// errors, and the search pages of the sites added by the user. Without
// automatic provider, the sites alone are a valid answer.
func (s *Server) subtitleResult(cs []subtitles.Candidate, errs []string, err error, links []subtitles.Link) (any, error) {
	if err != nil {
		if len(links) == 0 {
			return nil, err
		}
		if len(s.App.SubtitleProviders()) > 0 {
			errs = append(errs, err.Error())
		}
	}
	if cs == nil {
		cs = []subtitles.Candidate{}
	}
	if errs == nil {
		errs = []string{}
	}
	return map[string]any{"candidates": cs, "errors": errs, "links": links}, nil
}

// readUpload reads a subtitle file sent by the interface (raw body).
func readUpload(r *http.Request) ([]byte, error) {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 20<<20))
	if err != nil {
		return nil, i18n.New("file too large (20 MB at most)")
	}
	if len(data) == 0 {
		return nil, i18n.New("empty file")
	}
	return data, nil
}
