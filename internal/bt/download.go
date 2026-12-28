package bt

import (
	"crypto/sha1"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"sort"
	"time"
)

// The download of the pieces of a torrent: blocks asked to the peers, pieces
// checked, then written.

type pieceResult struct {
	part *partial
	ok   bool
	err  error
}

// partial is a piece being downloaded, kept in memory until it is checked.
type partial struct {
	index int
	buf   []byte
	got   []bool
	asked []int8 // requests in flight, per block
	left  int
	peers map[*peer]bool
}

// blockLen is the length of block b of piece i.
func (r *runner) blockLen(i, b int) int {
	return int(min(int64(blockSize), r.meta.PieceSize(i)-int64(b)*blockSize))
}

// fill asks p for blocks, up to the number of requests in flight.
func (r *runner) fill(p *peer) {
	if r.meta == nil || r.seed || r.seedOnly || r.check || p.peerChoking && len(p.f.allowed) == 0 || !p.amInterested || p.snubbed {
		return
	}
	want := maxPending
	if p.down.perSec > 0 {
		want = int(min(float64(maxPending), max(8, p.down.perSec*3/blockSize)))
	}
	for len(p.pending) < want {
		part, b := r.nextBlock(p)
		if part == nil {
			return
		}
		k := blockKey{part.index, b * blockSize}
		p.pending[k] = time.Now()
		p.asked(k)
		part.asked[b]++
		p.write(frame(msgRequest, u32(uint32(part.index), uint32(k.begin), uint32(r.blockLen(part.index, b)))))
	}
}

// nextBlock picks the next block to ask p: in a piece already started,
// else in a new piece (the rarest, or the next one in order when
// sequential), else, at the very end, a block already asked to another.
func (r *runner) nextBlock(p *peer) (*partial, int) {
	for _, part := range r.sortedPieces() {
		if !p.gives(part.index) {
			continue
		}
		for b := range part.got {
			if !part.got[b] && part.asked[b] == 0 && !p.refuses(blockKey{part.index, b * blockSize}) {
				return part, b
			}
		}
	}
	if part := r.newPiece(p); part != nil {
		return part, 0
	}
	for _, part := range r.sortedPieces() {
		if !p.gives(part.index) {
			continue
		}
		for b := range part.got {
			if !part.got[b] && part.asked[b] < 2 {
				k := blockKey{part.index, b * blockSize}
				if _, mine := p.pending[k]; !mine && !p.refuses(k) {
					return part, b
				}
			}
		}
	}
	return nil, 0
}

func (r *runner) sortedPieces() []*partial {
	out := make([]*partial, 0, len(r.pieces))
	for _, p := range r.pieces {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].index < out[j].index })
	return out
}

func (r *runner) newPiece(p *peer) *partial {
	var held int64
	for _, part := range r.pieces {
		held += int64(len(part.buf))
	}
	if held+r.meta.PieceLength > memoryBudget || len(r.pieces) >= 64 {
		return nil
	}
	n := r.meta.NumPieces()
	r.s.mu.Lock()
	sequential := r.t.sequential
	r.s.mu.Unlock()
	best, bestAvail := -1, 1<<30
	start := 0
	if !sequential && n > 0 {
		start = rand.IntN(n)
	}
	for k := 0; k < n; k++ {
		i := (start + k) % n
		if r.have.has(i) || !p.gives(i) || r.pieces[i] != nil || r.verifying[i] {
			continue
		}
		if sequential || slices.Contains(p.f.suggested, i) {
			best = i
			break
		}
		if r.avail[i] < bestAvail {
			best, bestAvail = i, r.avail[i]
		}
	}
	if best < 0 {
		return nil
	}
	size := r.meta.PieceSize(best)
	blocks := int((size + blockSize - 1) / blockSize)
	part := &partial{index: best, buf: make([]byte, size), got: make([]bool, blocks), asked: make([]int8, blocks), left: blocks, peers: map[*peer]bool{}}
	r.pieces[best] = part
	return part
}

// block stores a block received from p.
func (r *runner) block(p *peer, b []byte) {
	if len(b) < 8 || r.meta == nil {
		r.drop(p)
		return
	}
	i, begin, data := int(binary.BigEndian.Uint32(b)), int(binary.BigEndian.Uint32(b[4:])), b[8:]
	k := blockKey{i, begin}
	if p.fast && p.answered(k) {
		p.f.refusals = 0
	}
	if _, ok := p.pending[k]; ok {
		delete(p.pending, k)
		if part := r.pieces[i]; part != nil {
			part.asked[begin/blockSize]--
		}
	}
	part := r.pieces[i]
	if part == nil || begin%blockSize != 0 || begin/blockSize >= len(part.got) || len(data) != r.blockLen(i, begin/blockSize) {
		return // late, or not asked
	}
	bi := begin / blockSize
	n := len(data)
	p.down.add(n)
	r.down.add(n)
	r.downloaded += int64(n)
	r.total.Add(int64(n))
	r.lastData, p.lastBlock, p.snubbed = time.Now(), time.Now(), false
	if part.got[bi] {
		r.fill(p)
		return
	}
	copy(part.buf[begin:], data)
	part.got[bi] = true
	part.left--
	part.peers[p] = true
	for q := range r.peers {
		if _, ok := q.pending[k]; ok && q != p {
			delete(q.pending, k)
			part.asked[bi]--
			q.write(frame(msgCancel, u32(uint32(i), uint32(begin), uint32(n))))
		}
	}
	if part.left == 0 {
		delete(r.pieces, i)
		r.verifying[i] = true
		select {
		case r.writes <- part:
		case <-r.ctx.Done():
			return
		}
	}
	r.fill(p)
}

// writer checks the pieces and writes them, one after the other: the only
// goroutine that writes the files of the torrent.
func (r *runner) writer() {
	defer close(r.written)
	for part := range r.writes {
		if r.ctx.Err() != nil {
			return
		}
		res := pieceResult{part: part, ok: sha1.Sum(part.buf) == r.meta.Pieces[part.index]}
		if res.ok {
			res.err = r.storage().WriteAt(part.buf, int64(part.index)*r.meta.PieceLength)
		}
		select {
		case r.results <- res:
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *runner) pieceDone(res pieceResult) {
	i := res.part.index
	delete(r.verifying, i)
	if res.err != nil {
		r.fail(res.err)
		return
	}
	if !res.ok {
		for p := range res.part.peers {
			if c := r.known[p.addr]; c != nil {
				c.bad++
				if c.bad >= 3 {
					c.banned = true
					r.drop(p)
				}
			}
		}
		return
	}
	r.have.set(i)
	r.haveN++
	r.left.Add(-r.meta.PieceSize(i))
	r.s.mu.Lock()
	if len(r.t.have) == len(r.have) {
		r.t.have.set(i)
	}
	r.s.dirty = true
	r.s.mu.Unlock()
	have := frame(msgHave, u32(uint32(i)))
	for p := range r.peers {
		p.write(have)
		if p.amInterested && !r.interesting(p) {
			r.interested(p, false)
		}
	}
	if r.haveN == r.meta.NumPieces() {
		r.complete()
	}
}

// complete switches the torrent to seeding and lets the next download start.
func (r *runner) complete() {
	if err := r.storage().finish(); err != nil {
		r.fail(err)
		return
	}
	r.seed = true
	for p := range r.peers {
		r.release(p)
		r.interested(p, false)
		r.dropIfBothSeeds(p)
	}
	r.s.mu.Lock()
	r.t.done = true
	r.t.completedAt = time.Now()
	r.t.checkedAt = time.Now()
	r.s.dirty = true
	r.s.mu.Unlock()
	r.flush()
	r.s.logf("[bt] %s: downloaded", r.name())
	for _, k := range r.kicks {
		select {
		case k <- "completed":
		default:
		}
	}
	r.publish()
	r.s.wakeUp()
}
