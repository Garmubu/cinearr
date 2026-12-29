package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/bt"
	"cinearr/internal/crossseed"
	"cinearr/internal/dlclient"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/store"
	"cinearr/internal/torrent"
)

const filmSize = 60 << 20

// csTracker answers every announce with no peer: the torrents of the test
// run without anyone to download from.
func csTracker(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(torrent.Encode(map[string]any{"interval": int64(1800), "peers": []byte{}}))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/announce"
}

// withSource gives a .torrent another info-hash by the "source" field of
// private trackers, the files and pieces unchanged.
func withSource(t *testing.T, data []byte, source string) []byte {
	t.Helper()
	v, err := torrent.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	root := v.(map[string]any)
	delete(root, "\x00info-raw")
	root["info"].(map[string]any)["source"] = []byte(source)
	return torrent.Encode(root)
}

// fakeTorznab is a Torznab feed with releases and their .torrent files; it
// counts the searches and the files fetched.
type fakeTorznab struct {
	mu       sync.Mutex
	srv      *httptest.Server
	items    []fakeItem
	searches int
	fetched  map[int]int
}

type fakeItem struct {
	title string
	size  int64
	data  []byte
}

func newTorznab(t *testing.T, items ...fakeItem) *fakeTorznab {
	f := &fakeTorznab{items: items, fetched: map[int]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			var i int
			fmt.Sscanf(r.URL.Path, "/dl/%d", &i)
			f.fetched[i]++
			w.Header().Set("Content-Type", "application/x-bittorrent")
			w.Write(f.items[i].data)
			return
		}
		switch r.URL.Query().Get("t") {
		case "caps":
			http.NotFound(w, r)
		case "search", "movie":
			f.searches++
			var b bytes.Buffer
			b.WriteString(`<?xml version="1.0"?><rss><channel>`)
			for i, it := range f.items {
				fmt.Fprintf(&b, `<item><title>%s</title><guid>g%d</guid><link>%s/dl/%d</link><size>%d</size></item>`, it.title, i, f.srv.URL, i, it.size)
			}
			b.WriteString(`</channel></rss>`)
			w.Write(b.Bytes())
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTorznab) counts() (int, map[int]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := map[int]int{}
	for k, v := range f.fetched {
		m[k] = v
	}
	return f.searches, m
}

// csFixture: a film imported from the integrated client, seeding from its
// download folder.
type csFixture struct {
	a      *App
	dl     string
	source string // info-hash
	data   []byte // its .torrent
	film   string // its video
}

func newCSFixture(t *testing.T, indexers []indexer.Config, cs *store.CrossSeedSettings) *csFixture {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	dl := filepath.Join(root, "torrents")
	content := filepath.Join(dl, "Film.2010.1080p.BluRay-GRP")
	os.MkdirAll(filepath.Join(content, "Subs"), 0o755)
	film := filepath.Join(content, "Film.mkv")
	// the size of a real film (the safety check refuses a small video),
	// sparse: written in no time
	touchSize(t, film, filmSize)
	os.WriteFile(filepath.Join(content, "Subs", "fr.srt"), []byte(strings.Repeat("sous-titre ", 300)), 0o644)
	data, err := bt.MakeTorrent(content, 1<<20, []string{csTracker(t)})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := bt.ParseTorrent(data)
	s := st.Settings()
	s.SetupDone = true
	s.LibraryPath = filepath.Join(root, "films")
	s.ImportMode = "hardlink"
	s.Client = dlclient.Settings{Kind: dlclient.Builtin, SavePath: dl, Port: freePort(), RatioLimit: -1}
	s.Indexers = indexers
	s.CrossSeed = cs
	s.Debug = true
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	a := New(st, log.New(testLog{t}, "", 0))
	a.cs.limit.Every = time.Millisecond
	t.Cleanup(a.Close)
	if err := a.Downloader().Add(context.Background(), dlclient.AddRequest{File: data, FileName: "x.torrent", Hash: m.HexHash()}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "source seeding", func() bool { st, _ := a.Engine().Get(m.HexHash()); return st.Done })
	_ = st.PutMovie(model.Movie{TmdbID: 27205, Title: "Film", Year: 2010, Status: model.StatusAvailable,
		File: &model.MovieFile{Path: filepath.Join(s.LibraryPath, "Film (2010)", "Film.mkv"), TorrentHash: m.HexHash(), Imported: time.Now()}})
	return &csFixture{a: a, dl: dl, source: m.HexHash(), data: data, film: film}
}

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// freePort returns a port free in TCP and in UDP: Windows keeps some of them
// in UDP only. It is drawn at random, so that no connection takes it before
// the client opens it.
func freePort() int {
	for range 200 {
		port := 20000 + rand.IntN(28000) // below the ports given to the outgoing connections
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			continue
		}
		conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
		ln.Close()
		if err == nil {
			conn.Close()
			return port
		}
	}
	panic("no port free in TCP and in UDP")
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timeout: %s", what)
}

// renamed makes the .torrent of the same files under another folder name.
func renamed(t *testing.T, f *csFixture, name string) []byte {
	t.Helper()
	dir := t.TempDir()
	dst := filepath.Join(dir, name)
	src := filepath.Join(f.dl, "Film.2010.1080p.BluRay-GRP")
	os.MkdirAll(filepath.Join(dst, "Subs"), 0o755)
	touchSize(t, filepath.Join(dst, "Film.mkv"), filmSize)
	b, _ := os.ReadFile(filepath.Join(src, "Subs", "fr.srt"))
	os.WriteFile(filepath.Join(dst, "Subs", "fr.srt"), b, 0o644)
	data, err := bt.MakeTorrent(dst, 1<<20, []string{csTracker(t)})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// changed makes the .torrent of files of the same names and sizes but
// other data: only the check of the pieces tells them apart.
func changed(t *testing.T, f *csFixture) []byte {
	t.Helper()
	data := renamed(t, f, "Film.2010.1080p.BluRay-GRP")
	m, _ := bt.ParseTorrent(data)
	v, _ := torrent.Decode(data)
	root := v.(map[string]any)
	delete(root, "\x00info-raw")
	info := root["info"].(map[string]any)
	pieces := append([]byte(nil), info["pieces"].([]byte)...)
	pieces[3] ^= 0xff // the first piece of another content
	info["pieces"] = pieces
	_ = m
	return torrent.Encode(root)
}

func historyOf(a *App, kind string) []string {
	var out []string
	for _, e := range a.Store.History() {
		if e.Kind == kind {
			out = append(out, e.Message)
		}
	}
	return out
}

// With the option on and two trackers ticked: the same release found on
// them is added over the files of the source, checked, seeding, without a
// byte downloaded; the one whose data differ is abandoned, the one of
// another size never fetched, the tracker of origin and the ones not
// ticked never searched. A torrent named otherwise seeds from hard links.
// Then the cross-seeds go with their source.
func TestCrossSeed(t *testing.T) {
	var f *csFixture
	var a1, b1, origin, other *fakeTorznab
	// the feeds are built after the source, whose files they reuse
	f = newCSFixture(t, nil, &store.CrossSeedSettings{Enabled: true, Indexers: []string{"a", "b"}})
	size := int64(filmSize + 3300)
	a1 = newTorznab(t,
		fakeItem{"Film.2010.1080p.BluRay-GRP", size, changed(t, f)},
		fakeItem{"Film.2010.1080p.BluRay-GRP", size, withSource(t, f.data, "A")},
		fakeItem{"Film.2010.1080p.BluRay-GRP", size + 1, withSource(t, f.data, "A2")})
	b1 = newTorznab(t, fakeItem{"Film 2010 1080p", size, withSource(t, renamed(t, f, "Film 2010 1080p"), "B")})
	origin = newTorznab(t, fakeItem{"Film.2010.1080p.BluRay-GRP", size, f.data})
	other = newTorznab(t, fakeItem{"Film.2010.1080p.BluRay-GRP", size, withSource(t, f.data, "C")})
	s := f.a.Store.Settings()
	s.Indexers = []indexer.Config{
		{ID: "o", Name: "Origin", Kind: "torznab", BaseURL: origin.srv.URL, Enabled: true},
		{ID: "a", Name: "Tracker A", Kind: "torznab", BaseURL: a1.srv.URL, Enabled: true, Private: true},
		{ID: "b", Name: "Tracker B", Kind: "torznab", BaseURL: b1.srv.URL, Enabled: true},
		{ID: "c", Name: "Not ticked", Kind: "torznab", BaseURL: other.srv.URL, Enabled: true},
	}
	f.a.Store.SaveSettings(s)
	a := f.a
	ctx := context.Background()
	a.crossSeedJob(ctx, csJob{ref: MovieRef(27205), source: f.source, origin: "Origin"})

	seeds := a.crossState().Seeds()
	if len(seeds) != 2 {
		n, fe := a1.counts()
		t.Fatalf("seeds = %+v (history %v) searches %d %v", seeds, historyOf(a, "cross-seed"), n, fe)
	}
	e := a.Engine()
	for _, x := range seeds {
		st, ok := e.Get(x.Hash)
		if !ok || !st.Done || !st.SeedOnly || st.Downloaded != 0 {
			t.Errorf("%s: %+v", x.Indexer, st)
		}
	}
	if n, fetched := a1.counts(); n == 0 || fetched[0] != 1 || fetched[1] != 1 || fetched[2] != 0 {
		t.Errorf("tracker A: %d searches, fetched %v", n, fetched)
	}
	if n, _ := origin.counts(); n != 0 {
		t.Error("the tracker of origin was searched")
	}
	if n, _ := other.counts(); n != 0 {
		t.Error("a tracker not ticked was searched")
	}
	h := historyOf(a, "cross-seed")
	if len(h) != 3 || !strings.Contains(strings.Join(h, "|"), "Cross-seed abandoned on Tracker A: different data") {
		t.Errorf("history %v", h)
	}
	var b crossseed.Seed
	for _, x := range seeds {
		if x.IndexerID == "b" {
			b = x
		}
	}
	link := filepath.Join(f.dl, "cross-seed", "Tracker B", "Film 2010 1080p", "Film.mkv")
	if fi1, err1 := os.Stat(link); err1 != nil {
		t.Fatalf("no hard link: %v", err1)
	} else if fi2, _ := os.Stat(f.film); !os.SameFile(fi1, fi2) {
		t.Fatal("a copy instead of a hard link")
	}
	if len(b.Links) != 2 || b.LinkDir != filepath.Join(f.dl, "cross-seed", "Tracker B") {
		t.Errorf("links %+v", b)
	}
	if st, _ := e.Get(b.Hash); st.SavePath != b.LinkDir {
		t.Errorf("save path %s", st.SavePath)
	}

	// searched lately: not again, except with the button of the page
	a.crossSeedJob(ctx, csJob{ref: MovieRef(27205), source: f.source, origin: "Origin"})
	if n, _ := b1.counts(); n != 1 {
		t.Errorf("searched again: %d", n)
	}

	// the film file replaced: its cross-seeds go, without the data of the
	// source, with their hard links
	a.Store.UpdateMovie(27205, func(m *model.Movie) { m.File.TorrentHash = "" })
	a.followCrossSeeds(ctx, a.Downloader())
	if n := len(a.crossState().Seeds()); n != 0 {
		t.Fatalf("%d cross-seeds left", n)
	}
	for _, x := range seeds {
		if _, ok := e.Get(x.Hash); ok {
			t.Errorf("%s still in the client", x.Indexer)
		}
	}
	if _, err := os.Stat(filepath.Join(f.dl, "cross-seed")); err == nil {
		t.Error("folder of the hard links left")
	}
	if st, ok := e.Get(f.source); !ok || !st.Done {
		t.Error("the source was touched")
	}
	if fi, err := os.Stat(f.film); err != nil || fi.Size() != filmSize {
		t.Error("the file of the source was touched")
	}
	var saved struct{ Seeds []crossseed.Seed }
	raw, _ := os.ReadFile(filepath.Join(a.Store.Dir(), crossseed.FileName))
	if json.Unmarshal(raw, &saved) != nil || len(saved.Seeds) != 0 {
		t.Errorf("crossseeds.json: %s", raw)
	}
}

// The option off (the default): an import searches nothing, the polling
// asks nothing more, no file is written, the settings keep no trace.
func TestCrossSeedOff(t *testing.T) {
	var feed *fakeTorznab
	f := newCSFixture(t, nil, nil)
	feed = newTorznab(t, fakeItem{"Film.2010.1080p.BluRay-GRP", filmSize + 3300, withSource(t, f.data, "A")})
	s := f.a.Store.Settings()
	s.Indexers = []indexer.Config{{ID: "a", Name: "Tracker A", Kind: "torznab", BaseURL: feed.srv.URL, Enabled: true}}
	s.CrossSeed = &store.CrossSeedSettings{} // the settings page sends the section untouched
	f.a.Store.SaveSettings(s)
	a := f.a
	before := len(a.Store.History())
	a.crossSeedAfterImport(MovieRef(27205), f.source, "", nil)
	for i := 0; i < 3; i++ {
		a.syncDownloads(context.Background())
	}
	a.backfillCrossSeeds()
	time.Sleep(100 * time.Millisecond)
	if n, _ := feed.counts(); n != 0 {
		t.Fatal("a tracker was searched")
	}
	if _, err := os.Stat(filepath.Join(a.Store.Dir(), crossseed.FileName)); err == nil {
		t.Fatal(crossseed.FileName + " written")
	}
	if _, err := os.Stat(filepath.Join(f.dl, "cross-seed")); err == nil {
		t.Fatal("cross-seed folder made")
	}
	if len(a.Store.History()) != before || len(a.Engine().List()) != 1 {
		t.Fatal("history or client changed")
	}
	raw, _ := os.ReadFile(filepath.Join(a.Store.Dir(), "settings.json"))
	if bytes.Contains(raw, []byte("crossSeed")) {
		t.Fatal("the settings hold the cross-seed")
	}
	if a.crossSeedOn() {
		t.Fatal("on")
	}
	// the import mode "move" turns it off, with the reason
	s = a.Store.Settings()
	s.ImportMode, s.CrossSeed = "move", &store.CrossSeedSettings{Enabled: true, Indexers: []string{"a"}}
	a.Store.SaveSettings(s)
	if a.crossSeedOn() || !strings.Contains(a.CrossSeedProblem(), "Hard link or Copy") {
		t.Fatal(a.CrossSeedProblem())
	}
}
