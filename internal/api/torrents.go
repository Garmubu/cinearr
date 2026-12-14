package api

import (
	"errors"
	"net/http"

	"cinearr/internal/bt"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
)

// torrentRoutes adds the routes of the integrated client: its torrents,
// with their peers, sources and speeds, and the actions on them.
func (s *Server) torrentRoutes(h handle) {
	h("GET /api/torrents", func(w http.ResponseWriter, r *http.Request) (any, error) {
		st := s.App.Store.Settings()
		out := map[string]any{"active": st.Client.Kind == dlclient.Builtin, "torrents": []bt.Status{},
			"proxy": st.Proxy.Torrents && st.Proxy.URL() != nil}
		if e := s.App.Engine(); e != nil && e.Started() {
			out["torrents"] = e.List()
			out["port"] = e.Port()
		}
		return out, nil
	})
	h("POST /api/torrents/{hash}/{action}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		e := s.App.Engine()
		if e == nil || !e.Started() {
			return nil, i18n.New("the integrated client is not started")
		}
		hash := r.PathValue("hash")
		var err error
		switch r.PathValue("action") {
		case "pause":
			err = e.Pause(hash)
		case "resume":
			err = e.Resume(hash)
		case "top":
			err = e.MoveToTop(hash)
		case "stop":
			err = e.StopSeeding(hash)
		case "remove":
			err = e.Remove(hash, r.URL.Query().Get("files") == "1")
		default:
			return nil, i18n.New("invalid request")
		}
		if errors.Is(err, bt.ErrUnknown) {
			return nil, i18n.New("this torrent is no longer in the integrated client")
		}
		if err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
}
