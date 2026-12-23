package bt

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"maps"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/proxy"
	"cinearr/internal/torrent"
)

// event is what the peers and the dialers tell the loop of a torrent.
type event struct {
	p   *peer
	m   message
	err error
	// a new connection (dialled or incoming), or a dial that failed
	conn     net.Conn
	addr     string
	id       [20]byte
	ext      bool
	incoming bool
	dialed   bool
}

type pieceResult struct {
	part *partial
	ok   bool
	err  error
}

type trackerResult struct {
	url string
	res announceResult
	err error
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

// candidate is an address of a peer of the swarm.
type candidate struct {
	lastTry   time.Time
	fails     int
	connected bool
	banned    bool
	bad       int
}

type trackerInfo struct {
	answered          bool
	seeders, leechers int
	err               string
}

// Limits of the loop.
const (
	maxDialing     = 8
	maxPending     = 48        // requests in flight per peer
	memoryBudget   = 256 << 20 // pieces held in memory
	requestTimeout = 60 * time.Second
	maxMetadata    = 10 << 20
	maxKnown       = 2000
)

// runner is the loop of an active torrent: downloading (one at a time),
// fetching the metadata of a magnet link, or seeding. It owns the state of
// its peers and pieces; the session only reads the snapshot it publishes.
type runner struct {
	s      *Session
	t      *Torrent
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	meta     *Meta
	st       atomic.Pointer[storage]
	seed     bool
	check    bool // verifying the files
	seedOnly bool // never asks a piece (cross-seed)

	events  chan event
	results chan pieceResult
	writes  chan *partial
	tracked chan trackerResult
	kicks   []chan string

	have      bitfield
	haveN     int
	avail     []int
	pieces    map[int]*partial
	verifying map[int]bool
	peers     map[*peer]bool
	known     map[string]*candidate
	dialing   int
	trackers  map[string]*trackerInfo

	metaParts [][]byte
	metaGot   int
	metaSize  int
	metaFails int
	badSizes  map[int]bool

	downloaded int64 // payload received, not yet counted in the torrent
	flushedUp  int64 // payload sent, already counted
	left       atomic.Int64
	total      atomic.Int64 // payload received in this run (trackers)
	sentTotal  atomic.Int64 // payload sent in this run (writers of the peers)
	down, up   rate
	lastData   time.Time
	started    time.Time
	lastChoke  time.Time
	lastOpt    time.Time
	lastSeedAt time.Time
}

// newRunner is called with the session lock held.
func newRunner(s *Session, t *Torrent) *runner {
	ctx, cancel := context.WithCancel(context.Background())
	return &runner{s: s, t: t, seedOnly: t.seedOnly, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		events: make(chan event, 256), results: make(chan pieceResult, 16), writes: make(chan *partial, 8),
		tracked: make(chan trackerResult, 16), pieces: map[int]*partial{}, verifying: map[int]bool{},
		peers: map[*peer]bool{}, known: map[string]*candidate{}, trackers: map[string]*trackerInfo{},
		started: time.Now(), lastSeedAt: time.Now()}
}

func (r *runner) storage() *storage { return r.st.Load() }

func (r *runner) name() string {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.t.name
}

// run is the loop.
func (r *runner) run() {
	defer r.stop()
	r.s.mu.Lock()
	meta, trackers := r.t.meta, append([]string(nil), r.t.trackers...)
	r.s.mu.Unlock()
	if meta != nil {
		if err := r.init(meta); err != nil {
			r.fail(err)
			return
		}
		trackers = mergeTrackers(meta.Trackers, trackers)
	}
	if len(trackers) == 0 {
		r.fail(errNoTracker)
		return
	}
	go r.writer()
	for _, u := range trackers {
		k := make(chan string, 1)
		r.kicks = append(r.kicks, k)
		r.trackers[u] = &trackerInfo{}
		go r.trackerLoop(u, k)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	r.publish()
	for {
		select {
		case <-r.ctx.Done():
			return
		case ev := <-r.events:
			r.handle(ev)
		case res := <-r.results:
			r.pieceDone(res)
		case tr := <-r.tracked:
			r.trackerDone(tr)
		case <-tick.C:
			r.tick()
		}
	}
}

var errNoTracker error = userError("no tracker: this torrent needs the DHT, which the integrated client does not support yet")

var errFilesChanged error = userError("the files changed since this torrent was added: it no longer seeds")

func mergeTrackers(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, u := range b {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// init prepares the files and the pieces already there.
func (r *runner) init(m *Meta) error {
	r.meta = m
	n := m.NumPieces()
	r.s.mu.Lock()
	dir, saved, checked, done := r.t.savePath, append(bitfield(nil), r.t.have...), r.t.checkedAt, r.t.done
	r.s.mu.Unlock()
	st := newStorage(dir, m)
	r.st.Store(st)
	if done && filesChanged(st, checked) && !allFiles(st) {
		// moved or deleted since (by the import, or by hand): nothing left to
		// seed, and a finished torrent is never downloaded again by itself
		r.s.mu.Lock()
		r.t.seedingDone = true
		r.s.dirty = true
		r.s.mu.Unlock()
		r.s.logf("[bt] %s: files no longer there, seeding stopped", r.name())
		r.cancel()
		return nil
	}
	r.have = newBitfield(n)
	r.avail = make([]int, n)
	if len(saved) == len(r.have) && !filesChanged(st, checked) {
		copy(r.have, saved)
	} else if anyFile(st) {
		r.check = true
		r.publish()
		buf := make([]byte, m.PieceLength)
		for i := 0; i < n; i++ {
			if r.ctx.Err() != nil {
				return nil
			}
			if st.verify(i, buf) {
				r.have.set(i)
			}
		}
		r.check = false
	}
	r.haveN = r.have.count(n)
	var left int64
	for i := 0; i < n; i++ {
		if !r.have.has(i) {
			left += m.PieceSize(i)
		}
	}
	r.left.Store(left)
	r.seed = r.haveN == n
	if r.seedOnly && !r.seed {
		// a cross-seed whose files changed is never completed from the
		// peers: it stops, and Cinearr removes it (without its data)
		r.s.mu.Lock()
		r.t.have = append(bitfield(nil), r.have...)
		r.t.done, r.t.err = false, errFilesChanged.Error()
		r.s.dirty = true
		r.s.mu.Unlock()
		r.s.logf("[bt] %s: files changed, seed-only torrent stopped", r.name())
		r.cancel()
		return nil
	}
	r.s.mu.Lock()
	r.t.have = append(bitfield(nil), r.have...)
	r.t.checkedAt = time.Now()
	r.t.done = r.seed
	r.s.mu.Unlock()
	if r.seed {
		_ = st.finish()
	}
	return nil
}

// filesChanged reports files of the torrent changed since the last check
// (by hand, or by another program): their pieces are checked again.
func filesChanged(st *storage, since time.Time) bool {
	if since.IsZero() {
		return true
	}
	for i, f := range st.meta.Files {
		if p, err := st.path(i); err == nil && !f.Pad {
			fi, err := os.Stat(p)
			if err != nil || fi.ModTime().After(since.Add(2*time.Second)) {
				return true
			}
		}
	}
	return false
}

func allFiles(st *storage) bool {
	for i, f := range st.meta.Files {
		if p, err := st.path(i); err == nil && !f.Pad {
			if _, err := os.Stat(p); err != nil {
				return false
			}
		}
	}
	return true
}

func anyFile(st *storage) bool {
	for i, f := range st.meta.Files {
		if p, err := st.path(i); err == nil && !f.Pad {
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
	}
	return false
}

// stop closes everything when the loop ends.
func (r *runner) stop() {
	r.cancel()
	for p := range r.peers {
		p.close()
	}
	close(r.writes)
	if st := r.storage(); st != nil {
		st.Close()
	}
	r.flush()
	r.s.runnerDone(r)
	close(r.done)
}

// fail stops the torrent with an error the user sees.
func (r *runner) fail(err error) {
	r.s.mu.Lock()
	r.t.err = err.Error()
	r.s.mu.Unlock()
	r.s.logf("[bt] %s: %v", r.name(), err)
	r.cancel()
}

// ---------------------------------------------------------------------------
// Events

func (r *runner) handle(ev event) {
	switch {
	case ev.dialed && ev.conn == nil:
		r.dialing--
		if c := r.known[ev.addr]; c != nil {
			c.fails++
		}
	case ev.conn != nil:
		if ev.dialed {
			r.dialing--
		}
		r.connected(ev)
	case ev.err != nil:
		r.drop(ev.p)
	case ev.p != nil && r.peers[ev.p]:
		r.message(ev.p, ev.m)
	}
}

func (r *runner) connected(ev event) {
	if ev.id == r.s.peerID || len(r.peers) >= r.maxPeers()+5 {
		ev.conn.Close()
		return
	}
	for p := range r.peers {
		if p.id == ev.id {
			// the same client again: its old connection is the one that is
			// likely dead (it stopped, then came back)
			r.drop(p)
		}
	}
	if c := r.known[ev.addr]; c != nil {
		if c.banned {
			ev.conn.Close()
			return
		}
		c.connected, c.fails = true, 0
	}
	p := newPeer(r, ev.conn, ev.addr, ev.id, ev.ext, ev.incoming)
	r.peers[p] = true
	p.start(r.ctx, r.events)
	if p.ext {
		hs := map[string]any{"m": map[string]any{"ut_metadata": 1}, "v": "Cinearr", "reqq": 250}
		if r.meta != nil {
			hs["metadata_size"] = len(r.meta.Info)
		}
		p.write(frame(msgExtended, []byte{0}, torrent.Encode(hs)))
	}
	if r.meta != nil && r.haveN > 0 {
		p.write(frame(msgBitfield, r.have))
	}
}

// drop forgets a peer and its requests.
func (r *runner) drop(p *peer) {
	if !r.peers[p] {
		return
	}
	p.close()
	delete(r.peers, p)
	r.release(p)
	if p.have != nil {
		for i := range r.avail {
			if p.have.has(i) {
				r.avail[i]--
			}
		}
	}
	if c := r.known[p.addr]; c != nil {
		c.connected = false
		c.lastTry = time.Now()
	}
}

// release gives back the blocks asked to p.
func (r *runner) release(p *peer) {
	for k := range p.pending {
		if part := r.pieces[k.piece]; part != nil {
			part.asked[k.begin/blockSize]--
		}
	}
	clear(p.pending)
}

func (r *runner) message(p *peer, m message) {
	switch m.id {
	case msgChoke:
		p.peerChoking = true
		r.release(p)
	case msgUnchoke:
		p.peerChoking = false
		r.fill(p)
	case msgInterested:
		p.peerInterested = true
		if p.choking.Load() && r.unchoked() < 4 {
			r.unchoke(p)
		}
	case msgNotInterested:
		p.peerInterested = false
	case msgHave:
		if len(m.payload) != 4 {
			r.drop(p)
			return
		}
		i := int(binary.BigEndian.Uint32(m.payload))
		if r.meta == nil {
			if i < 1<<20 {
				for len(p.rawBitfield) <= i/8 {
					p.rawBitfield = append(p.rawBitfield, 0)
				}
				bitfield(p.rawBitfield).set(i)
			}
			return
		}
		if i >= r.meta.NumPieces() {
			r.drop(p)
			return
		}
		if !p.have.has(i) {
			p.have.set(i)
			p.haveN++
			r.avail[i]++
			if !r.have.has(i) && !p.amInterested && !r.seed {
				r.interested(p, true)
			}
			r.fill(p)
		}
		r.dropIfBothSeeds(p)
	case msgBitfield:
		if r.meta == nil {
			p.rawBitfield = append([]byte(nil), m.payload...)
			return
		}
		r.setBitfield(p, m.payload)
	case msgRequest:
		if len(m.payload) != 12 || r.meta == nil {
			return
		}
		i, begin, length := int(binary.BigEndian.Uint32(m.payload)), int(binary.BigEndian.Uint32(m.payload[4:])), int(binary.BigEndian.Uint32(m.payload[8:]))
		if p.choking.Load() || !r.have.has(i) || length <= 0 || length > 128<<10 || int64(begin+length) > r.meta.PieceSize(i) {
			return
		}
		select {
		case p.serve <- blockReq{i, begin, length}:
		default:
		}
	case msgPiece:
		r.block(p, m.payload)
	case msgExtended:
		r.extended(p, m.payload)
	}
}

func (r *runner) setBitfield(p *peer, b []byte) {
	n := r.meta.NumPieces()
	if len(b) != (n+7)/8 {
		r.drop(p)
		return
	}
	if p.have != nil {
		for i := 0; i < n; i++ {
			if p.have.has(i) {
				r.avail[i]--
			}
		}
	}
	p.have = append(bitfield(nil), b...)
	for i := n; i < len(b)*8; i++ {
		p.have.unset(i)
	}
	p.haveN = 0
	for i := 0; i < n; i++ {
		if p.have.has(i) {
			p.haveN++
			r.avail[i]++
		}
	}
	r.interested(p, r.interesting(p))
	r.dropIfBothSeeds(p)
}

// dropIfBothSeeds closes a connection between two seeds: nothing to swap.
func (r *runner) dropIfBothSeeds(p *peer) {
	if r.seed && r.meta != nil && p.haveN == r.meta.NumPieces() {
		r.drop(p)
	}
}

func (r *runner) interesting(p *peer) bool {
	if r.meta == nil || r.seed || r.seedOnly || p.have == nil {
		return false
	}
	for j := range p.have {
		if p.have[j]&^r.have[j] != 0 {
			return true
		}
	}
	return false
}

func (r *runner) interested(p *peer, yes bool) {
	if p.amInterested == yes {
		return
	}
	p.amInterested = yes
	if yes {
		p.write(frame(msgInterested))
	} else {
		p.write(frame(msgNotInterested))
	}
}

// ---------------------------------------------------------------------------
// Downloading

// blockLen is the length of block b of piece i.
func (r *runner) blockLen(i, b int) int {
	return int(min(int64(blockSize), r.meta.PieceSize(i)-int64(b)*blockSize))
}

// fill asks p for blocks, up to the number of requests in flight.
func (r *runner) fill(p *peer) {
	if r.meta == nil || r.seed || r.seedOnly || r.check || p.peerChoking || !p.amInterested || p.snubbed {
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
		part.asked[b]++
		p.write(frame(msgRequest, u32(uint32(part.index), uint32(k.begin), uint32(r.blockLen(part.index, b)))))
	}
}

// nextBlock picks the next block to ask p: in a piece already started,
// else in a new piece (the rarest, or the next one in order when
// sequential), else, at the very end, a block already asked to another.
func (r *runner) nextBlock(p *peer) (*partial, int) {
	for _, part := range r.sortedPieces() {
		if !p.have.has(part.index) {
			continue
		}
		for b := range part.got {
			if !part.got[b] && part.asked[b] == 0 {
				return part, b
			}
		}
	}
	if part := r.newPiece(p); part != nil {
		return part, 0
	}
	for _, part := range r.sortedPieces() {
		if !p.have.has(part.index) {
			continue
		}
		for b := range part.got {
			if !part.got[b] && part.asked[b] < 2 {
				if _, mine := p.pending[blockKey{part.index, b * blockSize}]; !mine {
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
		if r.have.has(i) || !p.have.has(i) || r.pieces[i] != nil || r.verifying[i] {
			continue
		}
		if sequential {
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
	for part := range r.writes {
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

// ---------------------------------------------------------------------------
// Metadata of magnet links (BEP 9)

func (r *runner) extended(p *peer, b []byte) {
	if len(b) < 1 {
		return
	}
	switch b[0] {
	case 0:
		v, err := torrent.Decode(b[1:])
		d, ok := v.(map[string]any)
		if err != nil || !ok {
			return
		}
		if m, ok := d["m"].(map[string]any); ok {
			if id, ok := m["ut_metadata"].(int64); ok && id > 0 && id < 256 {
				p.utMetadata = int(id)
			}
		}
		if size, ok := d["metadata_size"].(int64); ok && size > 0 && size <= maxMetadata {
			p.metaSize = int(size)
		}
		r.askMetadata()
	case 1: // ut_metadata, as we numbered it
		v, n, err := torrent.DecodePrefix(b[1:])
		d, ok := v.(map[string]any)
		if err != nil || !ok {
			return
		}
		kind, _ := d["msg_type"].(int64)
		piece, _ := d["piece"].(int64)
		data := b[1+n:]
		switch kind {
		case 0:
			r.sendMetadata(p, int(piece))
		case 1:
			p.metaAsked = time.Time{}
			r.metadataPiece(int(piece), data)
		case 2:
			p.metaAsked = time.Time{}
			p.utMetadata = 0
		}
	}
}

func (r *runner) sendMetadata(p *peer, piece int) {
	if p.utMetadata == 0 {
		return
	}
	id := byte(p.utMetadata)
	if r.meta == nil || piece < 0 || piece*blockSize >= len(r.meta.Info) {
		p.write(frame(msgExtended, []byte{id}, torrent.Encode(map[string]any{"msg_type": 2, "piece": piece})))
		return
	}
	data := r.meta.Info[piece*blockSize : min(len(r.meta.Info), (piece+1)*blockSize)]
	p.write(frame(msgExtended, []byte{id}, torrent.Encode(map[string]any{"msg_type": 1, "piece": piece, "total_size": len(r.meta.Info)}), data))
}

// askMetadata asks the peers that have it for the missing parts of the
// metadata, one part per peer at a time.
func (r *runner) askMetadata() {
	if r.meta != nil {
		return
	}
	if r.metaSize == 0 {
		// the size most peers give (a wrong one has been dropped)
		votes := map[int]int{}
		for p := range r.peers {
			if p.utMetadata != 0 && p.metaSize > 0 && !r.badSizes[p.metaSize] {
				votes[p.metaSize]++
			}
		}
		for size, n := range votes {
			if n > votes[r.metaSize] {
				r.metaSize = size
			}
		}
		if r.metaSize == 0 {
			return
		}
		r.metaParts = make([][]byte, (r.metaSize+blockSize-1)/blockSize)
		r.metaGot = 0
	}
	next := 0
	for p := range r.peers {
		if p.utMetadata == 0 || p.metaSize != r.metaSize || time.Since(p.metaAsked) < 30*time.Second {
			continue
		}
		for next < len(r.metaParts) && r.metaParts[next] != nil {
			next++
		}
		if next >= len(r.metaParts) {
			return
		}
		p.metaAsked = time.Now()
		p.write(frame(msgExtended, []byte{byte(p.utMetadata)}, torrent.Encode(map[string]any{"msg_type": 0, "piece": next})))
		next++
	}
}

func (r *runner) metadataPiece(i int, data []byte) {
	if r.meta != nil || i < 0 || i >= len(r.metaParts) || r.metaParts[i] != nil {
		return
	}
	want := min(blockSize, r.metaSize-i*blockSize)
	if len(data) != want {
		return
	}
	r.metaParts[i] = append([]byte(nil), data...)
	r.metaGot++
	if r.metaGot < len(r.metaParts) {
		r.askMetadata()
		return
	}
	var info []byte
	for _, part := range r.metaParts {
		info = append(info, part...)
	}
	m, err := ParseInfo(info, r.t.hash)
	if err != nil {
		// a peer sent wrong data, or gave a wrong size: ask everything again
		// (another size, if the peers disagree)
		if r.badSizes == nil {
			r.badSizes = map[int]bool{}
		}
		if r.metaFails++; r.metaFails%2 == 0 {
			r.badSizes[r.metaSize] = true
		}
		r.metaSize, r.metaParts, r.metaGot = 0, nil, 0
		r.s.logf("[bt] %s: metadata refused: %v", r.name(), err)
		return
	}
	r.s.mu.Lock()
	m.Trackers = mergeTrackers(m.Trackers, r.t.trackers)
	r.t.meta, r.t.name = m, m.Name
	r.s.dirty = true
	r.s.mu.Unlock()
	if err := os.WriteFile(filepath.Join(r.s.dir, m.HexHash()+".torrent"), m.TorrentFile(), 0o644); err != nil {
		r.s.logf("[bt] metadata not saved: %v", err)
	}
	r.s.logf("[bt] %s: metadata received", m.Name)
	if err := r.init(m); err != nil {
		r.fail(err)
		return
	}
	for p := range r.peers {
		if p.rawBitfield != nil {
			raw := p.rawBitfield
			if want := (m.NumPieces() + 7) / 8; len(raw) < want {
				raw = append(raw, make([]byte, want-len(raw))...)
			} else {
				raw = raw[:want]
			}
			r.setBitfield(p, raw)
		} else {
			p.have = newBitfield(m.NumPieces())
		}
		if r.peers[p] && r.haveN > 0 {
			p.write(frame(msgBitfield, r.have))
		}
	}
	r.publish()
}

// ---------------------------------------------------------------------------
// Every second

func (r *runner) tick() {
	now := time.Now()
	for p := range r.peers {
		p.down.tick()
		p.up.total = p.sent.Load()
		p.up.tick()
		for k, at := range p.pending {
			if now.Sub(at) > requestTimeout {
				delete(p.pending, k)
				if part := r.pieces[k.piece]; part != nil {
					part.asked[k.begin/blockSize]--
				}
				p.snubbed = true
			}
		}
		if !p.peerChoking && len(p.pending) > 0 && now.Sub(p.lastBlock) > requestTimeout {
			p.snubbed = true
			r.release(p)
		}
	}
	r.down.tick()
	r.up.total = r.sentTotal.Load()
	r.up.tick()
	r.connect()
	if now.Sub(r.lastChoke) >= 10*time.Second {
		r.rechoke()
	}
	r.askMetadata()
	for p := range r.peers {
		r.fill(p)
	}
	if r.seed {
		r.seedLimits()
	}
	r.flush()
	r.publish()
}

// connect calls new peers, a few at a time.
func (r *runner) connect() {
	limit := r.maxPeers()
	if len(r.peers)+r.dialing >= limit {
		return
	}
	r.s.mu.Lock()
	px := r.s.cfg.Proxy
	r.s.mu.Unlock()
	now := time.Now()
	for addr, c := range r.known {
		if r.dialing >= maxDialing || len(r.peers)+r.dialing >= limit {
			return
		}
		if c.connected || c.banned || now.Sub(c.lastTry) < backoff(c.fails) {
			continue
		}
		c.lastTry = now
		r.dialing++
		go r.dial(px, addr)
	}
}

func backoff(fails int) time.Duration {
	if fails == 0 {
		return 0
	}
	return min(time.Duration(1<<min(fails, 5))*time.Minute, 30*time.Minute)
}

func (r *runner) dial(px proxy.Settings, addr string) {
	ctx, cancel := context.WithTimeout(r.ctx, 15*time.Second)
	defer cancel()
	ev := event{addr: addr, dialed: true}
	c, err := proxy.Dial(ctx, px, addr)
	if err == nil {
		hash := r.t.hash
		ev.id, ev.ext, err = handshake(c, &hash, r.s.peerID, nil)
		if err != nil {
			c.Close()
		} else {
			ev.conn = c
		}
	}
	select {
	case r.events <- ev:
	case <-r.ctx.Done():
		if ev.conn != nil {
			ev.conn.Close()
		}
	}
}

func (r *runner) maxPeers() int {
	r.s.mu.Lock()
	n := r.s.cfg.MaxPeers
	r.s.mu.Unlock()
	if n <= 0 {
		n = 50
	}
	if r.seed {
		n = min(n, 20)
	}
	return n
}

func (r *runner) unchoked() int {
	n := 0
	for p := range r.peers {
		if !p.choking.Load() {
			n++
		}
	}
	return n
}

func (r *runner) unchoke(p *peer) {
	if p.choking.Swap(false) {
		p.write(frame(msgUnchoke))
	}
}

func (r *runner) choke(p *peer) {
	if !p.choking.Swap(true) {
		p.write(frame(msgChoke))
	}
}

// rechoke lets the 3 best interested peers download from us (those that
// give us the most, or that take the most when seeding), plus one chosen
// at random every 30 seconds.
func (r *runner) rechoke() {
	r.lastChoke = time.Now()
	var list []*peer
	for p := range r.peers {
		if p.peerInterested {
			list = append(list, p)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if r.seed {
			return list[i].up.perSec > list[j].up.perSec
		}
		return list[i].down.perSec > list[j].down.perSec
	})
	keep := map[*peer]bool{}
	for i, p := range list {
		if i < 3 {
			keep[p] = true
		}
	}
	if time.Since(r.lastOpt) >= 30*time.Second && len(list) > 3 {
		r.lastOpt = time.Now()
		for p := range r.peers {
			p.optimistic = false
		}
		list[3+rand.IntN(len(list)-3)].optimistic = true
	}
	for p := range r.peers {
		if keep[p] || p.optimistic && p.peerInterested {
			r.unchoke(p)
		} else {
			r.choke(p)
		}
	}
}

// seedLimits stops seeding at the ratio or the time of the settings.
func (r *runner) seedLimits() {
	now := time.Now()
	r.s.mu.Lock()
	r.t.seedSeconds += int64(now.Sub(r.lastSeedAt).Seconds())
	r.lastSeedAt = now
	ratio, limit := r.s.cfg.RatioLimit, r.s.cfg.SeedTime
	done := !r.t.manualSeed && (r.t.meta != nil && r.t.meta.Length > 0 && ratio >= 0 && float64(r.t.uploaded)/float64(r.t.meta.Length) >= ratio ||
		limit > 0 && time.Duration(r.t.seedSeconds)*time.Second >= limit)
	if done {
		r.t.seedingDone = true
		r.s.dirty = true
	}
	r.s.mu.Unlock()
	if done {
		r.s.logf("[bt] %s: seeding done", r.name())
		r.cancel()
		r.s.wakeUp()
	}
}

// flush counts the transfers in the torrent.
func (r *runner) flush() {
	up := r.sentTotal.Load() - r.flushedUp
	r.flushedUp += up
	r.s.mu.Lock()
	r.t.uploaded += up
	r.t.downloaded += r.downloaded
	if up > 0 || r.downloaded > 0 {
		r.s.dirty = true
	}
	r.s.mu.Unlock()
	r.downloaded = 0
}

// publish writes the state the session shows.
func (r *runner) publish() {
	st := Stats{Peers: len(r.peers), DownRate: int64(r.down.perSec), UpRate: int64(r.up.perSec)}
	for p := range r.peers {
		if r.meta != nil && p.haveN == r.meta.NumPieces() {
			st.Seeds++
		}
	}
	for _, u := range slices.Sorted(maps.Keys(r.trackers)) {
		t := r.trackers[u]
		st.Trackers = append(st.Trackers, TrackerStatus{URL: u, Answered: t.answered, Seeds: t.seeders, Peers: t.leechers, Error: t.err})
		st.SwarmSeeds = max(st.SwarmSeeds, t.seeders)
		st.SwarmPeers = max(st.SwarmPeers, t.leechers)
		if t.err != "" && st.TrackerError == "" {
			st.TrackerError = t.err
		}
	}
	switch {
	case r.check:
		st.State = StateChecking
	case r.meta == nil:
		st.State = StateMetadata
		st.StalledFor = time.Since(r.started)
	case r.seed:
		st.State = StateSeeding
	case time.Since(r.lastActive()) > time.Minute:
		st.State = StateStalled
		st.StalledFor = time.Since(r.lastActive())
	default:
		st.State = StateDownloading
	}
	if r.meta != nil {
		st.HavePieces = r.haveN
		if st.DownRate > 0 {
			st.ETA = r.left.Load() / st.DownRate
		} else {
			st.ETA = -1
		}
	}
	r.s.mu.Lock()
	r.t.stats = st
	r.s.mu.Unlock()
}

// lastActive is when the download last received data (or started).
func (r *runner) lastActive() time.Time {
	if r.lastData.After(r.started) {
		return r.lastData
	}
	return r.started
}

// ---------------------------------------------------------------------------
// Trackers

func (r *runner) trackerLoop(url string, kick chan string) {
	event, wait, fails, ok := "started", time.Duration(0), 0, false
	for {
		select {
		case <-r.ctx.Done():
			if ok {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, _ = announce(ctx, r.proxy(), url, r.announceRequest("stopped"))
				cancel()
			}
			return
		case e := <-kick:
			event = e
		case <-time.After(wait):
		}
		res, err := announce(r.ctx, r.proxy(), url, r.announceRequest(event))
		if r.ctx.Err() != nil {
			continue
		}
		select {
		case r.tracked <- trackerResult{url: url, res: res, err: err}:
		case <-r.ctx.Done():
			continue
		}
		if err != nil {
			fails++
			wait = min(time.Duration(1<<min(fails, 5))*time.Minute, 30*time.Minute)
			if errors.Is(err, errUDPProxy) {
				wait = 24 * time.Hour
			}
			continue
		}
		ok, fails, event = true, 0, ""
		wait = min(max(res.interval, 2*time.Minute), 30*time.Minute)
	}
}

func (r *runner) proxy() proxy.Settings {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.cfg.Proxy
}

func (r *runner) announceRequest(event string) announceRequest {
	r.s.mu.Lock()
	port := r.s.port
	r.s.mu.Unlock()
	left := r.left.Load()
	if r.meta == nil {
		left = 1 << 30
	}
	return announceRequest{hash: r.t.hash, peerID: r.s.peerID, port: port, uploaded: r.sentTotal.Load(),
		downloaded: r.total.Load(), left: left, event: event, numWant: 80}
}

func (r *runner) trackerDone(tr trackerResult) {
	info := r.trackers[tr.url]
	if info == nil {
		return
	}
	if tr.err != nil {
		// an HTTP error holds the address of the tracker, with its passkey
		info.err = diag.RedactLinks(tr.err.Error())
		return
	}
	info.answered, info.err, info.seeders, info.leechers = true, "", tr.res.seeders, tr.res.leechers
	for _, a := range tr.res.peers {
		if _, ok := r.known[a]; !ok && len(r.known) < maxKnown {
			r.known[a] = &candidate{}
		}
	}
	r.connect()
}
