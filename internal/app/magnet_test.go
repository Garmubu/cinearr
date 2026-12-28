package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cinearr/internal/bt"
	"cinearr/internal/bt/dht"
	"cinearr/internal/bt/portmap"
	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/proxy"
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
	dir := t.TempDir()
	for name, size := range files {
		p := filepath.Join(dir, "Heat.1995.1080p.BluRay-GRP", name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Truncate(size)
		f.Close()
	}
	data, err := bt.MakeTorrent(filepath.Join(dir, "Heat.1995.1080p.BluRay-GRP"), 4<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := bt.NewSession(t.TempDir(), t.Logf)
	port := freePort()
	s.Configure(bt.Config{Port: port, DHT: true, RatioLimit: -1})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	hash, err := s.AddTorrent(data, bt.AddOptions{SavePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	dht.Bootstrap = []string{"127.0.0.1:" + strconv.Itoa(port)}
	t.Cleanup(func() { dht.Bootstrap = nil })
	return "magnet:?xt=urn:btih:" + hash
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
