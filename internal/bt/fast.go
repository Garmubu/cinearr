package bt

import (
	"crypto/sha1"
	"encoding/binary"
	"net/netip"
	"slices"
	"time"
)

// The Fast Extension (BEP 6), with the peers that also announce it: what a
// peer has told in one message, requests answered or refused instead of left
// aside, and a few pieces given before the first unchoke.

const (
	msgSuggest     = 0x0D
	msgHaveAll     = 0x0E
	msgHaveNone    = 0x0F
	msgReject      = 0x10
	msgAllowedFast = 0x11
)

const (
	// allowedFastSet is the number of pieces given to a peer that starts,
	// the one the norm advises.
	allowedFastSet = 10
	// maxHints bounds the pieces a peer allows or suggests.
	maxHints = 64
	// maxRefusals is how many requests in a row a peer that lets us download
	// may refuse: more than one that takes fewer requests than we send.
	maxRefusals = 2 * maxPending
	// maxUnasked bounds the refusals of requests never made.
	maxUnasked = 8
	// refusalTime is how long a block refused is not asked again to the peer.
	refusalTime = time.Minute
)

// fastState is what the extension keeps of a peer that has it. It belongs to
// the loop of the torrent.
type fastState struct {
	told      bool             // it said once whether it has all or nothing
	all       bool             // it has everything, said before the metadata of a magnet link
	allowed   []int            // pieces it gives while it chokes us
	suggested []int            // pieces it advises
	owed      map[blockKey]int // requests it has to answer, those we gave up included
	refused   map[blockKey]time.Time
	refusals  int // since the last block
	unasked   int
	given     map[int]int64 // pieces we give while we choke it → bytes left to give
}

// fastMessage reads the messages of the extension; false: the peer breaks
// its rules.
func (r *runner) fastMessage(p *peer, m message) bool {
	want := map[int]int{msgSuggest: 4, msgHaveAll: 0, msgHaveNone: 0, msgReject: 12, msgAllowedFast: 4}[m.id]
	if !p.fast || len(m.payload) != want {
		return false
	}
	switch m.id {
	case msgHaveAll, msgHaveNone:
		if p.f.told {
			return false
		}
		p.f.told, p.f.all = true, m.id == msgHaveAll
		if r.meta != nil {
			r.hasAllOrNone(p)
		}
	case msgSuggest, msgAllowedFast:
		list := &p.f.suggested
		if m.id == msgAllowedFast {
			list = &p.f.allowed
		}
		i := binary.BigEndian.Uint32(m.payload)
		if r.meta != nil && int64(i) >= int64(r.meta.NumPieces()) {
			return false
		}
		if n := int(i & (1<<31 - 1)); len(*list) < maxHints && !slices.Contains(*list, n) {
			*list = append(*list, n)
		}
		r.fill(p)
	case msgReject:
		return r.refusal(p, m.payload)
	}
	return true
}

// hasAllOrNone applies what the peer said once the pieces are known.
func (r *runner) hasAllOrNone(p *peer) {
	b := newBitfield(r.meta.NumPieces())
	if p.f.all {
		for i := range b {
			b[i] = 0xFF
		}
	}
	r.setBitfield(p, b)
}

// realPieces leaves out the numbers that are none of the torrent, which a
// peer gave before its metadata were known.
func (r *runner) realPieces(list []int) []int {
	return slices.DeleteFunc(list, func(i int) bool { return i >= r.meta.NumPieces() })
}

// refusal is the answer to a request the peer will not serve: its block is
// asked to another one at once.
func (r *runner) refusal(p *peer, b []byte) bool {
	k := blockKey{int(binary.BigEndian.Uint32(b)), int(binary.BigEndian.Uint32(b[4:]))}
	if !p.answered(k) {
		p.f.unasked++
		return p.f.unasked <= maxUnasked
	}
	if _, ok := p.pending[k]; !ok {
		return true // given up since
	}
	delete(p.pending, k)
	p.f.refused[k] = time.Now()
	if p.peerChoking {
		// refused although allowed: not asked again before the unchoke
		p.f.allowed = slices.DeleteFunc(p.f.allowed, func(i int) bool { return i == k.piece })
	} else if p.f.refusals++; p.f.refusals > maxRefusals {
		return false
	}
	if part := r.pieces[k.piece]; part != nil {
		part.asked[k.begin/blockSize]--
		for q := range r.peers {
			if q != p {
				r.fill(q)
			}
		}
	}
	return true
}

// answered counts the answer of the peer to a request; false: there was
// none.
func (p *peer) answered(k blockKey) bool {
	n := p.f.owed[k]
	if n > 1 {
		p.f.owed[k] = n - 1
	} else {
		delete(p.f.owed, k)
	}
	return n > 0
}

// asked notes a request made to the peer.
func (p *peer) asked(k blockKey) {
	if p.fast {
		p.f.owed[k]++
	}
}

// refuses reports that the peer has just refused a block.
func (p *peer) refuses(k blockKey) bool {
	at, ok := p.f.refused[k]
	return ok && time.Since(at) < refusalTime
}

// gives reports whether the peer lets us download a piece now.
func (p *peer) gives(piece int) bool {
	return p.have.has(piece) && (!p.peerChoking || slices.Contains(p.f.allowed, piece))
}

// fastTick forgets the old refusals; false: the peer leaves too many
// requests without an answer.
func (p *peer) fastTick(now time.Time) bool {
	for k, at := range p.f.refused {
		if now.Sub(at) >= refusalTime {
			delete(p.f.refused, k)
		}
	}
	return len(p.f.owed) <= 8*maxPending
}

// faulty drops a peer that breaks the rules; it is no longer called after a
// few times, like one that sends wrong data.
func (r *runner) faulty(p *peer) {
	if c := r.known[p.addr]; c != nil {
		c.bad++
		c.banned = c.banned || c.bad >= 3
	}
	r.drop(p)
}

// ---------------------------------------------------------------------------
// What we give

// tellPieces is the first message to a peer: the pieces we have. Those
// without the extension only receive it when there is one.
func (r *runner) tellPieces(p *peer) {
	switch {
	case p.fast && (r.meta == nil || r.haveN == 0):
		p.write(frame(msgHaveNone))
	case p.fast && r.haveN == r.meta.NumPieces():
		p.write(frame(msgHaveAll))
	case r.meta != nil && r.haveN > 0:
		p.write(frame(msgBitfield, r.have))
	}
}

// tellLate tells the pieces found on the disk once the metadata of a magnet
// link are known.
func (r *runner) tellLate(p *peer) {
	if r.haveN == 0 {
		return
	}
	if !p.fast {
		p.write(frame(msgBitfield, r.have))
		return
	}
	var b []byte // a bitfield can only be the first message
	for i := range r.meta.NumPieces() {
		if r.have.has(i) {
			b = append(b, frame(msgHave, u32(uint32(i)))...)
		}
	}
	p.write(b)
}

// allowFast gives a few pieces to a peer that has almost none, which it can
// ask for although it is choked: it has something to exchange earlier.
func (r *runner) allowFast(p *peer) {
	if !p.fast || p.f.given != nil || p.haveN >= allowedFastSet || r.haveN == 0 {
		return
	}
	a, err := netip.ParseAddrPort(p.addr)
	if err != nil {
		return
	}
	p.f.given = map[int]int64{}
	for _, i := range allowedFast(a.Addr(), r.t.hash, r.meta.NumPieces(), allowedFastSet) {
		if r.have.has(i) && !p.have.has(i) {
			p.f.given[i] = r.meta.PieceSize(i)
			p.write(frame(msgAllowedFast, u32(uint32(i))))
		}
	}
}

// allowedFast is the set of the norm for the address of a peer: the same for
// everyone, so that it does not obtain more by calling more clients. The
// norm has none for IPv6.
func allowedFast(a netip.Addr, hash [20]byte, pieces, k int) []int {
	a = a.Unmap()
	if !a.Is4() || pieces <= 0 {
		return nil
	}
	var out []int
	ip := a.As4()
	x := append([]byte{ip[0], ip[1], ip[2], 0}, hash[:]...)
	for k = min(k, pieces); len(out) < k; {
		sum := sha1.Sum(x)
		x = sum[:]
		for j := 0; j < len(x) && len(out) < k; j += 4 {
			if i := int(binary.BigEndian.Uint32(x[j:]) % uint32(pieces)); !slices.Contains(out, i) {
				out = append(out, i)
			}
		}
	}
	return out
}

// request serves a block asked by a peer, or refuses it.
func (r *runner) request(p *peer, b []byte) {
	i, begin, length := int(binary.BigEndian.Uint32(b)), int(binary.BigEndian.Uint32(b[4:])), int(binary.BigEndian.Uint32(b[8:]))
	req := blockReq{piece: i, begin: begin, length: length}
	if r.meta == nil || !r.have.has(i) || length <= 0 || length > 128<<10 || int64(begin+length) > r.meta.PieceSize(i) {
		p.reject(req)
		return
	}
	if p.choking.Load() {
		// each piece allowed is given once
		if p.f.given[i] < int64(length) || p.haveN >= allowedFastSet {
			p.reject(req)
			return
		}
		p.f.given[i] -= int64(length)
		req.allowed = true
	}
	select {
	case p.serve <- req:
	default:
		p.reject(req)
	}
}

// reject refuses a request. A peer that sends more of them than it may, and
// does not read the answers, only waits for them.
func (p *peer) reject(q blockReq) {
	if !p.fast {
		return
	}
	select {
	case p.send <- q.rejection():
	default:
	}
}

func (q blockReq) rejection() []byte {
	return frame(msgReject, u32(uint32(q.piece), uint32(q.begin), uint32(q.length)))
}
