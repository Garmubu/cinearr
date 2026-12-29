package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"cinearr/internal/bt"
	"cinearr/internal/bt/dht"
	"cinearr/internal/bt/portmap"
	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/proxy"
	"cinearr/internal/torrent"
)

func TestMain(m *testing.M) {
	if a := os.Getenv("CINEARR_FAKE_PLAYER"); a != "" {
		fakePlayerProcess(a) // started again as the Cinearr player
		return
	}
	dht.Bootstrap = nil // never the real network
	portmap.System = portmap.Network{}
	os.Exit(m.Run())
}

// dhtSeeder shares files through the DHT only, and makes its node the one
// the client of the test starts from. It returns the magnet link.
func dhtSeeder(t *testing.T, files map[string]int64) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "Heat.1995.1080p.BluRay-GRP")
	for name, size := range files {
		touchSize(t, filepath.Join(root, name), size)
	}
	port, links := seeder(t, nil, root)
	dht.Bootstrap = []string{"127.0.0.1:" + strconv.Itoa(port)}
	t.Cleanup(func() { dht.Bootstrap = nil })
	return links[0]
}

// seeder is a client that shares the folders roots, told to trackers or, without
// any, to the DHT.
func seeder(t *testing.T, trackers []string, roots ...string) (port int, links []string) {
	t.Helper()
	s := bt.NewSession(t.TempDir(), t.Logf)
	port = freePort()
	s.Configure(bt.Config{Port: port, DHT: len(trackers) == 0, RatioLimit: -1})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for _, root := range roots {
		data, err := bt.MakeTorrent(root, 4<<20, trackers)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := s.AddTorrent(data, bt.AddOptions{SavePath: filepath.Dir(root)})
		if err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "shared", func() bool { st, _ := s.Get(hash); return st.State == bt.StateSeeding })
		link := "magnet:?xt=urn:btih:" + hash
		for _, u := range trackers {
			link += "&tr=" + url.QueryEscape(u)
		}
		links = append(links, link)
	}
	return port, links
}

func magnetApp(t *testing.T) *App {
	a := testApp(t)
	t.Cleanup(a.Close)
	s := a.Store.Settings()
	s.SetupDone, s.LibraryPath = true, filepath.Join(t.TempDir(), "films")
	s.Client = dlclient.Settings{Kind: dlclient.Builtin, SavePath: t.TempDir(), Port: freePort(), RatioLimit: -1}
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	_ = a.Store.PutMovie(model.Movie{TmdbID: 949, Title: "Heat", Year: 1995, Status: model.StatusWanted})
	return a
}

// A magnet link without a tracker goes through the same safety check as the
// others: its file list, received from a peer of the DHT, is refused with
// its files deleted, and the release goes on the blocklist.
func TestMagnetWithoutTrackerChecked(t *testing.T) {
	link := dhtSeeder(t, map[string]int64{"Heat.1995.1080p.BluRay-GRP.mkv": 60 << 20, "Codec.exe": 1000})
	a := magnetApp(t)
	rel := model.Release{Title: "Heat.1995.1080p.BluRay-GRP", MagnetURL: link, Indexer: "Site", Size: 60 << 20}
	dl, err := a.send(context.Background(), MovieRef(949), rel)
	if err != nil {
		t.Fatal(err)
	}
	a.Store.UpdateMovie(949, func(m *model.Movie) { m.Status, m.Download = model.StatusDownloading, dl })
	waitUntil(t, "refused", func() bool {
		a.syncDownloads(context.Background())
		return len(a.Store.Blocklist()) == 1
	})
	if b := a.Store.Blocklist()[0]; !strings.Contains(b.Reason, "Codec.exe") {
		t.Errorf("reason: %s", b.Reason)
	}
	if n := len(a.Engine().List()); n != 0 {
		t.Errorf("%d torrents left in the client", n)
	}
	if left, _ := filepath.Glob(filepath.Join(a.Store.Settings().Client.SavePath, "*")); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

// Where a magnet link comes from goes to the client: without a tracker, one
// of a private site is refused, and so is any while the proxy is active.
func TestMagnetWithoutTrackerRefused(t *testing.T) {
	a := magnetApp(t)
	rel := model.Release{Title: "Heat.1995.1080p.BluRay-GRP", MagnetURL: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Indexer: "Site"}
	private := rel
	private.Private = true
	if _, err := a.send(context.Background(), MovieRef(949), private); err == nil || !strings.Contains(err.Error(), "private site") {
		t.Errorf("private site: %v", err)
	}
	if _, err := a.send(context.Background(), MovieRef(949), rel); err != nil {
		t.Errorf("public site: %v", err)
	}
	s := a.Store.Settings()
	s.Proxy = proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: 9, Torrents: true}
	_ = a.Store.SaveSettings(s)
	rel.MagnetURL = "magnet:?xt=urn:btih:" + strings.Repeat("cd", 20)
	if _, err := a.send(context.Background(), MovieRef(949), rel); err == nil || !strings.Contains(err.Error(), "proxy") {
		t.Errorf("through the proxy: %v", err)
	}
	if v := a.Downloads(); v.DHT != bt.DHTProxy {
		t.Errorf("DHT of the page: %q", v.DHT)
	}
	list, err := a.TorrentTrackers(context.Background(), strings.Repeat("AB", 20))
	if err != nil || len(list) != 1 || list[0].Site != "DHT" || list[0].Status != dlclient.TrackerUnused || list[0].Message == "" {
		t.Errorf("trackers: %+v, %v", list, err)
	}
}

// A better release whose files have the same names takes the place of the first
// one in the library as usual: the first one goes to the recycle bin as it was,
// and goes on seeding from its own files.
func TestUpgradeSameNames(t *testing.T) {
	const name = "Heat.1995.1080p.BluRay-GRP"
	release := func(mark string) (root string, film []byte) {
		root = filepath.Join(t.TempDir(), name)
		film = append(append([]byte{}, videoStart...), bytes.Repeat([]byte(mark), 52<<20/len(mark))...)
		write(t, filepath.Join(root, name+".mkv"), film)
		return root, film
	}
	first, film1 := release("first release ")
	second, film2 := release("a better release ")
	var port atomic.Int64
	tracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers := binary.BigEndian.AppendUint16([]byte{127, 0, 0, 1}, uint16(port.Load()))
		_, _ = w.Write(torrent.Encode(map[string]any{"interval": 60, "complete": 1, "peers": peers}))
	}))
	defer tracker.Close()
	n, links := seeder(t, []string{tracker.URL + "/announce"}, first, second)
	port.Store(int64(n))
	a := magnetApp(t)
	s := a.Store.Settings()
	s.MinFreeSpaceMB, s.Subtitles.Auto, s.RecycleDays = 0, false, 7
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	fetch := func(link string) model.Movie {
		t.Helper()
		dl, err := a.send(context.Background(), MovieRef(949), model.Release{Title: name, MagnetURL: link, Indexer: "Site", Size: 52 << 20})
		if err != nil {
			t.Fatal(err)
		}
		a.Store.UpdateMovie(949, func(m *model.Movie) { m.Status, m.Download = model.StatusDownloading, dl })
		waitUntil(t, "imported", func() bool {
			a.syncDownloads(context.Background())
			m, _ := a.Store.Movie(949)
			if m.Status == model.StatusFailed {
				t.Fatal(m.StatusMessage)
			}
			return m.Status == model.StatusAvailable && m.File != nil && m.File.TorrentHash == dl.Hash
		})
		m, _ := a.Store.Movie(949)
		return m
	}
	same := func(p string, want []byte) {
		t.Helper()
		if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s changed: %v", p, err)
		}
	}
	m := fetch(links[0])
	same(m.File.Path, film1)
	m = fetch(links[1])
	same(m.File.Path, film2)
	bin, _ := filepath.Glob(filepath.Join(s.LibraryPath, RecycleDir, "*", "*", "*.mkv"))
	if len(bin) != 1 {
		t.Fatalf("recycle bin: %v", bin)
	}
	same(bin[0], film1)
	list := a.Engine().List()
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
	for _, st := range list {
		want := film1
		if st.Hash == m.File.TorrentHash {
			want = film2
		}
		if st.State != bt.StateSeeding {
			t.Errorf("%+v", st)
		}
		same(filepath.Join(st.ContentPath, name+".mkv"), want)
	}
}
