package bt

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"net"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/bt/utp"
	"cinearr/internal/torrent"
)

// event is what the peers and the dialers tell the loop of a torrent.
type event struct {
	p   *peer
	m   message
	err error
	// a new connection (dialled or incoming), or a dial that failed
	conn net.Conn
	addr string
	hello
	incoming bool
	dialed   bool
	utp      bool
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
	written chan struct{} // closed when the writer has stopped
	tracked chan trackerResult
	found   chan foundPeers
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

	// search in the DHT (udp.go)
	dhtCtx     context.Context
	stopDHT    context.CancelFunc
	searching  bool
	searches   int
	nextSearch time.Time
	dhtAsked   bool
	dhtPeers   int
	pexKnown   int // addresses that only came from other peers (pex.go)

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
	dhtCtx, stopDHT := context.WithCancel(ctx)
	return &runner{s: s, t: t, seedOnly: t.seedOnly, dhtCtx: dhtCtx, stopDHT: stopDHT, found: make(chan foundPeers, 16), ctx: ctx, cancel: cancel, done: make(chan struct{}),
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
	defer r.survive()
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
	r.written = make(chan struct{})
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
	moved := r.s.portChange()
	for {
		select {
		case <-r.ctx.Done():
			return
		case ev := <-r.events:
			r.guard(ev)
		case res := <-r.results:
			r.pieceDone(res)
		case tr := <-r.tracked:
			r.trackerDone(tr)
		case f := <-r.found:
			r.dhtFound(f)
		case <-moved:
			moved = r.s.portChange()
			r.nextSearch = time.Time{} // which also tells our port to the DHT
		case <-tick.C:
			r.tick()
		}
	}
}

var errFilesChanged error = userError("the files changed since this torrent was added: it no longer seeds")

// init prepares the files and the pieces already there.
func (r *runner) init(m *Meta) error {
	r.meta = m
	n := m.NumPieces()
	r.have = newBitfield(n)
	r.avail = make([]int, n)
	if !r.place(m) {
		return nil
	}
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
	if r.written != nil {
		<-r.written // nothing is written any more: the files may be removed
	}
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
			c.dialing = false
			c.fails++
			c.utp = !ev.utp // the other transport first next time
			r.unreachable(ev.addr, c)
		}
	case ev.conn != nil:
		if ev.dialed {
			r.dialing--
		}
		r.connected(ev)
	case ev.err != nil:
		if errors.Is(ev.err, errMessage) || errors.Is(ev.err, utp.ErrUnexpected) {
			r.s.oddity("%s: peer dropped, %v", r.name(), ev.err)
		}
		r.drop(ev.p)
	case ev.p != nil && r.peers[ev.p]:
		r.message(ev.p, ev.m)
	}
}

func (r *runner) connected(ev event) {
	c := r.known[ev.addr]
	forgotten := ev.dialed && c == nil // by closeToOthers, since the call
	if c != nil && ev.dialed {
		c.dialing = false
	}
	if ev.id == r.s.peerID || len(r.peers) >= r.maxPeers()+5 || forgotten {
		ev.conn.Close()
		return
	}
	for p := range r.peers {
		if p.id != ev.id {
			continue
		}
		// the same client again. Both called each other at the same time:
		// both keep the call of the smaller id, or each would close the one
		// the other keeps
		if ev.incoming != p.incoming && time.Since(p.added) < 30*time.Second {
			if first := bytes.Compare(r.s.peerID[:], ev.id[:]) < 0; first == ev.incoming {
				ev.conn.Close()
				if c != nil {
					c.fails = max(c.fails, 3) // already connected: not called again soon
				}
				return
			}
		}
		// otherwise its old connection is the one that is likely dead (it
		// stopped, then came back)
		r.drop(p)
	}
	if c != nil {
		if c.banned {
			ev.conn.Close()
			return
		}
		c.connected, c.fails = true, 0
		c.clear, c.utp = !mse.Encrypted(ev.conn), ev.utp
	}
	p := newPeer(r, ev.conn, ev.addr, ev.hello, ev.incoming)
	p.utp = ev.utp
	r.peers[p] = true
	p.start(r.ctx, r.events)
	if r.meta != nil {
		p.have = newBitfield(r.meta.NumPieces()) // a peer without any piece may not say it
	}
	if p.fast {
		r.tellPieces(p) // has to be the first message
	}
	if p.ext {
		m := map[string]any{"ut_metadata": extMetadata}
		if r.open() {
			m["ut_pex"] = extPex
		}
		hs := map[string]any{"m": m, "v": "Cinearr", "reqq": 250}
		if r.s.Port() > 0 {
			hs["p"] = r.s.announced()
		}
		if r.meta != nil {
			hs["metadata_size"] = len(r.meta.Info)
		}
		p.write(frame(msgExtended, []byte{0}, torrent.Encode(hs)))
	}
	if !p.fast {
		r.tellPieces(p)
	}
	if port := r.s.dhtNumber(); ev.dht && port > 0 && r.open() {
		p.write(frame(msgPort, binary.BigEndian.AppendUint16(nil, uint16(port))))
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
	if !r.wellFormed(m) {
		r.faulty(p, m.id)
		return
	}
	switch m.id {
	case msgChoke:
		p.peerChoking = true
		if !p.fast { // else each request is answered
			r.release(p)
		}
	case msgUnchoke:
		p.peerChoking = false
		clear(p.f.refused)
		r.fill(p)
	case msgInterested:
		p.peerInterested = true
		if p.choking.Load() && r.unchoked() < 4 {
			r.unchoke(p)
		}
	case msgNotInterested:
		p.peerInterested = false
	case msgHave:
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
		r.request(p, m.payload)
	case msgPiece:
		r.block(p, m.payload)
	case msgExtended:
		if !r.extended(p, m.payload) {
			r.faulty(p, m.id)
		}
	case msgPort:
		r.peerPort(p, binary.BigEndian.Uint16(m.payload))
	case msgSuggest, msgHaveAll, msgHaveNone, msgReject, msgAllowedFast:
		if !r.fastMessage(p, m) {
			r.faulty(p, m.id)
		}
	}
}

func (r *runner) setBitfield(p *peer, b []byte) {
	n := r.meta.NumPieces()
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
	r.allowFast(p)
	r.fill(p)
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
				if p.peerChoking { // a piece it allowed, and does not give
					p.f.allowed = nil
				} else {
					p.snubbed = true
				}
			}
		}
		if !p.fastTick(now) {
			r.drop(p)
		}
		if !p.peerChoking && len(p.pending) > 0 && now.Sub(p.lastBlock) > requestTimeout {
			p.snubbed = true
			r.release(p)
		}
	}
	r.down.tick()
	r.up.total = r.sentTotal.Load()
	r.up.tick()
	r.searchDHT(now)
	r.connect()
	if now.Sub(r.lastChoke) >= 10*time.Second {
		r.rechoke()
	}
	r.askMetadata()
	r.sendPex(now)
	for p := range r.peers {
		r.fill(p)
	}
	if r.seed {
		r.seedLimits()
	}
	r.flush()
	r.publish()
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
	st := Stats{Peers: len(r.peers), DownRate: int64(r.down.perSec), UpRate: int64(r.up.perSec), DHTAsked: r.dhtAsked, DHTPeers: r.dhtPeers}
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
	if len(r.trackers) == 0 && len(r.peers) == 0 {
		st.TrackerError = r.noSource()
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
