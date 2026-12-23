package api

import (
	"errors"
	"net/http"

	"cinearr/internal/bt"
	"cinearr/internal/i18n"
)

// torrentRoutes adds the routes of the Downloads page: its torrents, their
// files and trackers, and the actions on those of the integrated client.
func (s *Server) torrentRoutes(h handle) {
	h("GET /api/torrents", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.Downloads(), nil
	})
	h("GET /api/torrents/{hash}/files", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.TorrentFiles(r.Context(), r.PathValue("hash"))
	})
	h("GET /api/torrents/{hash}/trackers", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.App.TorrentTrackers(r.Context(), r.PathValue("hash"))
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
			err = s.App.RemoveTorrent(hash, r.URL.Query().Get("files") == "1")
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
