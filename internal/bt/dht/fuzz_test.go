package dht

import (
	"net/netip"
	"testing"
	"time"

	"cinearr/internal/torrent"
)

// FuzzPacket: whatever a packet holds, question or answer, it is used or left
// aside.
func FuzzPacket(f *testing.F) {
	id := make([]byte, 20)
	for _, m := range []map[string]any{
		{"t": "aa", "y": "q", "q": "ping", "a": map[string]any{"id": id}},
		{"t": "aa", "y": "q", "q": "find_node", "a": map[string]any{"id": id, "target": id, "want": []any{"n4", "n6"}}},
		{"t": "aa", "y": "q", "q": "get_peers", "a": map[string]any{"id": id, "info_hash": id}},
		{"t": "aa", "y": "q", "q": "announce_peer", "a": map[string]any{"id": id, "info_hash": id, "port": -1, "token": "x"}},
		{"t": "\x00\x00\x00\x01", "y": "r", "ip": "abcdef", "r": map[string]any{"id": id, "nodes": make([]byte, 53), "nodes6": make([]byte, 39), "token": "x", "values": []any{"abcdef", "a", 1}}},
		{"t": "\x00\x00\x00\x01", "y": "e", "e": []any{201, "error"}},
		{"t": "\x00\x00\x00\x01", "y": "r", "r": map[string]any{}},
		{"t": "", "y": "q"}, {"y": 1, "t": 2, "q": 3, "a": 4},
	} {
		f.Add(torrent.Encode(m), false)
		f.Add(torrent.Encode(m), true)
	}
	s := New(Options{IPv6: true, Send: func([]byte, netip.AddrPort) error { return nil }})
	f.Cleanup(s.Close)
	f.Fuzz(func(t *testing.T, b []byte, v6 bool) {
		from := netip.MustParseAddrPort("192.0.2.1:6881")
		if v6 {
			from = netip.MustParseAddrPort("[2001:db8::1]:6881")
		}
		q := &query{to: from, answer: make(chan message, 1)}
		s.mu.Lock()
		s.pending[1] = q
		s.second = 0 // no limit on the answers
		s.mu.Unlock()
		s.Handle(b, from)
		select {
		case m := <-q.answer: // what a search reads of it
			for _, n := range append(readNodes(m.bytes("nodes"), false), readNodes(m.bytes("nodes6"), true)...) {
				if !usable(n.addr) {
					t.Fatal(n.addr)
				}
			}
			for _, a := range readPeers(m.body["values"]) {
				if !usable(a) {
					t.Fatal(a)
				}
			}
		default:
		}
		locked := make(chan struct{})
		go func() { s.Nodes(); close(locked) }()
		select {
		case <-locked:
		case <-time.After(5 * time.Second):
			t.Fatal("the node stays locked")
		}
	})
}
