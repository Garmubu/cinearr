package api

import (
	"context"
	"net/http"
	"time"

	"cinearr/internal/app"
)

// castRoutes are those of the televisions (app/cast.go); a film or an episode is sent with
// the route /cast of mediaRoutes.
func (s *Server) castRoutes(h handle) {
	h("GET /api/cast/devices", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		return s.App.CastDevices(ctx)
	})
	h("POST /api/cast", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var v struct {
			Action string  `json:"action"`
			Value  float64 `json:"value"`
		}
		if err := readJSON(r, &v); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		return nil, s.App.ControlCast(ctx, v.Action, v.Value)
	})
}

// startCast sends a film or an episode to the television "device", with the subtitle
// "sub".
func (s *Server) startCast(ctx context.Context, m app.Ref, r *http.Request) (any, error) {
	choice, err := app.ParseSubtitleChoice(r.URL.Query().Get("sub"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return nil, s.App.StartCast(ctx, m, r.URL.Query().Get("device"), choice)
}
