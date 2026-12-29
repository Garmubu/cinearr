package dlclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const passkey = "0123456789abcdef0123456789abcdef"

// answers serves canned answers of a client: the first key found in the
// request (path, query and body) gives the answer.
func answers(t *testing.T, list [][2]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req := r.URL.String() + " " + string(body)
		for _, a := range list {
			if strings.Contains(req, a[0]) {
				_, _ = io.WriteString(w, a[1])
				return
			}
		}
		t.Errorf("unexpected request %s", req)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The peers, the swarm, the upload rate and the ratio of a torrent, for
// every client, and Unknown for what it does not tell; its trackers
// without the passkey of their address.
func TestPeersAndTrackers(t *testing.T) {
	type values struct {
		seeds, peers, swarmSeeds, swarmPeers int
		up                                   int64
		ratio                                float64
	}
	announce := "https://tracker.org/announce/" + passkey + "?uid=" + passkey
	transmission := func(ratio float64, seeds, peers int) string {
		b, _ := json.Marshal(map[string]any{"result": "success", "arguments": map[string]any{"torrents": []any{map[string]any{
			"hashString": hashA, "name": "Film", "totalSize": 10, "leftUntilDone": 5, "status": 4, "percentDone": .5,
			"peersSendingToUs": 3, "peersGettingFromUs": 5, "rateUpload": 700, "uploadRatio": ratio,
			"trackerStats": []any{
				map[string]any{"announce": announce, "seederCount": seeds, "leecherCount": peers, "hasAnnounced": true, "lastAnnounceSucceeded": true},
				map[string]any{"announce": "udp://down.org:1337/" + passkey, "seederCount": -1, "leecherCount": -1, "hasAnnounced": true, "lastAnnounceResult": "Connection failed " + announce},
				map[string]any{"announce": "http://later.org/a", "seederCount": -1, "leecherCount": -1},
			}}}}})
		return string(b)
	}
	three := []Tracker{
		{Site: "https://tracker.org", Status: TrackerWorking, Seeds: 120, Peers: 40},
		{Site: "udp://down.org:1337", Status: TrackerError, Seeds: Unknown, Peers: Unknown, Message: "Connection failed https://tracker.org"},
		{Site: "http://later.org", Status: TrackerWaiting, Seeds: Unknown, Peers: Unknown},
	}
	uRow := func(ratio, peers, swarmPeers, seeds, swarmSeeds int) string {
		return fmt.Sprintf(`{"torrents":[["%s",201,"Film",10,500,5,2,%d,700,100,60,"",%d,%d,%d,%d,65536,1,5]]}`, hashA, ratio, peers, swarmPeers, seeds, swarmSeeds)
	}
	for _, c := range []struct {
		name, kind string
		answers    [][2]string
		want       values
		trackers   []Tracker
	}{
		{"qBittorrent", QBittorrent, [][2]string{
			{"auth/login", "Ok."},
			{"torrents/info", `[{"hash":"` + hashA + `","state":"downloading","num_seeds":3,"num_leechs":5,"num_complete":120,"num_incomplete":40,"upspeed":700,"ratio":0.25}]`},
			{"torrents/trackers", `[{"url":"** [DHT] **","status":2,"num_seeds":9},{"url":"` + announce + `","status":2,"num_seeds":120,"num_leeches":40},
				{"url":"udp://down.org:1337/` + passkey + `","status":4,"num_seeds":-1,"num_leeches":-1,"msg":"Connection failed ` + announce + `"},
				{"url":"http://later.org/a","status":1,"num_seeds":-1,"num_leeches":-1}]`},
		}, values{3, 5, 120, 40, 700, .25}, three},
		{"qBittorrent, swarm unknown", QBittorrent, [][2]string{
			{"auth/login", "Ok."},
			{"torrents/info", `[{"hash":"` + hashA + `","state":"downloading","num_seeds":0,"num_leechs":0,"num_complete":-1,"num_incomplete":-1,"upspeed":0,"ratio":-1}]`},
			{"torrents/trackers", `[]`},
		}, values{0, 0, Unknown, Unknown, 0, Unknown}, nil},
		{"Transmission", Transmission, [][2]string{{"torrent-get", transmission(.25, 120, 40)}}, values{3, 5, 120, 40, 700, .25}, three},
		{"Transmission, infinite ratio", Transmission, [][2]string{{`"uploadRatio"`, transmission(-2, -1, -1)}, {"torrent-get", `{"result":"success","arguments":{"torrents":[]}}`}},
			values{3, 5, Unknown, Unknown, 700, Unknown}, nil},
		{"Deluge", Deluge, [][2]string{
			{"auth.login", `{"result":true}`}, {"web.connected", `{"result":true}`},
			{"core.get_torrents_status", `{"result":{"x":{"hash":"` + hashA + `","state":"Downloading","total_size":10,"num_seeds":3,"num_peers":5,"total_seeds":120,"total_peers":40,"upload_payload_rate":700.0,"ratio":0.25}}}`},
			{"core.get_torrent_status", `{"result":{"trackers":[{"url":"` + announce + `"},{"url":"http://later.org/` + passkey + `"}],"tracker_host":"tracker.org","tracker_status":"Error: refused ` + announce + `","total_seeds":120,"total_peers":40}}`},
		}, values{3, 5, 120, 40, 700, .25}, []Tracker{
			{Site: "https://tracker.org", Status: TrackerError, Seeds: 120, Peers: 40, Message: "refused https://tracker.org"},
			{Site: "http://later.org", Seeds: Unknown, Peers: Unknown}}},
		{"Deluge, unknown", Deluge, [][2]string{
			{"auth.login", `{"result":true}`}, {"web.connected", `{"result":true}`},
			{"core.get_torrents_status", `{"result":{"x":{"hash":"` + hashA + `","state":"Downloading","total_size":10,"num_peers":0,"total_seeds":-1,"total_peers":-1,"ratio":-1.0}}}`},
			{"core.get_torrent_status", `{"result":{}}`},
		}, values{0, 0, Unknown, Unknown, 0, Unknown}, nil},
		{"µTorrent", UTorrent, [][2]string{
			{"token.html", "<html><div id='token' style='display:none;'>TOK</div></html>"},
			{"list=1", uRow(250, 5, 40, 3, 120)},
			{"getprops", `{"props":[{"hash":"` + hashA + `","trackers":"` + announce + `\r\n\r\nudp://down.org:1337/` + passkey + `\r\n"}]}`},
		}, values{3, 5, 120, 40, 700, .25}, []Tracker{
			{Site: "https://tracker.org", Seeds: Unknown, Peers: Unknown}, {Site: "udp://down.org:1337", Seeds: Unknown, Peers: Unknown}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cl := New(Settings{Kind: c.kind, URL: answers(t, c.answers).URL, Username: "u", Password: "p"})
			list, err := cl.Torrents(context.Background(), []string{hashA})
			if err != nil || len(list) != 1 {
				t.Fatalf("%v %v", list, err)
			}
			x := list[0]
			if got := (values{x.Seeds, x.Peers, x.SwarmSeeds, x.SwarmPeers, x.UpSpeed, x.Ratio}); got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			tr, err := cl.Trackers(context.Background(), hashA)
			if err != nil || !reflect.DeepEqual(tr, c.trackers) {
				t.Errorf("trackers %+v (%v), want %+v", tr, err, c.trackers)
			}
			if s := fmt.Sprint(tr); strings.Contains(s, passkey) {
				t.Errorf("passkey in %s", s)
			}
		})
	}
}

// The bytes sent in all: a value, nothing sent, and a client that does not
// tell. The answer is only given to a request that asks for them.
func TestUploaded(t *testing.T) {
	row := func(key string) func(string) string {
		return func(v string) string {
			if v != "" {
				v = `,"` + key + `":` + v
			}
			return v
		}
	}
	torrent := `"hash":"` + hashA + `","state":"downloading"`
	qbit, transmission, deluge := row("uploaded"), row("uploadedEver"), row("total_uploaded")
	for kind, answer := range map[string]func(v string) [][2]string{
		QBittorrent: func(v string) [][2]string {
			return [][2]string{{"auth/login", "Ok."}, {"torrents/info", `[{` + torrent + qbit(v) + `}]`}}
		},
		Transmission: func(v string) [][2]string {
			return [][2]string{{`"uploadedEver"`, `{"result":"success","arguments":{"torrents":[{"hashString":"` + hashA + `"` + transmission(v) + `}]}}`}}
		},
		Deluge: func(v string) [][2]string {
			return [][2]string{{"auth.login", `{"result":true}`}, {"web.connected", `{"result":true}`}, {`"total_uploaded"`, `{"result":{"x":{` + torrent + deluge(v) + `}}}`}}
		},
		UTorrent: func(v string) [][2]string {
			if v == "" {
				v = "-1" // the list always has its column
			}
			return [][2]string{{"token.html", "<html><div id='token' style='display:none;'>TOK</div></html>"},
				{"list=1", `{"torrents":[["` + hashA + `",201,"Film",10,500,5,` + v + `,250,700,100,60,"",1,2,3,4,65536,1,5]]}`}}
		},
	} {
		for v, want := range map[string]int64{"13314398617": 13314398617, "0": 0, "": Unknown} {
			cl := New(Settings{Kind: kind, URL: answers(t, answer(v)).URL, Username: "u", Password: "p"})
			list, err := cl.Torrents(context.Background(), []string{hashA})
			if err != nil || len(list) != 1 || list[0].Uploaded != want {
				t.Errorf("%s, %q: %+v %v", kind, v, list, err)
			}
		}
	}
}
