package bt

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/bt/dht"
	"cinearr/internal/bt/portmap"
	"cinearr/internal/proxy"
	"cinearr/internal/torrent"
)

func TestMain(m *testing.M) {
	dht.Bootstrap = nil // never the real network
	portmap.System = portmap.Network{}
	os.Exit(m.Run())
}

// spy is a node of the DHT that answers every search with the peers it is
// given, and notes what it receives.
type spy struct {
	conn  *net.UDPConn
	mu    sync.Mutex
	peers []any
	got   [][]byte
}

// newSpy makes the spy the only node the sessions of the test know.
func newSpy(t *testing.T) *spy {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	s := &spy{conn: conn}
	id := make([]byte, 20)
	rand.Read(id)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			s.mu.Lock()
			s.got = append(s.got, append([]byte(nil), buf[:n]...))
			r := map[string]any{"id": id, "token": "12345678", "nodes": []byte{}}
			if len(s.peers) > 0 {
				r["values"] = s.peers
			}
			s.mu.Unlock()
			if v, err := torrent.Decode(buf[:n]); err == nil {
				if d, _ := v.(map[string]any); d["q"] != nil {
					conn.WriteToUDPAddrPort(torrent.Encode(map[string]any{"t": d["t"], "y": "r", "r": r}), from)
				}
			}
		}
	}()
	old := dht.Bootstrap
	dht.Bootstrap = []string{conn.LocalAddr().String()}
	t.Cleanup(func() { dht.Bootstrap = old; conn.Close() })
	return s
}

// count is the number of packets received, all of them or those that name
// a torrent.
func (s *spy) count(hash string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, _ := parseHash(hash)
	n := 0
	for _, b := range s.got {
		if hash == "" || bytes.Contains(b, h[:]) {
			n++
		}
	}
	return n
}

func (s *spy) give(port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peers = []any{append([]byte{127, 0, 0, 1}, byte(port>>8), byte(port))}
}

// private gives a .torrent the flag of BEP 27.
func private(data []byte) []byte {
	v, _ := torrent.Decode(data)
	info := v.(map[string]any)["info"].(map[string]any)
	info["private"] = 1
	d := map[string]any{"info": info}
	if a, ok := v.(map[string]any)["announce"]; ok {
		d["announce"] = a
	}
	return torrent.Encode(d)
}

// shared seeds a film in a session, with the torrent changed by change.
func shared(t *testing.T, s *Session, trackers []string, o AddOptions, change func([]byte) []byte) (src, hash string) {
	dir := t.TempDir()
	src = content(t, dir, 300_000)
	data, err := MakeTorrent(src, 32<<10, trackers)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		data = change(data)
	}
	o.SavePath = dir
	if hash, err = s.AddTorrent(data, o); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seeding", func() bool { st, _ := s.Get(hash); return st.State == StateSeeding })
	return src, hash
}

// A magnet link without any tracker: the downloader only knows a node of
// the DHT, which leads it to the seeder.
func TestMagnetDHT(t *testing.T) {
	gate := newSession(t, Config{DHT: true})
	dht.Bootstrap = []string{"127.0.0.1:" + strconv.Itoa(gate.dhtNumber())}
	t.Cleanup(func() { dht.Bootstrap = nil })
	var others []*Session
	for i := 0; i < 5; i++ {
		s := newSession(t, Config{DHT: true})
		waitFor(t, "node joined", func() bool { _, n := s.DHT(); return n > 0 })
		others = append(others, s)
	}
	seeder := others[1]
	if seeder.dhtNumber() != seeder.Port() {
		t.Errorf("UDP port %d, TCP port %d", seeder.dhtNumber(), seeder.Port())
	}
	src, hash := shared(t, seeder, nil, AddOptions{}, nil)
	waitFor(t, "announced", func() bool { st, _, _ := seeder.TorrentDHT(hash); return st == DHTWorking })
	dest := t.TempDir()
	b := others[4]
	if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash, AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "magnet without tracker", func() bool { st, _ := b.Get(hash); return st.Done })
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	// the peer is called as soon as a node tells it, before the search ends
	waitFor(t, "end of the search in the DHT", func() bool { st, n, _ := b.TorrentDHT(hash); return st == DHTWorking && n == 1 })
	if st, _ := b.Get(hash); st.TrackerError != "" {
		t.Errorf("error shown: %s", st.TrackerError)
	}
	// the nodes are kept for the next start
	b.Close()
	if saved, _ := os.ReadFile(filepath.Join(b.dir, "dht.json")); !strings.Contains(string(saved), "127.0.0.1:") {
		t.Errorf("nodes not saved: %s", saved)
	}
}

// A torrent nobody has stays in the metadata state, without an error, then
// gives its turn like a download that receives nothing.
func TestMagnetNobody(t *testing.T) {
	newSpy(t)
	s := newSession(t, Config{DHT: true})
	h := "0123456789012345678901234567890123456789"
	if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+h, AddOptions{SavePath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "searched", func() bool { st, _, _ := s.TorrentDHT(h); return st == DHTWorking })
	st, _ := s.Get(h)
	if st.State != StateMetadata || st.Error != "" || st.TrackerError != "" {
		t.Errorf("status = %+v", st)
	}
	s.AddMagnet("magnet:?xt=urn:btih:1123456789012345678901234567890123456789", AddOptions{SavePath: t.TempDir()})
	s.mu.Lock()
	s.torrents[[20]byte(mustHash(h))].run.started = time.Now().Add(-stallTurn - time.Minute)
	s.mu.Unlock()
	waitFor(t, "turn given", func() bool { st, _ := s.Get(h); return st.State == StateQueued })
}

func mustHash(h string) []byte { b, _ := parseHash(h); return b[:] }

// Nothing of a private torrent goes to the DHT: not its flag (BEP 27), not
// the private site it comes from, not a cross-seed. And with the option
// turned off, or through a proxy, no packet at all.
func TestDHTPrivacy(t *testing.T) {
	tr := newTracker(t)
	settle := func() { time.Sleep(4 * time.Second) } // the time of several searches

	t.Run("control", func(t *testing.T) { // the spy does see a public torrent
		sp := newSpy(t)
		_, hash := shared(t, newSession(t, Config{DHT: true}), nil, AddOptions{}, nil)
		waitFor(t, "public torrent searched", func() bool { return sp.count(hash) > 0 })
	})
	t.Run("private flag", func(t *testing.T) {
		sp := newSpy(t)
		s := newSession(t, Config{DHT: true})
		_, hash := shared(t, s, []string{tr.url()}, AddOptions{}, private)
		settle()
		if sp.count("") == 0 || sp.count(hash) != 0 {
			t.Errorf("%d packets, %d name the torrent", sp.count(""), sp.count(hash))
		}
		if st, _, _ := s.TorrentDHT(hash); st != DHTPrivate {
			t.Errorf("state %q", st)
		}
	})
	t.Run("private site", func(t *testing.T) {
		sp := newSpy(t)
		s := newSession(t, Config{DHT: true})
		_, hash := shared(t, s, []string{tr.url()}, AddOptions{Private: true}, nil)
		if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+strings.Repeat("ab", 20), AddOptions{SavePath: t.TempDir(), Private: true}); !errors.Is(err, errNoTrackerPrivate) {
			t.Errorf("magnet without tracker of a private site: %v", err)
		}
		magnet := strings.Repeat("cd", 20)
		if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+magnet+"&tr="+url.QueryEscape(tr.url()), AddOptions{SavePath: t.TempDir(), Private: true}); err != nil {
			t.Fatal(err)
		}
		settle()
		if n, m := sp.count(hash), sp.count(magnet); n+m != 0 {
			t.Errorf("%d and %d packets name the torrents", n, m)
		}
	})
	t.Run("cross-seed", func(t *testing.T) {
		sp := newSpy(t)
		dir := t.TempDir()
		data, _ := MakeTorrent(content(t, dir, 100_000), 32<<10, []string{tr.url()})
		s := newSession(t, Config{DHT: true})
		hash, err := s.AddTorrent(data, AddOptions{SavePath: dir, SeedOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		settle()
		if n := sp.count(hash); n != 0 {
			t.Errorf("%d packets name the cross-seed", n)
		}
	})
	t.Run("turned off", func(t *testing.T) {
		sp := newSpy(t)
		s := newSession(t, Config{})
		shared(t, s, []string{tr.url()}, AddOptions{}, nil)
		if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+strings.Repeat("ab", 20), AddOptions{SavePath: t.TempDir()}); !errors.Is(err, errNoTracker) {
			t.Errorf("magnet without tracker: %v", err)
		}
		settle()
		if n := sp.count(""); n != 0 || s.dhtNumber() != 0 {
			t.Errorf("%d packets, port %d", n, s.dhtNumber())
		}
	})
	t.Run("proxy", func(t *testing.T) {
		sp := newSpy(t)
		port := freePort(t)
		c := Config{DHT: true, Port: port, RatioLimit: -1}
		s := newSession(t, c)
		_, hash := shared(t, s, nil, AddOptions{}, nil)
		waitFor(t, "searched before the proxy", func() bool { return sp.count(hash) > 0 })
		// turned on while the torrent runs: the port closes at once
		c.Proxy = proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: 9}
		s.Configure(c)
		conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
		if err != nil {
			t.Fatalf("the UDP port is still open: %v", err)
		}
		conn.Close()
		time.Sleep(200 * time.Millisecond) // packets on their way
		before := sp.count("")
		if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+strings.Repeat("ab", 20), AddOptions{SavePath: t.TempDir()}); !errors.Is(err, errNoTrackerProxy) {
			t.Errorf("magnet without tracker: %v", err)
		}
		settle()
		if n := sp.count(""); n != before {
			t.Errorf("%d packets sent beside the proxy", n-before)
		}
		if st, _ := s.DHT(); st != DHTProxy {
			t.Errorf("state %q", st)
		}
	})
}

// A magnet link of a public site whose metadata tell that the torrent is
// private: from then on, the DHT is no longer asked, and its peers are
// forgotten.
func TestPrivateAfterMetadata(t *testing.T) {
	sp := newSpy(t)
	seeder := newSession(t, Config{UpLimit: 1})
	_, hash := shared(t, seeder, nil, AddOptions{}, private)
	sp.give(seeder.Port())
	b := newSession(t, Config{DHT: true})
	if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash, AddOptions{SavePath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "metadata", func() bool { st, _ := b.Get(hash); return st.Private })
	time.Sleep(200 * time.Millisecond)
	asked := sp.count(hash)
	if asked == 0 {
		t.Fatal("the peer did not come from the DHT")
	}
	waitFor(t, "peers forgotten", func() bool { st, _ := b.Get(hash); return st.Peers == 0 })
	time.Sleep(4 * time.Second)
	st, _ := b.Get(hash)
	if st.Peers != 0 || st.Done || st.Downloaded > 0 {
		t.Errorf("status = %+v", st)
	}
	if n := sp.count(hash); n != asked {
		t.Errorf("%d more packets name the torrent", n-asked)
	}
}

// The state of a version that did not note where a magnet link comes from:
// it waits for its metadata before going to the DHT.
func TestOldState(t *testing.T) {
	sp := newSpy(t)
	dir := t.TempDir()
	h := strings.Repeat("AB", 20)
	os.WriteFile(filepath.Join(dir, "state.json"), []byte(`[{"hash":"`+h+`","name":"Film","savePath":"`+filepath.ToSlash(t.TempDir())+`","magnet":"magnet:?xt=urn:btih:`+h+`","trackers":["http://127.0.0.1:9/announce"],"added":"2026-12-20T10:00:00Z","order":1,"uploaded":0,"downloaded":0,"seedSeconds":0}]`), 0o644)
	s := NewSession(dir, t.Logf)
	s.Configure(Config{Port: freePort(t), DHT: true})
	s.Start()
	defer s.Close()
	waitFor(t, "running", func() bool { st, _ := s.Get(h); return st.State == StateMetadata })
	time.Sleep(3 * time.Second)
	if n := sp.count(h); n != 0 {
		t.Errorf("%d packets name the torrent", n)
	}
	if a := netip.MustParseAddrPort(sp.conn.LocalAddr().String()); a.Port() == 0 || sp.count("") == 0 {
		t.Error("the DHT did not start")
	}
}
