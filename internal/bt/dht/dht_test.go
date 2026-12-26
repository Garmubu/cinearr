package dht

import (
	"context"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"runtime"
	"sync"
	"testing"
	"time"

	"cinearr/internal/torrent"
)

func TestMain(m *testing.M) {
	Bootstrap = nil
	queryTimeout = 300 * time.Millisecond
	m.Run()
}

// network carries the packets between the nodes of a test.
type network struct {
	mu    sync.Mutex
	nodes map[netip.AddrPort]func(b []byte, from netip.AddrPort)
	count map[netip.AddrPort]int // packets received
	big   map[netip.AddrPort]int // the largest
}

func newNetwork() *network {
	return &network{nodes: map[netip.AddrPort]func([]byte, netip.AddrPort){}, count: map[netip.AddrPort]int{}, big: map[netip.AddrPort]int{}}
}

func (n *network) send(b []byte, from, to netip.AddrPort) {
	n.mu.Lock()
	h := n.nodes[to]
	n.count[to]++
	n.big[to] = max(n.big[to], len(b))
	n.mu.Unlock()
	if h != nil {
		go func() {
			buf := append([]byte(nil), b...) // used again after the call, as the buffer of a port
			h(buf, from)
			clear(buf)
		}()
	}
}

func (n *network) remove(a netip.AddrPort) {
	n.mu.Lock()
	delete(n.nodes, a)
	n.mu.Unlock()
}

// start runs a node at addr.
func (n *network) start(t *testing.T, addr string, state []byte, bootstrap ...string) *Server {
	t.Helper()
	a := netip.MustParseAddrPort(addr)
	var s *Server
	ready := make(chan struct{})
	n.mu.Lock()
	n.nodes[a] = func(b []byte, from netip.AddrPort) { <-ready; s.Handle(b, from) }
	n.mu.Unlock()
	s = New(Options{State: state, Bootstrap: bootstrap, IPv6: a.Addr().Is6(),
		Send: func(b []byte, to netip.AddrPort) error { n.send(b, a, to); return nil }})
	close(ready)
	t.Cleanup(s.Close)
	return s
}

func addrOf(i int) string { return fmt.Sprintf("62.%d.%d.%d:%d", i/250, i%250, 1+i%200, 6881+i) }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timeout: %s", what)
}

// The identifiers of BEP 42, for the addresses it gives as examples.
func TestSecureID(t *testing.T) {
	for _, c := range []struct {
		ip string
		id string
	}{
		{"124.31.75.21", "5fbfbff10c5d6a4ec8a88e4c6ab4c28b95eee401"},
		{"21.75.31.124", "5a3ce9c14e7a08645677bbd1cfe7d8f956d53256"},
		{"65.23.51.170", "a5d43220bc8f112a3d426c84764f8c2a1150e616"},
		{"84.124.73.14", "1b0321dd1bb1fe518101ceef99462b947a01ff41"},
		{"43.213.53.83", "e56f6cbf5b7c4be0237986d5243b87aa6d51305a"},
	} {
		b, _ := hex.DecodeString(c.id)
		ip := netip.MustParseAddr(c.ip)
		if !secure(ID(b), ip) {
			t.Errorf("%s refused for %s", c.id, c.ip)
		}
		if secure(ID(b), ip.Next()) {
			t.Errorf("%s taken for another address", c.id)
		}
		if !secure(secureID(ip), ip) {
			t.Errorf("our own identifier refused for %s", c.ip)
		}
	}
	if ip := netip.MustParseAddr("2001:db8::1"); !secure(secureID(ip), ip) {
		t.Error("IPv6 identifier refused")
	}
}

// The table takes 8 nodes per bucket, prefers those that answer, and
// forgets those that no longer do.
func TestTable(t *testing.T) {
	now := time.Now()
	tb := table{self: ID{}}
	id := func(first byte, n int) ID { x := ID{first}; x[19] = byte(n); return x }
	addr := func(n int) netip.AddrPort { return netip.MustParseAddrPort(addrOf(n)) }
	for i := 0; i < 8; i++ {
		tb.answered(id(0x80, i), addr(i), now.Add(time.Duration(i)*time.Second))
	}
	if d := tb.answered(id(0x80, 8), addr(8), now); d != nil || tb.len() != 8 {
		t.Fatalf("a full bucket of good nodes changed: %v, %d nodes", d, tb.len())
	}
	if tb.answered(id(0x40, 1), addr(1), now); tb.len() != 8 {
		t.Error("two nodes from the same address")
	}
	// the oldest is questioned once it has not been seen for a while
	later := now.Add(goodFor + 5*time.Second)
	if d := tb.answered(id(0x80, 8), addr(8), later); d == nil || d.id != id(0x80, 0) {
		t.Fatalf("node questioned: %v", d)
	}
	// its silence leaves the place
	tb.failed(id(0x80, 0), addr(0))
	tb.failed(id(0x80, 0), addr(0))
	tb.answered(id(0x80, 8), addr(8), later)
	if tb.find(id(0x80, 0)) != nil || tb.find(id(0x80, 8)) == nil || tb.len() != 8 {
		t.Error("a silent node was kept instead of one that answers")
	}
	for i := 0; i < 10; i++ {
		tb.failed(id(0x80, 8), addr(8))
	}
	if tb.find(id(0x80, 8)) != nil {
		t.Error("a node that never answers any more was kept")
	}
	// the closest first
	tb = table{self: ID{0xff}}
	for i := 0; i < 8; i++ {
		tb.answered(id(byte(i), 0), addr(i), now)
	}
	if c := tb.closest(ID{5}, 2); len(c) != 2 || c[0].id[0] != 5 || c[1].id[0] != 4 {
		t.Errorf("closest = %v", c)
	}
	tb.rename(ID{1})
	if tb.self != (ID{1}) || tb.find(ID{1}) != nil || tb.find(ID{5}) == nil {
		t.Error("nodes lost by the change of identifier")
	}
}

// A network of 60 nodes: a peer announced by one is found by another, which
// only knew one node; the search also works after a restart without any
// bootstrap node, and when half of the network has gone.
func TestSearch(t *testing.T) {
	n := newNetwork()
	first := addrOf(0)
	n.start(t, first, nil)
	var all []*Server
	for i := 1; i < 60; i++ {
		s := n.start(t, addrOf(i), nil, first)
		all = append(all, s)
		waitFor(t, "node joined", func() bool { return s.Nodes() > 0 })
	}
	hash := randomID()
	if got := all[10].Search(context.Background(), hash, 51420, func([]netip.AddrPort) {}); got == 0 {
		t.Fatal("no node answered")
	}
	find := func(s *Server) (out []netip.AddrPort) {
		s.Search(context.Background(), hash, 0, func(a []netip.AddrPort) { out = append(out, a...) })
		return out
	}
	want := netip.AddrPortFrom(netip.MustParseAddrPort(addrOf(11)).Addr(), 51420)
	got := find(all[50])
	if len(got) == 0 || got[0] != want {
		t.Fatalf("peers = %v, want %v", got, want)
	}
	state := all[50].State()
	all[50].Close()
	n.remove(netip.MustParseAddrPort(addrOf(51)))
	// 24 others are gone, none of those that keep the announcement: without
	// them, the peer cannot be found until it is announced again
	gone := 0
	for i, s := range all {
		s.mu.Lock()
		keeps := s.stored[hash] != nil
		s.mu.Unlock()
		if i != 10 && i != 50 && !keeps && gone < 24 {
			n.remove(netip.MustParseAddrPort(addrOf(i + 1)))
			gone++
		}
	}
	if gone < 24 {
		t.Fatalf("only %d nodes gone", gone)
	}
	again := n.start(t, addrOf(51), state)
	waitFor(t, "joined from the saved nodes", func() bool { return again.Nodes() >= 3 })
	waitFor(t, "the peer again", func() bool {
		time.Sleep(300 * time.Millisecond)
		got := find(again)
		return len(got) > 0 && got[0] == want
	})
}

// Our identifier follows our address once enough nodes agree on it.
func TestIdentifierFollowsAddress(t *testing.T) {
	n := newNetwork()
	first := addrOf(0)
	n.start(t, first, nil)
	var last *Server
	for i := 1; i < 25; i++ {
		last = n.start(t, addrOf(i), nil, first)
	}
	ip := netip.MustParseAddrPort(addrOf(24)).Addr()
	waitFor(t, "identifier bound to the address", func() bool {
		time.Sleep(300 * time.Millisecond) // the others limit their answers
		last.lookup(context.Background(), last.families[0], randomID(), "find_node", nil)
		return secure(last.self(last.families[0]), ip)
	})
	if last.Nodes() == 0 {
		t.Error("the nodes were lost")
	}
}

// IPv6 has its own table and its own search.
func TestIPv6(t *testing.T) {
	n := newNetwork()
	addr := func(i int) string { return fmt.Sprintf("[2a01:%x::%x]:6881", i+1, i+1) }
	n.start(t, addr(0), nil)
	var s []*Server
	for i := 1; i < 12; i++ {
		x := n.start(t, addr(i), nil, addr(0))
		s = append(s, x)
		waitFor(t, "joined", func() bool { return x.Nodes() > 0 })
	}
	hash := randomID()
	s[2].Search(context.Background(), hash, 7000, func([]netip.AddrPort) {})
	var got []netip.AddrPort
	s[9].Search(context.Background(), hash, 0, func(a []netip.AddrPort) { got = append(got, a...) })
	if len(got) == 0 || got[0] != netip.MustParseAddrPort("[2a01:4::4]:7000") {
		t.Errorf("peers = %v", got)
	}
}

// client asks one node directly and returns its answer.
type client struct {
	n    *network
	addr netip.AddrPort
	got  chan message
}

func newClient(n *network, addr string, ping bool) *client {
	c := &client{n: n, addr: netip.MustParseAddrPort(addr), got: make(chan message, 10)}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.nodes[c.addr] = func(b []byte, from netip.AddrPort) {
		m, ok := parse(append([]byte(nil), b...))
		if ok && m.kind == 'q' {
			if ping { // proves that the address is real
				n.send(torrent.Encode(map[string]any{"t": m.tid, "y": "r", "r": map[string]any{"id": make([]byte, 20)}}), c.addr, from)
			}
			return
		}
		c.got <- m
	}
	return c
}

func (c *client) ask(t *testing.T, to, name string, args map[string]any) message {
	t.Helper()
	args["id"] = make([]byte, 20)
	c.n.send(torrent.Encode(map[string]any{"t": "aa", "y": "q", "q": name, "a": args}), c.addr, netip.MustParseAddrPort(to))
	select {
	case m := <-c.got:
		return m
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: no answer", name)
		return message{}
	}
}

// A peer is only stored with a token given to the same address, not older
// than two periods.
func TestTokens(t *testing.T) {
	n := newNetwork()
	addr := addrOf(0)
	s := n.start(t, addr, nil)
	hash := randomID()
	c, other := newClient(n, addrOf(1), false), newClient(n, addrOf(2), false)
	token := c.ask(t, addr, "get_peers", map[string]any{"info_hash": hash[:]}).bytes("token")
	announce := func(c *client, token []byte) byte {
		return c.ask(t, addr, "announce_peer", map[string]any{"info_hash": hash[:], "port": 1000, "token": token}).kind
	}
	count := func() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.stored[hash]) }
	if announce(c, []byte("nonsense")) != 'e' || announce(c, nil) != 'e' || announce(other, token) != 'e' || count() != 0 {
		t.Fatal("announced with a wrong token")
	}
	if announce(c, token) != 'r' || count() != 1 {
		t.Fatal("a right token was refused")
	}
	rotate := func() { s.mu.Lock(); s.rotateLocked(); s.mu.Unlock() }
	rotate()
	if announce(c, token) != 'r' {
		t.Error("the token of the previous period was refused")
	}
	rotate()
	time.Sleep(time.Second) // the limit of the answers to one address
	if announce(c, token) != 'e' {
		t.Error("an old token was taken")
	}
	if m := c.ask(t, addr, "vote", map[string]any{}); m.kind != 'e' || m.code != 204 {
		t.Errorf("unknown query: %+v", m)
	}
}

// What is kept and sent for the others is bounded, and the answer to an
// address that never proved it is real stays small.
func TestLimits(t *testing.T) {
	n := newNetwork()
	addr := addrOf(0)
	s := n.start(t, addr, nil)
	hash := randomID()
	s.mu.Lock()
	for i := 0; i < 5000; i++ {
		s.storeLocked(hash, netip.MustParseAddrPort(addrOf(i)).Addr(), 1000)
		s.storeLocked(randomID(), netip.MustParseAddrPort(addrOf(i)).Addr(), 1000)
	}
	hashes, peers := len(s.stored), len(s.stored[hash])
	s.mu.Unlock()
	if hashes > maxHashes || peers > maxStored {
		t.Errorf("%d torrents and %d peers kept", hashes, peers)
	}
	liar := newClient(n, addrOf(7000), false)
	liar.ask(t, addr, "get_peers", map[string]any{"info_hash": hash[:], "want": []any{"n4", "n6"}})
	n.mu.Lock()
	b := n.big[liar.addr]
	n.mu.Unlock()
	if b > 300 {
		t.Errorf("%d bytes sent to an address not proved", b)
	}
	real := newClient(n, addrOf(7001), true)
	real.ask(t, addr, "ping", map[string]any{})
	waitFor(t, "known node", func() bool { return s.Nodes() == 1 })
	if v := readPeers(real.ask(t, addr, "get_peers", map[string]any{"info_hash": hash[:]}).body["values"]); len(v) != maxValues {
		t.Errorf("%d peers to a known node", len(v))
	}
	// one address asking a lot is left without answers
	n.mu.Lock()
	n.count[liar.addr] = 0
	n.nodes[liar.addr] = func([]byte, netip.AddrPort) {}
	n.mu.Unlock()
	q := torrent.Encode(map[string]any{"t": "aa", "y": "q", "q": "ping", "a": map[string]any{"id": make([]byte, 20)}})
	for i := 0; i < 1000; i++ {
		s.Handle(q, liar.addr)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if c := n.count[liar.addr]; c > 2*answersEach+20 {
		t.Errorf("%d packets sent to one address", c)
	}
}

// Nodes of the Internet cannot send us to the local network.
func TestLocalAddressesIgnored(t *testing.T) {
	n := newNetwork()
	evil := netip.MustParseAddrPort(addrOf(1))
	inside := netip.MustParseAddrPort("192.168.1.1:53")
	n.nodes[evil] = func(b []byte, from netip.AddrPort) {
		if m, ok := parse(b); ok && m.kind == 'q' {
			id := randomID()
			n.send(torrent.Encode(map[string]any{"t": m.tid, "y": "r", "r": map[string]any{"id": id[:], "token": "x",
				"nodes": append(id[:], compactAddr(inside)...), "values": []any{compactAddr(inside)}}}), evil, from)
		}
	}
	s := n.start(t, addrOf(0), nil, addrOf(1))
	waitFor(t, "joined", func() bool { return s.Nodes() > 0 })
	s.Search(context.Background(), randomID(), 0, func(a []netip.AddrPort) { t.Errorf("peers = %v", a) })
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.count[inside] > 0 {
		t.Error("a packet was sent to the local network")
	}
}

// Once closed, a node sends nothing more and leaves no goroutine.
func TestClose(t *testing.T) {
	before := runtime.NumGoroutine()
	n := newNetwork()
	s := n.start(t, addrOf(0), nil)
	peer := newClient(n, addrOf(1), true)
	peer.ask(t, addrOf(0), "ping", map[string]any{})
	s.Close()
	n.mu.Lock()
	n.count[peer.addr] = 0
	n.mu.Unlock()
	s.Search(context.Background(), randomID(), 5000, func([]netip.AddrPort) {})
	s.AddNode(peer.addr)
	s.Handle(torrent.Encode(map[string]any{"t": "aa", "y": "q", "q": "ping", "a": map[string]any{"id": make([]byte, 20)}}), peer.addr)
	time.Sleep(100 * time.Millisecond)
	n.mu.Lock()
	if n.count[peer.addr] != 0 {
		t.Error("a packet was sent after the end")
	}
	n.mu.Unlock()
	waitFor(t, "goroutines ended", func() bool { return runtime.NumGoroutine() <= before })
}

// Random, cut and altered packets neither crash the node nor make it grow.
func FuzzHandle(f *testing.F) {
	id := make([]byte, 20)
	q := func(name string, a map[string]any) []byte {
		a["id"] = id
		return torrent.Encode(map[string]any{"t": "aa", "y": "q", "q": name, "a": a})
	}
	f.Add(q("ping", map[string]any{}))
	f.Add(q("find_node", map[string]any{"target": id, "want": []any{"n4", "n6"}}))
	f.Add(q("get_peers", map[string]any{"info_hash": id}))
	f.Add(q("announce_peer", map[string]any{"info_hash": id, "port": 1, "token": "x", "implied_port": 1}))
	f.Add(torrent.Encode(map[string]any{"t": "\x00\x00\x00\x01", "y": "r", "r": map[string]any{"id": id, "nodes": make([]byte, 26*3), "values": []any{"123456"}}, "ip": "123456"}))
	f.Add([]byte("d1:y1:ee"))
	s := New(Options{Send: func([]byte, netip.AddrPort) error { return nil }, IPv6: true})
	defer s.Close()
	f.Fuzz(func(t *testing.T, b []byte) {
		s.Handle(b, netip.MustParseAddrPort(addrOf(rand.IntN(58000))))
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.stored) > maxHashes || len(s.pending) > maxPending || len(s.each) > answersLimit {
			t.Fatalf("%d torrents, %d queries, %d addresses kept", len(s.stored), len(s.pending), len(s.each))
		}
	})
}
