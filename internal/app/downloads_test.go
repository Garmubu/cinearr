package app

import (
	"context"
	"testing"

	"cinearr/internal/dlclient"
	"cinearr/internal/model"
)

// A torrent deleted by the user in the client is forgotten: the film goes
// back to "wanted", without blocklist nor new search.
func TestTorrentRemovedFromClient(t *testing.T) {
	srv := fakeQBittorrent(t, "[]", "[]")
	a := testApp(t)
	st := a.Store
	s := st.Settings()
	s.SetupDone = true
	s.AutoGrab = true
	s.Client = dlclient.Settings{Kind: dlclient.QBittorrent, URL: srv.URL}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	_ = st.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Status: model.StatusDownloading,
		Download: &model.Download{Hash: "0123456789ABCDEF0123456789ABCDEF01234567", ReleaseTitle: "Film.2020.1080p"}})
	for i := 0; i < 12; i++ {
		a.syncDownloads(context.Background())
	}
	m, _ := st.Movie(1)
	if m.Download != nil || m.Status != model.StatusWanted {
		t.Fatalf("movie = %+v", m)
	}
	if len(st.Blocklist()) != 0 {
		t.Fatal("release blocklisted")
	}
}
