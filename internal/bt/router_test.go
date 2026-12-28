package bt

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"cinearr/internal/bt/portmap"
	"cinearr/internal/bt/portmap/portmaptest"
	"cinearr/internal/proxy"
)

// behind puts the sessions of the test behind a router.
func behind(t *testing.T) *portmaptest.Router {
	r := &portmaptest.Router{UPnP: true}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	portmap.System = r.Network()
	t.Cleanup(func() { portmap.System = portmap.Network{}; r.Close() })
	return r
}

func openings(r *portmaptest.Router) int { n, _, _ := r.Count(); return n }

// The router opens the listening port; it is withdrawn, and the router is no
// longer asked anything, with the option turned off, the downloads through
// the proxy, another client, or Cinearr closed.
func TestRouterPort(t *testing.T) {
	r := behind(t)
	port := freePort(t)
	on := Config{Port: port, UTP: true, PortMap: true, RatioLimit: -1}
	s := newSession(t, on)
	opened := func(port int) func() bool { return func() bool { return s.OpenPort() == port && r.Leads(port, port) } }
	waitFor(t, "port open", opened(port))

	off, through, moved := on, on, on
	off.PortMap = false
	through.Proxy = proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: freePort(t)}
	moved.Port = freePort(t)
	for name, stop := range map[string]func(){
		"unticked":       func() { s.Configure(off) },
		"proxy":          func() { s.Configure(through) },
		"another client": s.LeaveRouter,
	} {
		stop()
		waitFor(t, name+": withdrawn", func() bool { return openings(r) == 0 })
		if s.OpenPort() != 0 {
			t.Errorf("%s: still shown open", name)
		}
		time.Sleep(100 * time.Millisecond)
		_, before, _ := r.Count()
		time.Sleep(400 * time.Millisecond)
		if _, n, _ := r.Count(); n != before {
			t.Errorf("%s: %d packets to the router", name, n-before)
		}
		s.Configure(on)
		waitFor(t, "open again after "+name, opened(port))
	}
	s.Configure(moved)
	waitFor(t, "other port", func() bool { return opened(moved.Port)() && openings(r) == 2 })
	s.Close()
	if n := openings(r); n != 0 {
		t.Errorf("%d openings left at the end", n)
	}
}

// Off from the start, or through a proxy: the router is not asked at all.
func TestRouterSilent(t *testing.T) {
	r := behind(t)
	newSession(t, Config{UTP: true})
	newSession(t, Config{UTP: true, PortMap: true, Proxy: proxy.Settings{Type: "socks5", Host: "127.0.0.1", Port: freePort(t)}})
	time.Sleep(500 * time.Millisecond)
	if _, n, _ := r.Count(); n != 0 {
		t.Errorf("%d packets", n)
	}
}

// The port is taken on the router: the trackers, the DHT and the peers are
// told the one it opened instead.
func TestRouterOtherPort(t *testing.T) {
	r, sp, tr := behind(t), newSpy(t), newTracker(t)
	port := freePort(t)
	other := portmaptest.Entry{Client: "192.168.1.50", Inside: port, Description: "Console"}
	r.Put("TCP", port, other)
	s := newSession(t, Config{Port: port, DHT: true, UTP: true, PortMap: true})
	_, hash := shared(t, s, []string{tr.url()}, AddOptions{}, nil)
	waitFor(t, "another port", func() bool { return s.OpenPort() != 0 })
	n := s.OpenPort()
	if n == port || !r.Leads(n, port) {
		t.Fatalf("port %d open", n)
	}
	waitFor(t, "tracker told", func() bool {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return tr.peers[string(mustHash(hash))][fmt.Sprintf("127.0.0.1:%d", n)]
	})
	waitFor(t, "DHT told", func() bool {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		for _, b := range sp.got {
			if bytes.Contains(b, []byte("announce_peer")) && bytes.Contains(b, fmt.Appendf(nil, "4:porti%de", n)) {
				return true
			}
		}
		return false
	})
	s.Close()
	if e, _ := r.Entry("TCP", port); e != other || openings(r) != 1 {
		t.Errorf("the opening of the other device: %+v, %d openings", e, openings(r))
	}
}
