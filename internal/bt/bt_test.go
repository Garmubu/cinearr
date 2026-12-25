package bt

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"cinearr/internal/proxy"
	"cinearr/internal/torrent"
)

// fakeTracker gives each announcer the others of its swarm.
type fakeTracker struct {
	mu    sync.Mutex
	peers map[string]map[string]bool // hash → host:port
	// host names the tracker gives instead of 127.0.0.1 (port → name)
	names map[int]string
	srv   *httptest.Server
}

func newTracker(t *testing.T) *fakeTracker {
	ft := &fakeTracker{peers: map[string]map[string]bool{}, names: map[int]string{}}
	ft.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, _ := url.ParseQuery(r.URL.RawQuery)
		hash, port := q.Get("info_hash"), q.Get("port")
		p, _ := strconv.Atoi(port)
		ft.mu.Lock()
		defer ft.mu.Unlock()
		if ft.peers[hash] == nil {
			ft.peers[hash] = map[string]bool{}
		}
		me := "127.0.0.1:" + port
		if q.Get("event") == "stopped" {
			delete(ft.peers[hash], me)
		} else if p > 0 {
			ft.peers[hash][me] = true
		}
		var compact []byte
		var dict []any
		for a := range ft.peers[hash] {
			if a == me {
				continue
			}
			host, ps, _ := net.SplitHostPort(a)
			pn, _ := strconv.Atoi(ps)
			if name := ft.names[pn]; name != "" {
				dict = append(dict, map[string]any{"ip": name, "port": pn})
				continue
			}
			compact = append(compact, net.ParseIP(host).To4()...)
			compact = binary.BigEndian.AppendUint16(compact, uint16(pn))
		}
		d := map[string]any{"interval": 60, "complete": 1, "incomplete": 1, "peers": compact}
		if dict != nil {
			d["peers"] = dict
		}
		w.Write(torrent.Encode(d))
	}))
	t.Cleanup(ft.srv.Close)
	return ft
}

func (ft *fakeTracker) url() string { return ft.srv.URL + "/announce" }

// freePort returns a port free in TCP and in UDP. It is drawn at random:
// Windows gives the free ports in order and keeps whole ranges of them in UDP
// only, longer than the number of attempts.
func freePort(t *testing.T) int {
	for range 200 {
		port := 20000 + mrand.IntN(28000) // below the ports given to the outgoing connections of Windows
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
	t.Fatal("no port free in TCP and in UDP")
	return 0
}

func newSession(t *testing.T, c Config) *Session {
	s := NewSession(t.TempDir(), t.Logf)
	if c.Port == 0 {
		c.Port = freePort(t)
	}
	c.RatioLimit = -1
	s.Configure(c)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	sessions = append(sessions, s)
	t.Cleanup(func() { sessions = nil })
	return s
}

// content writes a folder of random files: a film, its subtitles and an
// empty file.
func content(t *testing.T, dir string, size int) string {
	root := filepath.Join(dir, "Film (2001)")
	write := func(rel string, n int) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		b := make([]byte, n)
		rand.Read(b)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Film.mkv", size)
	write("Subs/Film.fr.srt", 3001)
	write("empty.txt", 0)
	return root
}

// sessions are the sessions of the running test, shown when it fails.
var sessions []*Session

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if cond() {
			return
		}
	}
	for i, s := range sessions {
		for _, st := range s.List() {
			t.Logf("session %d: %+v", i, st)
		}
	}
	t.Fatalf("timeout: %s", what)
}

func sameFiles(t *testing.T, a, b string) {
	t.Helper()
	filepath.Walk(a, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(a, p)
		x, _ := os.ReadFile(p)
		y, err := os.ReadFile(filepath.Join(b, rel))
		if err != nil || !bytes.Equal(x, y) {
			t.Errorf("%s differs: %v", rel, err)
		}
		return nil
	})
}

// seeder shares content from its folder.
func seeder(t *testing.T, tr *fakeTracker, size int) (s *Session, src, hash string, data []byte) {
	s = newSession(t, Config{})
	dir := t.TempDir()
	src = content(t, dir, size)
	data, err := MakeTorrent(src, 32<<10, []string{tr.url()})
	if err != nil {
		t.Fatal(err)
	}
	hash, err = s.AddTorrent(data, AddOptions{SavePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seeding", func() bool { st, _ := s.Get(hash); return st.State == StateSeeding })
	return s, src, hash, data
}

// A torrent goes from a seeder to a downloader, with its folders, its
// empty file and the counts of the transfer.
func TestDownload(t *testing.T) {
	tr := newTracker(t)
	a, src, hash, data := seeder(t, tr, 700_000)
	b := newSession(t, Config{})
	dest := t.TempDir()
	if _, err := b.AddTorrent(data, AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "download", func() bool { st, _ := b.Get(hash); return st.Done })
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	st, _ := b.Get(hash)
	if st.Progress != 1 || st.Downloaded < 700_000 || st.ContentPath != filepath.Join(dest, "Film (2001)") || st.Size != 703_001 {
		t.Errorf("status = %+v", st)
	}
	files, _ := b.Files(hash)
	if len(files) != 3 || files[0].Path != "Film (2001)/Film.mkv" {
		t.Errorf("files = %+v", files)
	}
	waitFor(t, "upload counted", func() bool { st, _ := a.Get(hash); return st.Uploaded >= 700_000 })
}

// A magnet link gets its metadata from the peers, then downloads.
func TestMagnet(t *testing.T) {
	tr := newTracker(t)
	_, src, hash, _ := seeder(t, tr, 300_000)
	b := newSession(t, Config{})
	dest := t.TempDir()
	link := "magnet:?xt=urn:btih:" + hash + "&dn=Film&tr=" + url.QueryEscape(tr.url())
	if _, err := b.AddMagnet(link, AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "magnet download", func() bool { st, _ := b.Get(hash); return st.Done })
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	if _, err := os.Stat(filepath.Join(b.dir, hash+".torrent")); err != nil {
		t.Error("metadata not kept")
	}
	if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash, AddOptions{SavePath: dest}); err != nil {
		t.Errorf("a known torrent again: %v", err)
	}
	if _, err := b.AddMagnet("magnet:?xt=urn:btih:0123456789012345678901234567890123456789", AddOptions{SavePath: dest}); !errors.Is(err, errNoTracker) {
		t.Errorf("magnet without tracker: %v", err)
	}
}

// One download at a time: the others wait in the queue, and move to the
// top on demand. Pausing, resuming and removing with the files.
func TestQueue(t *testing.T) {
	tr := newTracker(t)
	_, _, h1, d1 := seeder(t, tr, 2_000_000)
	_, _, h2, d2 := seeder(t, tr, 200_000)
	b := newSession(t, Config{DownLimit: 400_000})
	dest := t.TempDir()
	b.AddTorrent(d1, AddOptions{SavePath: dest})
	b.AddTorrent(d2, AddOptions{SavePath: dest + "/second"})
	waitFor(t, "first active", func() bool { st, _ := b.Get(h1); return st.State == StateDownloading })
	if st, _ := b.Get(h2); st.State != StateQueued || st.Queue != 1 {
		t.Fatalf("second = %+v", st)
	}
	b.MoveToTop(h2)
	waitFor(t, "second first", func() bool { st, _ := b.Get(h2); return st.Done })
	if st, _ := b.Get(h1); st.Done {
		t.Fatal("both downloaded at the same time")
	}
	b.Pause(h1)
	waitFor(t, "paused", func() bool { st, _ := b.Get(h1); return st.State == StatePaused })
	b.Resume(h1)
	waitFor(t, "first done", func() bool { st, _ := b.Get(h1); return st.Done })
	if err := b.Remove(h1, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "Film (2001)")); !os.IsNotExist(err) {
		t.Errorf("files of the torrent left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "second", "Film (2001)", "Film.mkv")); err != nil {
		t.Errorf("files of another torrent deleted: %v", err)
	}
	if _, ok := b.Get(h1); ok || len(b.List()) != 1 {
		t.Error("torrent still listed")
	}
}

// The state survives a restart: a finished torrent seeds again without
// downloading anything.
func TestRestart(t *testing.T) {
	tr := newTracker(t)
	_, _, hash, data := seeder(t, tr, 100_000)
	dir, dest := t.TempDir(), t.TempDir()
	b := NewSession(dir, t.Logf)
	b.Configure(Config{Port: freePort(t), RatioLimit: -1})
	b.Start()
	b.AddTorrent(data, AddOptions{SavePath: dest})
	waitFor(t, "download", func() bool { st, _ := b.Get(hash); return st.Done })
	b.Close()
	c := NewSession(dir, t.Logf)
	c.Configure(Config{Port: freePort(t), RatioLimit: -1})
	c.Start()
	defer c.Close()
	waitFor(t, "seeding after restart", func() bool { st, _ := c.Get(hash); return st.State == StateSeeding })
	if st, _ := c.Get(hash); st.Downloaded > 110_000 {
		t.Errorf("downloaded again: %+v", st)
	}
}

// Names of a torrent never leave the download folder.
func TestSafePaths(t *testing.T) {
	info := map[string]any{"name": "../../evil", "piece length": 16384, "pieces": make([]byte, 20),
		"files": []any{map[string]any{"length": 10, "path": []any{"..", "..", "etc", "passwd"}}, map[string]any{"length": 5, "path": []any{"/abs", "CON.txt", "a:b?"}}}}
	raw := torrent.Encode(info)
	m, err := ParseTorrent(torrent.Encode(map[string]any{"info": torrent.RawValue(raw)}))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	st := newStorage(dir, m)
	for i, f := range m.Files {
		p, err := st.path(i)
		if err != nil {
			t.Fatal(err)
		}
		if rel, _ := filepath.Rel(dir, p); rel == ".." || filepath.IsAbs(rel) || len(rel) > 2 && rel[:3] == ".."+string(filepath.Separator) {
			t.Errorf("%q leaves the folder: %s", f.Path, p)
		}
	}
	if m.Files[0].Path != ".._.._evil/_/_/etc/passwd" || m.Files[1].Path != ".._.._evil/_abs/_CON.txt/a_b_" {
		t.Errorf("paths = %q, %q", m.Files[0].Path, m.Files[1].Path)
	}
}

// socks5 is a SOCKS5 proxy that maps host names to local addresses and
// counts what goes through it.
type socks5 struct {
	ln    net.Listener
	names map[string]string
	mu    sync.Mutex
	seen  []string
	wire  bytes.Buffer // start of what was sent through it
}

func newSOCKS5(t *testing.T, names map[string]string) *socks5 {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &socks5{ln: ln, names: names}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

func (p *socks5) serve(c net.Conn) {
	defer c.Close()
	b := make([]byte, 262)
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return
	}
	io.ReadFull(c, b[:b[1]])
	c.Write([]byte{5, 0})
	if _, err := io.ReadFull(c, b[:5]); err != nil || b[3] != 3 {
		return
	}
	host := make([]byte, b[4])
	io.ReadFull(c, host)
	io.ReadFull(c, b[:2])
	target := net.JoinHostPort(string(host), strconv.Itoa(int(binary.BigEndian.Uint16(b))))
	p.mu.Lock()
	p.seen = append(p.seen, target)
	p.mu.Unlock()
	real := p.names[target]
	out, err := net.Dial("tcp", real)
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer out.Close()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go io.Copy(io.MultiWriter(out, p), c)
	io.Copy(io.MultiWriter(c, p), out)
}

// Write notes what goes through the proxy.
func (p *socks5) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wire.Len() < 1<<20 {
		p.wire.Write(b)
	}
	return len(b), nil
}

// Through a SOCKS5 proxy, the trackers and the peers are reached through
// it (host names resolved by the proxy), and no port is opened.
func TestProxy(t *testing.T) {
	tr := newTracker(t)
	a, src, hash, _ := seeder(t, tr, 200_000)
	aPort := a.Port()
	tr.mu.Lock()
	tr.names[aPort] = "seeder.example"
	tr.mu.Unlock()
	tURL, _ := url.Parse(tr.srv.URL)
	px := newSOCKS5(t, map[string]string{"tracker.example:80": tURL.Host, fmt.Sprintf("seeder.example:%d", aPort): fmt.Sprintf("127.0.0.1:%d", aPort)})
	pport := px.ln.Addr().(*net.TCPAddr).Port
	b := newSession(t, Config{Proxy: proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: pport}})
	if b.Port() != 0 {
		t.Error("a port is open through the proxy")
	}
	dest := t.TempDir()
	data, _ := MakeTorrent(src, 32<<10, []string{"http://tracker.example/announce", "udp://tracker.example:6969/announce"})
	if _, err := b.AddTorrent(data, AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "download through the proxy", func() bool { st, _ := b.Get(hash); return st.Done })
	px.mu.Lock()
	defer px.mu.Unlock()
	var tracker, peer bool
	for _, s := range px.seen {
		tracker = tracker || s == "tracker.example:80"
		peer = peer || s == fmt.Sprintf("seeder.example:%d", aPort)
	}
	if !tracker || !peer {
		t.Errorf("through the proxy: %q", px.seen)
	}
}

// copyTree copies a folder of content (the files a cross-seed shares).
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, _ := os.ReadFile(p)
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
}

// A seed-only torrent (cross-seed) is added only over complete data, seeds
// at once, never joins the queue, and stops without asking a piece when
// its files change, even with a seeder of the right data in its swarm.
func TestSeedOnly(t *testing.T) {
	tr := newTracker(t)
	_, src, hash, data := seeder(t, tr, 300_000)

	// data that differ: refused, nothing added nor written
	c := newSession(t, Config{})
	bad := t.TempDir()
	copyTree(t, src, filepath.Join(bad, "Film (2001)"))
	film := filepath.Join(bad, "Film (2001)", "Film.mkv")
	b, _ := os.ReadFile(film)
	b[1000] ^= 0xff
	os.WriteFile(film, b, 0o644)
	if _, err := c.AddTorrent(data, AddOptions{SavePath: bad, SeedOnly: true}); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("different data: %v", err)
	}
	if _, ok := c.Get(hash); ok {
		t.Fatal("added over different data")
	}
	if _, err := os.Stat(filepath.Join(c.dir, hash+".torrent")); err == nil {
		t.Fatal(".torrent kept for a refused torrent")
	}
	if _, err := c.AddTorrent(data, AddOptions{SavePath: t.TempDir(), SeedOnly: true}); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("no data: %v", err)
	}

	// the same data: seeding at once, nothing downloaded
	dir := t.TempDir()
	b2 := NewSession(dir, t.Logf)
	b2.Configure(Config{Port: freePort(t), RatioLimit: -1})
	if err := b2.Start(); err != nil {
		t.Fatal(err)
	}
	good := t.TempDir()
	copyTree(t, src, filepath.Join(good, "Film (2001)"))
	if _, err := b2.AddTorrent(data, AddOptions{SavePath: good, SeedOnly: true, Labels: []string{"cross-seed"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seed-only seeding", func() bool { st, _ := b2.Get(hash); return st.State == StateSeeding })
	if st, _ := b2.Get(hash); !st.Done || !st.SeedOnly || st.Downloaded != 0 || st.Queue != 0 || st.Progress != 1 {
		t.Fatalf("status = %+v", st)
	}
	b2.Close()

	// its files change while Cinearr is closed: checked again at the start,
	// stopped with an error, never completed from the seeder
	film = filepath.Join(good, "Film (2001)", "Film.mkv")
	b, _ = os.ReadFile(film)
	b[5] ^= 0xff
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(film, b, 0o644)
	future := time.Now().Add(5 * time.Second)
	os.Chtimes(film, future, future)
	b3 := NewSession(dir, t.Logf)
	b3.Configure(Config{Port: freePort(t), RatioLimit: -1})
	if err := b3.Start(); err != nil {
		t.Fatal(err)
	}
	defer b3.Close()
	waitFor(t, "seed-only stopped", func() bool { st, _ := b3.Get(hash); return st.State == StateError })
	b3.Resume(hash) // even taken back by hand, it does not download
	time.Sleep(3 * time.Second)
	st, _ := b3.Get(hash)
	if st.Done || st.Downloaded != 0 || st.State != StateError || st.Queue != 0 {
		t.Fatalf("status = %+v", st)
	}
	if now, _ := os.ReadFile(film); !bytes.Equal(now, b) {
		t.Fatal("the changed file was written")
	}
}
