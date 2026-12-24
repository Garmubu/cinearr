package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cinearr/internal/crossseed"
	"cinearr/internal/dlclient"
	"cinearr/internal/indexer"
	"cinearr/internal/store"
	"cinearr/internal/torrent"
)

// refusingTracker answers as a private tracker that only accepts the
// clients of its list, of which Cinearr is not.
func refusingTracker(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Query().Get("peer_id"), "-qB") {
			w.Write(torrent.Encode(map[string]any{"failure reason": []byte("Your client is not allowed, see http://" + r.Host + r.URL.Path)}))
			return
		}
		w.Write(torrent.Encode(map[string]any{"interval": int64(1800), "peers": []byte{}}))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/announce/" + passkey
}

// withAnnounce gives a .torrent another tracker.
func withAnnounce(t *testing.T, data []byte, announce string) []byte {
	t.Helper()
	v, err := torrent.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	root := v.(map[string]any)
	delete(root, "\x00info-raw")
	delete(root, "announce-list")
	root["announce"] = []byte(announce)
	return torrent.Encode(root)
}

// A cross-seed whose tracker refuses the integrated client is not shown as
// seeding: its page says what the tracker answers, without the passkey. The
// one of a tracker that accepts it stays as it was, and so does the source.
func TestCrossSeedRefused(t *testing.T) {
	f := newCSFixture(t, nil, &store.CrossSeedSettings{Enabled: true, Indexers: []string{"a", "b"}})
	a := f.a
	ctx := context.Background()
	size := int64(filmSize + 3300)
	refuses := newTorznab(t, fakeItem{"Film.2010.1080p.BluRay-GRP", size, withAnnounce(t, withSource(t, f.data, "A"), refusingTracker(t))})
	accepts := newTorznab(t, fakeItem{"Film.2010.1080p.BluRay-GRP", size, withSource(t, f.data, "B")})
	setIndexers(a, torznabConfig("a", "Tracker A", refuses.srv.URL), torznabConfig("b", "Tracker B", accepts.srv.URL))
	a.crossSeedJob(ctx, csJob{ref: MovieRef(27205), source: f.source})

	by := func() map[string]CrossSeed {
		out := map[string]CrossSeed{}
		for _, x := range a.CrossSeedsOf(ctx, MovieRef(27205)) {
			out[x.Indexer] = x
		}
		return out
	}
	waitUntil(t, "the refusal of tracker A", func() bool { return by()["Tracker A"].State == "tracker" })
	got := by()
	if x := got["Tracker A"]; !strings.Contains(x.Error, "Your client is not allowed") {
		t.Errorf("tracker A: %+v", x)
	}
	if x := got["Tracker B"]; x.State != "seeding" || x.Error != "" {
		t.Errorf("tracker B: %+v", x)
	}
	js, _ := json.Marshal(got)
	if bytes.Contains(js, []byte(passkey)) {
		t.Errorf("passkey sent to the interface: %s", js)
	}
	// a refusal removes nothing: the tracker may accept it later
	a.followCrossSeeds(ctx, a.Downloader())
	if n := len(a.crossState().Seeds()); n != 2 {
		t.Errorf("%d cross-seeds left", n)
	}
	if st, ok := a.Engine().Get(f.source); !ok || !st.Done {
		t.Error("the source was touched")
	}
}

// The same with the other clients, from what each one answers.
func TestCrossSeedRefusedClients(t *testing.T) {
	const hash = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	low := strings.ToLower(hash)
	for _, c := range []struct {
		kind    string
		answers [][2]string // part of the request → answer
	}{
		{dlclient.QBittorrent, [][2]string{
			{"auth/login", "Ok."}, {"webapiVersion", "2.11.4"},
			{"torrents/info", `[{"hash":"` + low + `","state":"stalledUP","progress":1,"ratio":0.5}]`},
			{"torrents/trackers", `[{"url":"** [DHT] **","status":2},{"url":"https://a.org/announce","status":4,"msg":"Client not allowed"}]`},
		}},
		{dlclient.Transmission, [][2]string{
			{"torrent-get", `{"result":"success","arguments":{"torrents":[{"hashString":"` + low + `","totalSize":10,"leftUntilDone":0,"percentDone":1,"status":6,"error":2,"errorString":"Client not allowed",
				"trackerStats":[{"announce":"https://a.org/announce","hasAnnounced":true,"lastAnnounceSucceeded":false,"lastAnnounceResult":"Client not allowed"}]}]}}`},
		}},
		{dlclient.Deluge, [][2]string{
			{"auth.login", `{"result":true}`}, {"web.connected", `{"result":true}`},
			{"core.get_torrents_status", `{"result":{"` + low + `":{"hash":"` + low + `","state":"Seeding","total_size":10,"progress":100,"is_finished":true}}}`},
			{"core.get_torrent_status", `{"result":{"trackers":[{"url":"https://a.org/announce"}],"tracker_host":"a.org","tracker_status":"Error: Client not allowed"}}`},
		}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				req := r.URL.String() + string(body)
				for _, x := range c.answers {
					if strings.Contains(req, x[0]) {
						_, _ = io.WriteString(w, x[1])
						return
					}
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()
			a := testApp(t)
			s := a.Store.Settings()
			s.Client = dlclient.Settings{Kind: c.kind, URL: srv.URL, Username: "u", Password: "p"}
			s.Indexers = []indexer.Config{}
			if err := a.Store.SaveSettings(s); err != nil {
				t.Fatal(err)
			}
			a.crossState().Add(crossseed.Seed{Hash: hash, Source: "S", Indexer: "Tracker A", Movie: 27205})
			got := a.CrossSeedsOf(context.Background(), MovieRef(27205))
			if len(got) != 1 || got[0].State != "tracker" || got[0].Error != "Client not allowed" {
				t.Errorf("%+v", got)
			}
		})
	}
}

// Only a torrent that no tracker accepts is refused.
func TestTrackersRefuse(t *testing.T) {
	tr := func(status, message string) dlclient.Tracker {
		return dlclient.Tracker{Status: status, Message: message}
	}
	for _, c := range []struct {
		name    string
		list    []dlclient.Tracker
		refused bool
		message string
	}{
		{"nothing told", nil, false, ""},
		{"refused, DHT not used", []dlclient.Tracker{tr(dlclient.TrackerError, "no"), tr(dlclient.TrackerUnused, "private torrent")}, true, "no"},
		{"refused by both", []dlclient.Tracker{tr(dlclient.TrackerError, ""), tr(dlclient.TrackerError, "no")}, true, "no"},
		{"one works", []dlclient.Tracker{tr(dlclient.TrackerError, "no"), tr(dlclient.TrackerWorking, "")}, false, ""},
		{"not asked yet", []dlclient.Tracker{tr(dlclient.TrackerWaiting, "")}, false, ""},
		{"not told by the client", []dlclient.Tracker{tr(dlclient.TrackerError, "no"), tr("", "")}, false, ""},
	} {
		if refused, message := trackersRefuse(c.list); refused != c.refused || message != c.message {
			t.Errorf("%s: %v %q", c.name, refused, message)
		}
	}
}
