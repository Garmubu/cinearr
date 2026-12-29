package bt

import (
	"context"
	"encoding/binary"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// blockKey names a block: its piece and its offset in the piece.
type blockKey struct {
	piece int
	begin int
}

// peer is a connection to another client. Its reader and writer run in
// their own goroutines; the rest of its state belongs to the loop of the
// torrent (runner).
type peer struct {
	r        *runner
	conn     net.Conn
	addr     string
	id       [20]byte
	incoming bool
	ext      bool // extension protocol (BEP 10)
	fast     bool // Fast Extension (BEP 6)
	utp      bool // connected in µTP

	send      chan []byte   // messages to write
	serve     chan blockReq // blocks asked by the peer, read then sent
	quit      chan struct{}
	closeOnce sync.Once
	choking   atomic.Bool  // we choke the peer: its requests are dropped, or refused
	sent      atomic.Int64 // payload sent to the peer

	// state of the loop
	amInterested, peerChoking, peerInterested bool
	have                                      bitfield
	rawBitfield                               []byte // before the metadata of a magnet link
	haveN                                     int
	pending                                   map[blockKey]time.Time
	utMetadata                                int // id of ut_metadata for the peer (0: none)
	metaSize                                  int
	metaAsked                                 time.Time
	down                                      rate
	up                                        rate
	lastBlock                                 time.Time
	added                                     time.Time
	snubbed                                   bool
	optimistic                                bool
	pex                                       pexState
	f                                         fastState
}

type blockReq struct {
	piece, begin, length int
	allowed              bool // served although the peer is choked
}

func newPeer(r *runner, c net.Conn, addr string, hi hello, incoming bool) *peer {
	p := &peer{r: r, conn: c, addr: addr, id: hi.id, ext: hi.ext, fast: hi.fast, incoming: incoming,
		send: make(chan []byte, 512), serve: make(chan blockReq, 256), quit: make(chan struct{}),
		peerChoking: true, pending: map[blockKey]time.Time{}, added: time.Now(), lastBlock: time.Now()}
	if p.fast {
		p.f.owed, p.f.refused = map[blockKey]int{}, map[blockKey]time.Time{}
	}
	p.choking.Store(true)
	return p
}

// start runs the reader and the writer of the peer.
func (p *peer) start(ctx context.Context, events chan<- event) {
	go p.writeLoop(ctx)
	go p.readLoop(ctx, events)
}

func (p *peer) close() {
	p.closeOnce.Do(func() {
		close(p.quit)
		p.conn.Close()
	})
}

// write queues a message; a peer that does not read its messages is
// dropped.
func (p *peer) write(b []byte) {
	select {
	case p.send <- b:
	case <-p.quit:
	default:
		p.close()
	}
}

func (p *peer) readLoop(ctx context.Context, events chan<- event) {
	var lenBuf [4]byte
	for {
		m, err := p.receive(ctx, &lenBuf)
		select {
		case events <- event{p: p, m: m, err: err}:
		case <-ctx.Done():
			p.close()
			return
		case <-p.quit:
			return
		}
		if err != nil {
			p.close()
			return
		}
	}
}

// receive waits for the next message.
func (p *peer) receive(ctx context.Context, buf *[4]byte) (m message, err error) {
	defer p.survive(&err)
	_ = p.conn.SetReadDeadline(time.Now().Add(3 * time.Minute))
	if m, err = readMessage(p.conn, buf); err == nil && m.id == msgPiece {
		err = p.r.s.down.wait(ctx, len(m.payload))
	}
	return m, err
}

// survive closes the connection of a peer after an unexpected error, instead
// of ending the application.
func (p *peer) survive(err *error) {
	if e := recover(); e != nil {
		*err = recovered(e)
		p.r.s.oddity("peer dropped, %v", *err)
		p.close()
	}
}

func (p *peer) writeLoop(ctx context.Context) {
	var failure error
	defer p.survive(&failure)
	keepAlive := time.NewTicker(90 * time.Second)
	defer keepAlive.Stop()
	write := func(b []byte) bool {
		_ = p.conn.SetWriteDeadline(time.Now().Add(2 * time.Minute))
		if _, err := p.conn.Write(b); err != nil {
			p.close()
			return false
		}
		return true
	}
	for {
		select {
		case <-ctx.Done():
			p.close()
			return
		case <-p.quit:
			return
		case b := <-p.send:
			if !write(b) {
				return
			}
		case req := <-p.serve:
			var buf []byte
			if st := p.r.storage(); st != nil && (req.allowed || !p.choking.Load()) {
				buf = make([]byte, req.length)
				if st.ReadAt(buf, int64(req.piece)*p.r.meta.PieceLength+int64(req.begin)) != nil {
					buf = nil
				}
			}
			if buf == nil {
				if p.fast && (!p.flush(write) || !write(req.rejection())) {
					return
				}
				continue
			}
			if p.r.s.up.wait(ctx, req.length) != nil {
				return
			}
			head := make([]byte, 8)
			binary.BigEndian.PutUint32(head, uint32(req.piece))
			binary.BigEndian.PutUint32(head[4:], uint32(req.begin))
			if !write(frame(msgPiece, head, buf)) {
				return
			}
			p.sent.Add(int64(req.length))
			p.r.sentTotal.Add(int64(req.length))
		case <-keepAlive.C:
			if !write([]byte{0, 0, 0, 0}) {
				return
			}
		}
	}
}

// flush writes the messages that wait: the choke, before the refusals it
// brings.
func (p *peer) flush(write func([]byte) bool) bool {
	for {
		select {
		case b := <-p.send:
			if !write(b) {
				return false
			}
		default:
			return true
		}
	}
}

// rate is a transfer rate, averaged over a few seconds.
type rate struct {
	total  int64
	last   int64
	perSec float64
}

func (r *rate) add(n int) { r.total += int64(n) }

// tick updates the rate, once a second.
func (r *rate) tick() {
	r.perSec = r.perSec*0.7 + float64(r.total-r.last)*0.3
	r.last = r.total
}

// limiter keeps a transfer under a rate (bytes per second, 0: no limit).
type limiter struct {
	mu     sync.Mutex
	rate   int64
	tokens float64
	last   time.Time
}

func (l *limiter) set(rate int64) {
	l.mu.Lock()
	l.rate = rate
	l.mu.Unlock()
}

// wait takes n bytes, waiting for them when the limit is reached.
func (l *limiter) wait(ctx context.Context, n int) error {
	l.mu.Lock()
	if l.rate <= 0 {
		l.mu.Unlock()
		return nil
	}
	now := time.Now()
	if !l.last.IsZero() {
		l.tokens += now.Sub(l.last).Seconds() * float64(l.rate)
	}
	l.last = now
	if max := float64(l.rate); l.tokens > max {
		l.tokens = max
	}
	l.tokens -= float64(n)
	var delay time.Duration
	if l.tokens < 0 {
		delay = time.Duration(-l.tokens / float64(l.rate) * float64(time.Second))
	}
	l.mu.Unlock()
	if delay <= 0 {
		return nil
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
