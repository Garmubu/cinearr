package portmap_test

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/bt/portmap"
	"cinearr/internal/bt/portmap/portmaptest"
)

const port = 51420

var both = portmap.Ports{TCP: port, UDP: port}

// lines keeps the log.
type lines struct {
	mu   sync.Mutex
	text []string
}

// use starts a router and a mapper of a computer behind it.
func use(t *testing.T, r *portmaptest.Router) (*portmap.Mapper, *lines, string) {
	t.Helper()
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	file := filepath.Join(t.TempDir(), "router.json")
	m, l := mapper(t, r, file)
	return m, l, file
}

func mapper(t *testing.T, r *portmaptest.Router, file string) (*portmap.Mapper, *lines) {
	l := &lines{}
	m := portmap.NewOn(r.Network(), file, func(format string, args ...any) {
		t.Logf(format, args...)
		l.mu.Lock()
		defer l.mu.Unlock()
		l.text = append(l.text, format)
	})
	t.Cleanup(func() { portmap.End(m) }) // before its folder is deleted
	return m, l
}

func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout: ", what)
		}
	}
}

// ways are the methods, one at a time.
func ways() map[string]*portmaptest.Router {
	return map[string]*portmaptest.Router{
		"UPnP":              {UPnP: true},
		"UPnP IGD 2":        {UPnP: true, Version: 2},
		"UPnP by the list":  {UPnP: true, NoLookup: true},
		"UPnP, no limit":    {UPnP: true, OnlyPermanent: true},
		"NAT-PMP":           {PMP: true},
		"PCP":               {PCP: true},
		"NAT-PMP and PCP":   {PMP: true, PCP: true},
		"UPnP, then others": {UPnP: true, PMP: true, PCP: true},
	}
}

// The opening in TCP and in UDP, its renewal, another port, then the
// withdrawal when the option is turned off and when Cinearr closes.
func TestOpen(t *testing.T) {
	for name, r := range ways() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, _, file := use(t, r)
			m.Set(both)
			wait(t, "opened", func() bool { return m.Open() == port })
			if !r.Leads(port, port) || m.Outside() != port {
				t.Fatal("the router does not lead to us")
			}
			if e, _ := r.Entry("TCP", port); r.OnlyPermanent != (e.Lease == 0) || e.Lease > 3600 {
				t.Errorf("open for %d s", e.Lease)
			}
			// renewed before the end, at the same number
			_, _, before := r.Count()
			portmap.Expire(m)
			wait(t, "renewed", func() bool { _, _, n := r.Count(); return n >= before+2 })
			if n, _, _ := r.Count(); n != 2 || !r.Leads(port, port) {
				t.Errorf("%d openings after the renewal", n)
			}
			// another port: the first one is withdrawn
			m.Set(portmap.Ports{TCP: port + 1, UDP: port + 1})
			if m.Open() != 0 {
				t.Error("the old port is still announced")
			}
			wait(t, "other port", func() bool { return m.Open() == port+1 })
			if n, _, _ := r.Count(); n != 2 || !r.Leads(port+1, port+1) {
				t.Errorf("%d openings after the change of port", n)
			}
			// turned off
			m.Set(portmap.Ports{})
			wait(t, "withdrawn", func() bool { n, _, _ := r.Count(); return n == 0 })
			if m.Open() != 0 {
				t.Error("still shown open")
			}
			m.Set(both)
			wait(t, "opened again", func() bool { return m.Open() == port })
			start := time.Now()
			m.Close()
			if n, _, _ := r.Count(); n != 0 || time.Since(start) > 2*time.Second {
				t.Errorf("%d openings left, closed in %s", n, time.Since(start))
			}
			if b, _ := os.ReadFile(file); strings.Contains(string(b), "openings") {
				t.Errorf("openings still noted: %s", b)
			}
		})
	}
}

// Only the protocols used are opened, and the UDP port may have a number of
// its own on this computer.
func TestPorts(t *testing.T) {
	t.Parallel()
	r := &portmaptest.Router{UPnP: true}
	m, _, _ := use(t, r)
	m.Set(portmap.Ports{TCP: port})
	wait(t, "TCP", func() bool { return m.Open() == port })
	if _, ok := r.Entry("UDP", port); ok {
		t.Error("UDP open for nothing")
	}
	m.Set(portmap.Ports{TCP: port, UDP: 40001})
	wait(t, "UDP", func() bool { return m.Open() == port })
	if e, _ := r.Entry("UDP", port); e.Inside != 40001 {
		t.Errorf("UDP: %+v", e)
	}
}

// A port held by another device, or by another program of this computer:
// another one is chosen, and the opening there is left alone.
func TestTaken(t *testing.T) {
	for name, r := range ways() {
		for _, other := range []portmaptest.Entry{
			{Client: "192.168.1.50", Inside: port, Description: "Console"},
			{Client: "192.168.1.50", Inside: port, Description: "Cinearr"},
			{Client: "127.0.0.1", Inside: 3000, Description: "Game"},
		} {
			for _, protocol := range []string{"TCP", "UDP"} {
				t.Run(name+" "+other.Description+" "+protocol, func(t *testing.T) {
					t.Parallel()
					r := &portmaptest.Router{UPnP: r.UPnP, PMP: r.PMP, PCP: r.PCP, NoLookup: r.NoLookup, OnlyPermanent: r.OnlyPermanent, Version: r.Version}
					m, _, _ := use(t, r)
					r.Put(protocol, port, other)
					m.Set(both)
					wait(t, "opened", func() bool { return m.Open() != 0 })
					if n := m.Open(); n == port || !r.Leads(n, port) {
						t.Errorf("port %d", n)
					}
					if n, _, _ := r.Count(); n != 3 {
						t.Errorf("%d openings", n)
					}
					m.Close()
					if e, _ := r.Entry(protocol, port); e != other {
						t.Errorf("the opening of the other: %+v", e)
					}
					if n, _, _ := r.Count(); n != 1 {
						t.Errorf("%d openings left", n)
					}
				})
			}
		}
	}
}

// The user opened the port by hand: it is used, and stays.
func TestOpenedByHand(t *testing.T) {
	t.Parallel()
	r := &portmaptest.Router{UPnP: true}
	m, _, _ := use(t, r)
	mine := portmaptest.Entry{Client: "127.0.0.1", Inside: port, Description: "Torrents"}
	r.Put("TCP", port, mine)
	r.Put("UDP", port, mine)
	m.Set(both)
	wait(t, "found", func() bool { return m.Open() == port })
	m.Close()
	e, _ := r.Entry("TCP", port)
	if _, _, adds := r.Count(); e != mine || adds != 0 {
		t.Errorf("%+v, %d requests", e, adds)
	}
}

// No router, one that stays silent, refuses or answers nonsense: nothing is
// open, one line in the log, and Cinearr closes at once.
func TestNoRouter(t *testing.T) {
	for name, r := range map[string]*portmaptest.Router{
		"silent":  {},
		"refuses": {UPnP: true, PMP: true, PCP: true, Refuse: 2},
		"garbage": {UPnP: true, PMP: true, PCP: true, Garbage: true},
		"absent":  {UPnP: true},
		"slow":    {UPnP: true, Slow: 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, l, _ := use(t, r)
			r.Plug(name != "absent")
			start := time.Now()
			m.Set(both)
			if time.Since(start) > 100*time.Millisecond {
				t.Error("the start waits for the router")
			}
			if name != "slow" {
				wait(t, "given up", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.text) > 0 })
				portmap.Expire(m)
				time.Sleep(200 * time.Millisecond)
				l.mu.Lock()
				if len(l.text) != 1 {
					t.Errorf("%d lines in the log", len(l.text))
				}
				l.mu.Unlock()
			}
			if m.Open() != 0 || m.Outside() != 0 {
				t.Error("shown open")
			}
			if n, _, _ := r.Count(); n != 0 {
				t.Errorf("%d openings", n)
			}
			start = time.Now()
			m.Close()
			if d := time.Since(start); d > 2300*time.Millisecond {
				t.Errorf("closed in %s", d)
			}
		})
	}
}

// Without anything to open, or without a network given, nothing is sent.
func TestSilent(t *testing.T) {
	t.Parallel()
	r := &portmaptest.Router{UPnP: true, PMP: true, PCP: true}
	m, _, _ := use(t, r)
	m.Set(portmap.Ports{})
	time.Sleep(100 * time.Millisecond)
	if _, n, _ := r.Count(); n != 0 {
		t.Errorf("%d packets", n)
	}
	m.Set(both)
	wait(t, "opened", func() bool { return m.Open() == port })
	m.Set(portmap.Ports{})
	wait(t, "withdrawn", func() bool { n, _, _ := r.Count(); return n == 0 })
	time.Sleep(200 * time.Millisecond)
	_, n, _ := r.Count()
	portmap.Expire(m)
	time.Sleep(300 * time.Millisecond)
	if _, after, _ := r.Count(); after != n {
		t.Errorf("%d packets once turned off", after-n)
	}
}

// Another network, the same one after a cut, and a computer that wakes up.
func TestNetworkChange(t *testing.T) {
	t.Parallel()
	r := &portmaptest.Router{UPnP: true}
	m, _, _ := use(t, r)
	r.Plug(false)
	m.Set(both)
	time.Sleep(100 * time.Millisecond)
	r.Plug(true)
	wait(t, "opened once connected", func() bool { return m.Open() == port })
	r.Plug(false)
	wait(t, "closed without a network", func() bool { return m.Open() == 0 })
	r.Forget()
	r.Plug(true)
	wait(t, "opened again", func() bool { return m.Open() == port && r.Leads(port, port) })
	r.Forget()
	portmap.Sleep(m)
	wait(t, "opened again after a sleep", func() bool { return r.Leads(port, port) })
}

// What a run that ended badly left is withdrawn at the next start, and
// nothing else.
func TestLeft(t *testing.T) {
	t.Parallel()
	r := &portmaptest.Router{UPnP: true, OnlyPermanent: true}
	m, _, file := use(t, r)
	m.Set(both)
	wait(t, "opened", func() bool { return m.Open() == port })
	left, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	ours := portmaptest.Entry{Client: "127.0.0.1", Inside: port, Description: "Cinearr"}
	r.Put("TCP", port, ours)
	r.Put("UDP", port, portmaptest.Entry{Client: "192.168.1.50", Inside: port, Description: "Console"}) // given since
	if err := os.WriteFile(file, left, 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ = mapper(t, r, file)
	m.Set(portmap.Ports{TCP: 6000, UDP: 6000})
	wait(t, "opened", func() bool { return m.Open() == 6000 })
	if _, ok := r.Entry("TCP", port); ok {
		t.Error("the opening of the last run is still there")
	}
	if e, _ := r.Entry("UDP", port); e.Description != "Console" {
		t.Error("the opening of another was removed")
	}
	// a file that cannot be read is started again
	m.Close()
	_ = os.WriteFile(file, []byte("{"), 0o600)
	m, _ = mapper(t, r, file)
	m.Set(both)
	wait(t, "opened with a new file", func() bool { return m.Open() != 0 })
	b, _ := os.ReadFile(file)
	if !json.Valid(b) {
		t.Errorf("file: %s", b)
	}
}

// Behind another router, or with an address the provider shares, the port is
// used but not shown as open.
func TestNotPublic(t *testing.T) {
	t.Parallel()
	for _, r := range []*portmaptest.Router{{UPnP: true, External: "192.168.0.10"}, {PMP: true, External: "100.70.1.2"}, {PCP: true, External: "10.0.0.2"}} {
		m, _, _ := use(t, r)
		m.Set(both)
		wait(t, "opened", func() bool { return m.Outside() == port })
		if m.Open() != 0 {
			t.Errorf("%s: shown open", r.External)
		}
	}
}

func TestRoute(t *testing.T) {
	router, client, ok := portmap.System.Route()
	t.Logf("router of this computer: %v, our address: %v, %v", router, client, ok)
	if ok && (!router.Is4() || !client.Is4() || router == client || client == netip.IPv4Unspecified()) {
		t.Error("wrong addresses")
	}
}
