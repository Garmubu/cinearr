package bt

import (
	"encoding/binary"
	"net/netip"
	"time"

	"cinearr/internal/torrent"
)

// The exchange of peers (BEP 11, "ut_pex"): the peers connected tell each
// other, once a minute, whom they are connected to. Never for a private
// torrent (see Torrent.open): the exchange is then neither proposed, nor
// sent, nor read.

const (
	extMetadata = 1 // our numbers of the extension messages
	extPex      = 2

	pexEvery     = time.Minute
	pexMax       = 50  // peers added, and removed, in a message
	pexTooLong   = 200 // a message with more is not honest
	pexFromPeer  = 200 // addresses taken from one peer
	pexInAll     = maxKnown / 2
	flagSeed     = 0x02
	flagUTP      = 0x04 // it takes µTP
	flagOutgoing = 0x10 // we called it: it can be reached
)

// pexState is the exchange with one peer.
type pexState struct {
	id       int // number of ut_pex for the peer (0: it does not take it)
	listen   int // port it listens on, as it tells
	received time.Time
	given    int // addresses taken from it
	sent     time.Time
	told     map[netip.AddrPort]bool
}

// listening is the address at which others can call the peer.
func (p *peer) listening() (netip.AddrPort, bool) {
	a, err := netip.ParseAddrPort(p.addr)
	if err != nil {
		return a, false // a host name given by a tracker
	}
	if p.incoming {
		if p.pex.listen <= 0 || p.pex.listen > 65535 {
			return a, false
		}
		a = netip.AddrPortFrom(a.Addr(), uint16(p.pex.listen))
	}
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port()), true
}

// sendPex tells each peer, once a minute, those that came and went since
// the last time.
func (r *runner) sendPex(now time.Time) {
	if !r.open() {
		return
	}
	var here map[netip.AddrPort]byte
	for p := range r.peers {
		if p.pex.id == 0 || now.Sub(p.pex.sent) < pexEvery {
			continue
		}
		if here == nil {
			here = map[netip.AddrPort]byte{}
			for x := range r.peers {
				if a, ok := x.listening(); ok {
					var f byte
					if r.meta != nil && x.haveN == r.meta.NumPieces() {
						f |= flagSeed
					}
					if x.utp {
						f |= flagUTP
					}
					if !x.incoming {
						f |= flagOutgoing
					}
					here[a] = f
				}
			}
		}
		self, _ := p.listening()
		m := map[string]any{}
		add := func(key string, a netip.AddrPort, flags ...byte) {
			if a.Addr().Is6() {
				key += "6"
			}
			b, _ := m[key].([]byte)
			m[key] = binary.BigEndian.AppendUint16(append(b, a.Addr().AsSlice()...), a.Port())
			if len(flags) > 0 {
				f, _ := m[key+".f"].([]byte)
				m[key+".f"] = append(f, flags...)
			}
		}
		n := 0
		for a, f := range here {
			if a != self && !p.pex.told[a] && n < pexMax {
				n++
				add("added", a, f)
				if p.pex.told == nil {
					p.pex.told = map[netip.AddrPort]bool{}
				}
				p.pex.told[a] = true
			}
		}
		gone := 0
		for a := range p.pex.told {
			if _, ok := here[a]; !ok && gone < pexMax {
				gone++
				add("dropped", a)
				delete(p.pex.told, a)
			}
		}
		if n+gone > 0 {
			p.pex.sent = now
			p.write(frame(msgExtended, []byte{byte(p.pex.id)}, torrent.Encode(m)))
		}
	}
}

// readPex reads the peers another one tells us; false: the message makes no
// sense. Those too frequent or too long are left out, and one peer cannot fill
// our list.
func (r *runner) readPex(p *peer, b []byte) bool {
	now := time.Now()
	if !r.open() || now.Sub(p.pex.received) < pexEvery*3/4 {
		return true
	}
	v, err := torrent.Decode(b)
	d, ok := v.(map[string]any)
	v4, _ := d["added"].([]byte)
	v6, _ := d["added6"].([]byte)
	if err != nil || !ok || len(v4)%6 != 0 || len(v6)%18 != 0 {
		return false
	}
	p.pex.received = now
	if len(v4)/6+len(v6)/18 > pexTooLong {
		return true
	}
	from, _ := netip.ParseAddrPort(p.addr)
	n := 0
	for _, a := range append(compactPeers(v4, 4), compactPeers(v6, 16)...) {
		addr, err := netip.ParseAddrPort(a)
		if err != nil || n >= pexMax || p.pex.given >= pexFromPeer || r.pexKnown >= pexInAll {
			break
		}
		if inside(addr.Addr()) && !inside(from.Addr()) {
			continue // a peer of the Internet has nothing to say of our local network
		}
		n++
		if r.addPeer(a, fromPex) {
			p.pex.given++
			r.pexKnown++
		}
	}
	r.connect()
	return true
}

// inside tells the addresses of this computer or of its local network.
func inside(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
}

// unreachable forgets an address that only came from other peers, or from
// the DHT, once several calls failed: dead addresses do not fill the list.
func (r *runner) unreachable(addr string, c *candidate) {
	if c.from&fromTracker == 0 && c.fails >= 3 {
		if c.from == fromPex {
			r.pexKnown--
		}
		delete(r.known, addr)
	}
}
