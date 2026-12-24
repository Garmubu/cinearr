package bt

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"cinearr/internal/bt/dht"
	"cinearr/internal/bt/mse"
)

// TestLibtorrent exchanges torrents with libtorrent, the engine of
// qBittorrent and Deluge: Cinearr is not only tested against itself. It
// runs only with CINEARR_TEST_LIBTORRENT=<a Python that has the module
// libtorrent>.
func TestLibtorrent(t *testing.T) {
	python := os.Getenv("CINEARR_TEST_LIBTORRENT")
	if python == "" {
		t.Skip("CINEARR_TEST_LIBTORRENT not set")
	}
	t.Run("we download by the DHT", func(t *testing.T) {
		dir := t.TempDir()
		src := content(t, dir, 3_000_000)
		port := freePort(t)
		lt := libtorrent(t, python, map[string]any{"port": port, "dir": dir, "torrent": torrentFile(t, src, nil), "dht": true})
		dht.Bootstrap = []string{"127.0.0.1:" + strconv.Itoa(port)}
		t.Cleanup(func() { dht.Bootstrap = nil })
		b := newSession(t, Config{DHT: true})
		waitFor(t, "libtorrent seeds and knows our node", func() bool { s := lt.last(); return s.Seeding && s.Nodes > 0 })
		dest := t.TempDir()
		hash := hashOf(t, src)
		if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash, AddOptions{SavePath: dest}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "download from libtorrent", func() bool { st, _ := b.Get(hash); return st.Done })
		sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	})
	t.Run("libtorrent downloads by the DHT", func(t *testing.T) {
		a := newSession(t, Config{DHT: true})
		src, hash := shared(t, a, nil, AddOptions{}, nil)
		dest := t.TempDir()
		lt := libtorrent(t, python, map[string]any{"port": freePort(t), "dir": dest, "magnet": "magnet:?xt=urn:btih:" + hash, "dht": true,
			"bootstrap": "127.0.0.1:" + strconv.Itoa(a.udpNumber())})
		waitFor(t, "download by libtorrent", func() bool { return lt.last().Seeding })
		sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	})
	t.Run("libtorrent tells us its peers", func(t *testing.T) {
		tr := newTracker(t)
		a := newSession(t, Config{})
		src, hash := shared(t, a, nil, AddOptions{}, nil)
		port := freePort(t)
		lt := libtorrent(t, python, map[string]any{"port": port, "dir": t.TempDir(), "torrent": torrentFile(t, src, nil),
			"peers": []any{[]any{"127.0.0.1", a.Port()}}, "enable_outgoing_utp": false, "limit": 2000})
		waitFor(t, "libtorrent connected to the seeder", func() bool { return lt.last().Peers > 0 })
		h, _ := parseHash(hash)
		tr.mu.Lock()
		tr.peers[string(h[:])] = map[string]bool{"127.0.0.1:" + strconv.Itoa(port): true}
		tr.mu.Unlock()
		c := newSession(t, Config{})
		dest := t.TempDir()
		if _, err := c.AddMagnet("magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape(tr.url()), AddOptions{SavePath: dest}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 4; i++ { // it tells its peers once a minute
			time.Sleep(20 * time.Second)
			if st, _ := c.Get(hash); st.Done {
				break
			}
		}
		waitFor(t, "download from the seeder", func() bool { st, _ := c.Get(hash); return st.Done })
		if lt.last().Seeding {
			t.Fatal("libtorrent finished first: the test proves nothing")
		}
	})
	// encryption: 0 forced, 1 enabled, 2 disabled for libtorrent; RC4 only
	for name, tc := range map[string]struct {
		ours   mse.Policy
		theirs int
		want   string
	}{
		"both encrypted":            {mse.Preferred, 0, "tcp+rc4"},
		"libtorrent refuses it":     {mse.Preferred, 2, "tcp"},
		"we require it":             {mse.Required, 1, "tcp+rc4"},
		"we refuse, it can do both": {mse.Disabled, 1, "tcp"},
	} {
		for _, weCall := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, we call %v", name, weCall), func(t *testing.T) {
				tr := newTracker(t)
				dir, port := t.TempDir(), freePort(t)
				src := content(t, dir, 3_000_000)
				hash := hashOf(t, src)
				o := map[string]any{"port": port, "dir": dir, "torrent": torrentFile(t, src, nil), "enable_outgoing_utp": false,
					"in_enc_policy": tc.theirs, "out_enc_policy": tc.theirs, "allowed_enc_level": 2}
				s := newSession(t, Config{Encryption: tc.ours, DownLimit: 1_000_000}) // slow enough to see the connection
				if weCall {
					h, _ := parseHash(hash)
					tr.mu.Lock()
					tr.peers[string(h[:])] = map[string]bool{"127.0.0.1:" + strconv.Itoa(port): true}
					tr.mu.Unlock()
				} else {
					o["peers"] = []any{[]any{"127.0.0.1", s.Port()}}
				}
				lt := libtorrent(t, python, o)
				waitFor(t, "libtorrent ready", func() bool { return lt.last().Seeding })
				dest := t.TempDir()
				if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape(tr.url()), AddOptions{SavePath: dest}); err != nil {
					t.Fatal(err)
				}
				waitFor(t, "download", func() bool { st, _ := s.Get(hash); return st.Done })
				sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
				waitFor(t, tc.want, func() bool { return lt.used(tc.want) })
			})
		}
	}
}

// torrentFile writes the .torrent of a folder.
func torrentFile(t *testing.T, src string, trackers []string) string {
	t.Helper()
	data, err := MakeTorrent(src, 32<<10, trackers)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "x.torrent")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func hashOf(t *testing.T, src string) string {
	t.Helper()
	data, _ := MakeTorrent(src, 32<<10, nil)
	m, err := ParseTorrent(data)
	if err != nil {
		t.Fatal(err)
	}
	return m.HexHash()
}

type ltState struct {
	Progress float64
	Peers    int
	Nodes    int
	Seeding  bool
	Kinds    []string // of its connections: "tcp", "utp", with "+rc4"
}

type ltPeer struct {
	mu    sync.Mutex
	state ltState
	seen  map[string]bool // kinds of connections since the start
}

func (p *ltPeer) last() ltState { p.mu.Lock(); defer p.mu.Unlock(); return p.state }

func (p *ltPeer) used(kind string) bool { p.mu.Lock(); defer p.mu.Unlock(); return p.seen[kind] }

func libtorrent(t *testing.T, python string, o map[string]any) *ltPeer {
	t.Helper()
	arg, _ := json.Marshal(o)
	cmd := exec.Command(python, "testdata/libtorrent_peer.py", string(arg))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var errs bytes.Buffer
	cmd.Stderr = &errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &ltPeer{seen: map[string]bool{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for sc := bufio.NewScanner(out); sc.Scan(); {
			var s ltState
			if json.Unmarshal(sc.Bytes(), &s) == nil {
				p.mu.Lock()
				p.state = s
				for _, k := range s.Kinds {
					p.seen[k] = true
				}
				p.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("libtorrent: %+v\n%s", p.last(), errs.String())
		}
	})
	return p
}
