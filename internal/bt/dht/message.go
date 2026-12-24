package dht

import (
	"encoding/binary"
	"net/netip"

	"cinearr/internal/torrent"
)

// maxPacket is the size above which a packet is not one of the DHT: its
// messages fit in a packet of the network.
const maxPacket = 1500

// message is a KRPC message (BEP 5), read and checked.
type message struct {
	tid  []byte
	kind byte   // 'q', 'r' or 'e'
	name string // of a query
	body map[string]any
	ip   netip.Addr // our address, as the other node sees it (BEP 42)
	ro   bool       // read-only node (BEP 43): never asked anything
	code int64      // of an error
}

func parse(b []byte) (message, bool) {
	if len(b) < 2 || len(b) > maxPacket || b[0] != 'd' {
		return message{}, false
	}
	v, _, err := torrent.DecodePrefix(b)
	d, ok := v.(map[string]any)
	if err != nil || !ok {
		return message{}, false
	}
	var m message
	m.tid, _ = d["t"].([]byte)
	kind, _ := d["y"].([]byte)
	if len(m.tid) == 0 || len(m.tid) > 32 || len(kind) != 1 {
		return message{}, false
	}
	m.kind = kind[0]
	if ip, ok := d["ip"].([]byte); ok && (len(ip) == 6 || len(ip) == 18) {
		m.ip, _ = netip.AddrFromSlice(ip[:len(ip)-2])
		m.ip = m.ip.Unmap()
	}
	if ro, ok := d["ro"].(int64); ok {
		m.ro = ro == 1
	}
	switch m.kind {
	case 'q':
		name, _ := d["q"].([]byte)
		m.name = string(name)
		m.body, _ = d["a"].(map[string]any)
	case 'r':
		m.body, _ = d["r"].(map[string]any)
	case 'e':
		if l, _ := d["e"].([]any); len(l) > 0 {
			m.code, _ = l[0].(int64)
		}
		return m, true
	default:
		return message{}, false
	}
	return m, m.body != nil
}

// id reads an identifier of the body.
func (m message) id(key string) (id ID, ok bool) {
	b, _ := m.body[key].([]byte)
	if len(b) != len(id) {
		return id, false
	}
	return ID(b), true
}

func (m message) bytes(key string) []byte { b, _ := m.body[key].([]byte); return b }

func compactAddr(a netip.AddrPort) []byte {
	return binary.BigEndian.AppendUint16(a.Addr().Unmap().AsSlice(), a.Port())
}

func readAddr(b []byte) netip.AddrPort {
	ip, _ := netip.AddrFromSlice(b[:len(b)-2])
	return netip.AddrPortFrom(ip.Unmap(), binary.BigEndian.Uint16(b[len(b)-2:]))
}

// usable tells the addresses that can be those of a node or of a peer.
func usable(a netip.AddrPort) bool {
	ip := a.Addr()
	return a.Port() > 0 && ip.IsValid() && !ip.IsUnspecified() && !ip.IsMulticast() && ip != netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

func compactNodes(nodes []*node) []byte {
	var out []byte
	for _, n := range nodes {
		out = append(append(out, n.id[:]...), compactAddr(n.addr)...)
	}
	return out
}

// readNodes reads the nodes of an answer: at most 16, a full bucket and a
// margin.
func readNodes(b []byte, v6 bool) []node {
	size := 26
	if v6 {
		size = 38
	}
	var out []node
	for ; len(b) >= size && len(out) < 2*bucketSize; b = b[size:] {
		if a := readAddr(b[20:size]); usable(a) && a.Addr().Is4() != v6 {
			out = append(out, node{id: ID(b[:20]), addr: a})
		}
	}
	return out
}

// readPeers reads the peers of an answer.
func readPeers(v any) []netip.AddrPort {
	list, _ := v.([]any)
	var out []netip.AddrPort
	for _, x := range list {
		b, _ := x.([]byte)
		if (len(b) == 6 || len(b) == 18) && len(out) < maxValues {
			if a := readAddr(b); usable(a) {
				out = append(out, a)
			}
		}
	}
	return out
}
