package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cinearr/internal/bt"
	"cinearr/internal/dlclient"
	"cinearr/internal/model"
)

// Integrated client: a torrent has one row, whether its film is being
// downloaded or is in the library; the cross-seeds have none.
func TestDownloadsIntegrated(t *testing.T) {
	f := newCSFixture(t, nil, nil)
	a := f.a
	// a download that waits for its peers, followed by a film
	other, err := bt.MakeTorrent(filepath.Join(f.dl, "Film.2010.1080p.BluRay-GRP", "Subs", "fr.srt"), 1<<20, []string{csTracker(t)})
	if err != nil {
		t.Fatal(err)
	}
	other = withSource(t, other, "X")
	m, _ := bt.ParseTorrent(other)
	hash := m.HexHash()
	if err := a.Downloader().Add(context.Background(), dlclient.AddRequest{File: other, FileName: "y.torrent", Hash: hash, Labels: []string{"indexer:Site"}}); err != nil {
		t.Fatal(err)
	}
	_ = a.Store.PutMovie(model.Movie{TmdbID: 2, Title: "Other", Year: 1950, PosterPath: "/p.jpg", Status: model.StatusDownloading,
		Download: &model.Download{Hash: strings.ToLower(hash), ReleaseTitle: "Other.1950.1080p-GRP", Indexer: "Site", QualityName: "Bluray-1080p", Checked: true, Added: time.Now()}})
	seed := withSource(t, f.data, "S")
	if err := a.Downloader().(dlclient.Seeder).SeedExisting(context.Background(), dlclient.SeedRequest{File: seed, SavePath: f.dl}); err != nil {
		t.Fatal(err)
	}
	if len(a.Engine().List()) != 3 {
		t.Fatalf("%d torrents in the client", len(a.Engine().List()))
	}
	v := a.Downloads()
	if !v.Integrated || v.Port == 0 || len(v.Torrents) != 2 {
		t.Fatalf("%+v", v)
	}
	rows := map[string]TorrentRow{}
	for _, r := range v.Torrents {
		rows[r.Hash] = r
	}
	r := rows[hash]
	if !r.Followed || !r.Integrated || r.Done || r.Title != "Other (1950)" || r.Movie != 2 || r.Poster != "/p.jpg" ||
		r.Name != "Other.1950.1080p-GRP" || r.Indexer != "Site" || r.Peers == nil || r.Ratio == nil || r.Share != nil {
		t.Errorf("download in progress: %+v", r)
	}
	r = rows[f.source]
	if r.Followed || !r.Done || r.Title != "Film (2010)" || r.Movie != 27205 || r.Progress != 1 || r.Share == nil {
		t.Errorf("torrent seeding: %+v", r)
	}
	if v.Freeable != r.Share.Freeable {
		t.Errorf("freeable %d, %+v", v.Freeable, r.Share)
	}
	files, err := a.TorrentFiles(context.Background(), f.source)
	if err != nil || len(files) != 2 || files[0].Size+files[1].Size != filmSize+3300 {
		t.Errorf("files %+v %v", files, err)
	}
	if _, err := a.TorrentFiles(context.Background(), strings.Repeat("EF", 20)); err == nil {
		t.Error("files of a torrent that is not in the list")
	}
}

// Another client: only the downloads followed by Cinearr, and nothing in
// place of the values it does not tell.
func TestDownloadsExternal(t *testing.T) {
	const hash = "0123456789ABCDEF0123456789ABCDEF01234567"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			w.Write([]byte("Ok."))
		case "/api/v2/app/webapiVersion":
			w.Write([]byte("2.11.4"))
		case "/api/v2/torrents/info":
			w.Write([]byte(`[{"hash":"` + strings.ToLower(hash) + `","state":"downloading","size":1000,"progress":0.5,"dlspeed":100,"num_seeds":3,"num_leechs":0,
				"num_complete":-1,"num_incomplete":40,"upspeed":0,"ratio":0.1,"eta":60}]`))
		case "/api/v2/torrents/files":
			w.Write([]byte(`[{"name":"Film/Film.mkv","size":1000}]`))
		}
	}))
	defer srv.Close()
	a := testApp(t)
	s := a.Store.Settings()
	s.SetupDone, s.Client = true, dlclient.Settings{Kind: dlclient.QBittorrent, URL: srv.URL}
	_ = a.Store.SaveSettings(s)
	_ = a.Store.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks", Downloads: []model.SeriesDownload{{Label: "S02E01",
		Download: model.Download{Hash: hash, ReleaseTitle: "Twin.Peaks.S02E01", Checked: true}, Episodes: []model.EpisodeKey{{Season: 2, Episode: 1}}}}})
	a.syncDownloads(context.Background())
	v := a.Downloads()
	if v.Integrated || len(v.Torrents) != 1 {
		t.Fatalf("%+v", v)
	}
	js, _ := json.Marshal(v.Torrents[0])
	var row map[string]any
	_ = json.Unmarshal(js, &row)
	for k, want := range map[string]any{"title": "Twin Peaks · S02E01", "series": 1920.0, "state": "downloading", "seeds": 3.0, "peers": 0.0,
		"swarmPeers": 40.0, "upRate": 0.0, "ratio": .1, "downRate": 100.0, "followed": true, "swarmSeeds": nil} {
		if row[k] != want {
			t.Errorf("%s = %v, want %v", k, row[k], want)
		}
	}
	if files, err := a.TorrentFiles(context.Background(), hash); err != nil || len(files) != 1 {
		t.Errorf("files %v %v", files, err)
	}
}

// The passkey of the address of a tracker never reaches the interface,
// not even in the error of a tracker that does not answer.
func TestDownloadsPasskey(t *testing.T) {
	f := newCSFixture(t, nil, nil)
	a := f.a
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	data, err := bt.MakeTorrent(filepath.Join(f.dl, "Film.2010.1080p.BluRay-GRP", "Subs", "fr.srt"), 1<<20,
		[]string{gone.URL + "/announce/" + passkey + "?key=" + passkey})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := bt.ParseTorrent(data)
	if err := a.Downloader().Add(context.Background(), dlclient.AddRequest{File: data, FileName: "y.torrent", Hash: m.HexHash()}); err != nil {
		t.Fatal(err)
	}
	var row TorrentRow
	waitUntil(t, "error of the tracker", func() bool {
		for _, r := range a.Downloads().Torrents {
			if r.Hash == m.HexHash() {
				row = r
			}
		}
		return row.TrackerError != ""
	})
	trackers, err := a.TorrentTrackers(context.Background(), m.HexHash())
	if err != nil || len(trackers) != 1 || trackers[0].Site != gone.URL || trackers[0].Status != dlclient.TrackerError || trackers[0].Message == "" {
		t.Errorf("trackers %+v %v", trackers, err)
	}
	js, _ := json.Marshal([]any{a.Downloads(), trackers})
	if strings.Contains(string(js), passkey) {
		t.Errorf("passkey sent to the interface: %s", js)
	}
}

// The data written by this version stay readable: the new values of a
// download are optional.
func TestDownloadOptionalFields(t *testing.T) {
	js, _ := json.Marshal(model.Download{Hash: "A"})
	for _, k := range []string{"peers", "swarmSeeds", "swarmPeers", "upSpeed", "ratio"} {
		if strings.Contains(string(js), `"`+k+`"`) {
			t.Errorf("%s written though unknown", k)
		}
	}
}
