package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/diag"
)

// searchRoutes adds the manual searches sent as they progress: a stream of
// JSON lines (NDJSON), one each time an indexer answers with every release
// found so far, evaluated and ranked, then a last one with "done". Closing
// the window cancels the request, and with it the search.
func (s *Server) searchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/movies/{id}/search/stream", func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		streamSearch(w, r, func(ctx context.Context, send func(app.SearchProgress)) (*app.SearchResult, error) {
			return s.App.SearchReleases(ctx, id, send)
		})
	})
	mux.HandleFunc("POST /api/series/{id}/search/stream", func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		season, episode := episodeArgs(r)
		streamSearch(w, r, func(ctx context.Context, send func(app.SearchProgress)) (*app.SearchResult, error) {
			return s.App.SearchEpisodeReleases(ctx, id, season, episode, send)
		})
	})
}

// streamSearch runs a search and sends its progress.
func streamSearch(w http.ResponseWriter, r *http.Request, run func(context.Context, func(app.SearchProgress)) (*app.SearchResult, error)) {
	stream(w, r, 2*time.Minute, func(ctx context.Context, send func(any)) error {
		res, err := run(ctx, func(p app.SearchProgress) { send(p) })
		if err == nil {
			send(app.SearchProgress{SearchResult: *res, Done: true})
		}
		return err
	})
}

// stream answers with JSON lines, each one as soon as run sends it. An error
// before the first line is an ordinary error answer (400); after it, a last
// line {"error": …}. ctx ends when the page is closed.
func stream(w http.ResponseWriter, r *http.Request, limit time.Duration, run func(ctx context.Context, send func(any)) error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), limit)
	defer cancel()
	var mu sync.Mutex
	started := false
	enc := json.NewEncoder(w)
	flusher, _ := w.(http.Flusher)
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if !started {
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no") // nginx in front of the server mode passes the lines on
			w.WriteHeader(http.StatusOK)
			started = true
		}
		_ = enc.Encode(v)
		if flusher != nil {
			flusher.Flush()
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			diag.ReportPanic(r.Method+" "+r.URL.Path, rec)
		}
	}()
	err := run(ctx, send)
	if r.Context().Err() != nil {
		return // the page was closed
	}
	if err != nil {
		diag.Printf("[api] %s %s: %s (%s)", r.Method, r.URL.Path, diag.RedactText(diag.Detail(err)), time.Since(start).Round(time.Millisecond))
		mu.Lock()
		defer mu.Unlock()
		if !started {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		} else {
			_ = enc.Encode(map[string]string{"error": err.Error()})
		}
		return
	}
	diag.Debugf("[api] %s %s (%s)", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
}
