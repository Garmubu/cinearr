package bt

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/bt/utp"
	"cinearr/internal/proxy"
)

// closeTCP leaves a client that others only reach over µTP, as behind many
// routers.
func closeTCP(s *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ln.Close()
}

// A magnet link downloaded whole from a client whose TCP port is closed, in
// clear and encrypted.
func TestUTP(t *testing.T) {
	for _, enc := range []mse.Policy{mse.Preferred, mse.Required, mse.Disabled} {
		t.Run(fmt.Sprint(enc), func(t *testing.T) {
			tr := newTracker(t)
			a := newSession(t, Config{UTP: true, Encryption: enc})
			src, hash := shared(t, a, []string{tr.url()}, AddOptions{}, nil)
			closeTCP(a)
			b := newSession(t, Config{UTP: true, Encryption: enc, DownLimit: 2_000_000})
			dest := t.TempDir()
			if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape(tr.url()), AddOptions{SavePath: dest}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "download", func() bool { st, _ := b.Get(hash); return st.Done })
			sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
		})
	}
}

// Both transports work: one connection only.
func TestOneConnection(t *testing.T) {
	tr := newTracker(t)
	a := newSession(t, Config{UTP: true})
	src, hash := shared(t, a, []string{tr.url()}, AddOptions{}, nil)
	b := newSession(t, Config{UTP: true, DownLimit: 400_000})
	dest := t.TempDir()
	if _, err := b.AddMagnet("magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape(tr.url()), AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	most := 0
	waitFor(t, "download", func() bool {
		st, _ := b.Get(hash)
		there, _ := a.Get(hash)
		most = max(most, st.Peers, there.Peers)
		return st.Done
	})
	if most != 1 {
		t.Errorf("%d connections", most)
	}
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
}

// Turned off, or with the downloads through the proxy, nothing is sent in
// UDP; and the change of the setting closes the port at once.
func TestUTPSilent(t *testing.T) {
	for name, tc := range map[string]struct {
		utp, proxy, change bool
	}{
		"on":        {utp: true},
		"off":       {},
		"proxy":     {utp: true, proxy: true},
		"proxy set": {utp: true, change: true},
		"unticked":  {utp: true, change: true},
	} {
		t.Run(name, func(t *testing.T) {
			// a peer reachable in UDP only
			peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			hash := "0123456789abcdef0123456789abcdef01234567"
			tr := newTracker(t)
			tr.peers[string(mustHash(hash))] = map[string]bool{"127.0.0.1:" + strconv.Itoa(peer.LocalAddr().(*net.UDPAddr).Port): true}
			site, _ := url.Parse(tr.srv.URL)
			px := newSOCKS5(t, map[string]string{"tracker.example:80": site.Host})
			through := proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: px.ln.Addr().(*net.TCPAddr).Port}
			c := Config{UTP: tc.utp, Port: freePort(t), RatioLimit: -1}
			if tc.proxy {
				c.Proxy = through
			}
			s := newSession(t, c)
			received := func(wait time.Duration) bool {
				_ = peer.SetReadDeadline(time.Now().Add(wait))
				_, _, err := peer.ReadFromUDPAddrPort(make([]byte, 2000))
				return err == nil
			}
			tracker := tr.url()
			if tc.proxy {
				tracker = "http://tracker.example/announce"
			}
			if _, err := s.AddMagnet("magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape(tracker), AddOptions{SavePath: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "answer of the tracker", func() bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				tk := s.torrents[[20]byte(mustHash(hash))].stats.Trackers
				return len(tk) > 0 && tk[0].Answered
			})
			if tc.change {
				if !received(4 * time.Second) {
					t.Fatal("not called")
				}
				if name == "unticked" {
					c.UTP = false
				} else {
					c.Proxy = through
				}
				s.Configure(c)
				for received(10 * time.Millisecond) { // sent before the change
				}
			}
			want := name == "on"
			if got := received(4 * time.Second); got != want {
				t.Errorf("packets: %v, want %v", got, want)
			}
			if open := s.utpSocket() != nil; open != want {
				t.Errorf("port open: %v", open)
			}
		})
	}
}

// BenchmarkTransports compares µTP with TCP on this computer: the 100 MB
// are written and read, nothing else.
func BenchmarkTransports(b *testing.B) {
	const size = 100 << 20
	run := func(b *testing.B, accept func() (net.Conn, error), dial func() (net.Conn, error)) {
		b.SetBytes(size)
		for i := 0; i < b.N; i++ {
			go func() {
				if c, err := accept(); err == nil {
					_, _ = io.CopyN(c, zeros{}, size)
					c.Close()
				}
			}()
			c, err := dial()
			if err != nil {
				b.Fatal(err)
			}
			if n, err := io.Copy(io.Discard, c); n != size || err != nil {
				b.Fatal(n, err)
			}
			c.Close()
		}
	}
	b.Run("tcp", func(b *testing.B) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			b.Fatal(err)
		}
		defer ln.Close()
		run(b, ln.Accept, func() (net.Conn, error) { return net.Dial("tcp", ln.Addr().String()) })
	})
	b.Run("utp", func(b *testing.B) {
		var ports [2]*udpPort
		for i := range ports {
			conn, err := net.ListenUDP("udp", nil)
			if err != nil {
				b.Fatal(err)
			}
			ports[i] = &udpPort{conn: conn}
			ports[i].tune()
			ports[i].utp = utp.New(ports[i].send)
			go ports[i].read()
			defer conn.Close()
			defer ports[i].utp.Close()
		}
		to := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(ports[0].port()))
		run(b, ports[0].utp.Accept, func() (net.Conn, error) { return ports[1].utp.Dial(context.Background(), to) })
	})
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { return len(b), nil }
