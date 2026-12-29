package utp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"
)

type state int

const (
	connecting state = iota
	connected
	closing // closed by us: what is left is sent, then the end
	dead
)

const (
	recvMax   = 1 << 20 // received and not read yet
	sendMin   = 1 << 18 // written and not acknowledged yet, at least accepted
	maxAhead  = 1024    // packets kept after a hole
	minWindow = 2 * maxData
	maxWindow = 4 << 20

	minTimeout  = 500 * time.Millisecond
	firstTry    = time.Second // before any answer
	maxTimeouts = 4           // without a word from the other side, then the connection is lost
	synTries    = 3
	// for what is left when we close: without an answer, and in all
	linger    = 5 * time.Second
	lingerAll = 30 * time.Second

	// LEDBAT: the delay our own packets may add to the network, and the
	// growth of the window per round trip while they add less
	targetDelay = 100 * 1000 // microseconds
	maxGrowth   = 3000       // bytes
)

// packet is a packet written: waiting to be sent, or for its
// acknowledgement.
type packet struct {
	kind  byte
	seq   uint16
	data  []byte
	at    time.Time
	tries int
	got   bool // acknowledged out of order
	lost  bool // to send again
}

// Conn is a connection. Everything is guarded by its lock; the socket calls
// tick every 20 ms.
type Conn struct {
	s              *Socket
	addr           netip.AddrPort
	recvID, sendID uint16

	mu    sync.Mutex
	cond  *sync.Cond
	state state
	err   error
	ended time.Time // our Close

	// sending: out holds the packets sent (the first sent ones), then those
	// that wait
	out        []*packet
	sent       int
	queued     int // bytes of out
	inFlight   int // bytes sent and not acknowledged
	lost       int // packets to send again
	seq        uint16
	peerWindow int
	window     float64 // congestion window
	threshold  float64 // of the fast growth
	recover    uint16  // last packet sent at the last loss: one reduction per window
	reduced    bool
	duplicates int
	holes      bool // the other side received packets after a hole
	rtt, rttv  time.Duration
	timeouts   int
	deadline   time.Time // of the first packet not acknowledged
	heard      time.Time // last packet received
	probed     time.Time // last packet sent to a side without room
	first      uint16    // sequence number told when a call is taken
	delays     delays

	// receiving
	ack        uint16 // last packet received in order
	in         [][]byte
	inBytes    int
	ahead      map[uint16][]byte // after a hole; nil data for the end
	aheadBytes int
	eof        bool
	finSeq     *uint16
	ackNow     bool
	unacked    int // packets received since our last acknowledgement
	unackedAt  time.Time
	told       int // window told
	replyDelay uint32

	readLimit, writeLimit limit
}

// limit is a deadline of Read or Write.
type limit struct {
	at    time.Time
	timer *time.Timer
}

func (l *limit) passed() bool { return !l.at.IsZero() && !time.Now().Before(l.at) }

func newConn(s *Socket, addr netip.AddrPort) *Conn {
	c := &Conn{s: s, addr: addr, heard: time.Now(), peerWindow: 1 << 16, window: 4 * maxData, threshold: maxWindow, ahead: map[uint16][]byte{}, told: recvMax}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// ---------------------------------------------------------------------------
// net.Conn

func (c *Conn) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		switch {
		case c.state == closing || c.state == dead && errors.Is(c.err, net.ErrClosed):
			return 0, net.ErrClosed
		case len(b) == 0:
			return 0, nil
		case c.inBytes > 0:
			n := 0
			for n < len(b) && len(c.in) > 0 {
				k := copy(b[n:], c.in[0])
				n += k
				if c.in[0] = c.in[0][k:]; len(c.in[0]) == 0 {
					c.in[0] = nil
					c.in = c.in[1:]
				}
			}
			c.inBytes -= n
			if c.told < recvMax/4 && c.roomLocked() >= recvMax/2 {
				c.sendAckLocked() // the other side was waiting for room
			}
			return n, nil
		case c.eof:
			return 0, io.EOF
		case c.state == dead:
			return 0, c.err
		case c.readLimit.passed():
			return 0, os.ErrDeadlineExceeded
		}
		c.cond.Wait()
	}
}

func (c *Conn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for {
		switch {
		case c.state == closing:
			return n, net.ErrClosed
		case c.state == dead:
			return n, c.err
		case c.writeLimit.passed():
			return n, os.ErrDeadlineExceeded
		case len(b) == 0:
			c.flushLocked(time.Now())
			return n, nil
		}
		if c.queued >= max(sendMin, 2*int(c.window)) {
			c.flushLocked(time.Now())
			c.cond.Wait()
			continue
		}
		// the last packet that waits is filled first
		if c.sent < len(c.out) {
			if p := c.out[len(c.out)-1]; len(p.data) < maxData {
				k := min(len(b), maxData-len(p.data))
				p.data = append(p.data, b[:k]...)
				c.queued += k
				n, b = n+k, b[k:]
				continue
			}
		}
		k := min(len(b), maxData)
		c.queueLocked(&packet{kind: typeData, data: append(make([]byte, 0, maxData), b[:k]...)})
		n, b = n+k, b[k:]
	}
}

// Close ends the connection: what was written is still sent, for a few
// seconds at most.
func (c *Conn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.state {
	case connecting:
		c.dieLocked(net.ErrClosed)
	case connected:
		c.state, c.ended = closing, time.Now()
		c.in, c.inBytes, c.ahead, c.aheadBytes = nil, 0, map[uint16][]byte{}, 0
		c.queueLocked(&packet{kind: typeFin})
		c.flushLocked(time.Now())
		c.cond.Broadcast()
	}
	return nil
}

// LocalAddr implements net.Conn; the port is shared, only the socket knows
// it.
func (c *Conn) LocalAddr() net.Addr { return &net.UDPAddr{} }

// RemoteAddr implements net.Conn.
func (c *Conn) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(c.addr) }

// SetDeadline implements net.Conn.
func (c *Conn) SetDeadline(t time.Time) error {
	c.setLimit(&c.readLimit, t)
	c.setLimit(&c.writeLimit, t)
	return nil
}

// SetReadDeadline implements net.Conn.
func (c *Conn) SetReadDeadline(t time.Time) error { c.setLimit(&c.readLimit, t); return nil }

// SetWriteDeadline implements net.Conn.
func (c *Conn) SetWriteDeadline(t time.Time) error { c.setLimit(&c.writeLimit, t); return nil }

func (c *Conn) setLimit(l *limit, t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	l.at = t
	if d := time.Until(t); !t.IsZero() && d > 0 && c.state != dead {
		l.timer = time.AfterFunc(d, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.cond.Broadcast()
		})
	}
	c.cond.Broadcast()
}

// dieLocked ends the connection for good.
func (c *Conn) dieLocked(err error) {
	if c.state == dead {
		return
	}
	if c.state == closing {
		err = net.ErrClosed
	}
	c.state, c.err = dead, err
	c.out, c.queued, c.sent, c.inFlight, c.lost = nil, 0, 0, 0, 0
	c.ahead, c.aheadBytes = nil, 0
	for _, l := range []*limit{&c.readLimit, &c.writeLimit} {
		if l.timer != nil {
			l.timer.Stop()
		}
	}
	c.s.remove(c)
	c.cond.Broadcast()
}

// ErrUnexpected is the error of a connection whose state went wrong.
var ErrUnexpected = errors.New("unexpected error (µTP)")

// guard runs f on the connection: as a last resort, an unexpected error ends
// it, not the application.
func (c *Conn) guard(f func()) {
	defer func() {
		if e := recover(); e != nil {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.dieLocked(fmt.Errorf("%w: %v", ErrUnexpected, e))
		}
	}()
	f()
}

// ---------------------------------------------------------------------------
// Sending

func (c *Conn) queueLocked(p *packet) {
	p.seq = c.seq
	c.seq++
	c.out = append(c.out, p)
	c.queued += len(p.data)
}

// roomLocked is the window we tell: the room left for what is received.
func (c *Conn) roomLocked() int { return max(0, recvMax-c.inBytes-c.aheadBytes) }

func (c *Conn) headerLocked(kind byte, seq uint16) header {
	c.told = c.roomLocked()
	c.unacked, c.ackNow = 0, false
	return header{kind: kind, id: c.sendID, sentAt: c.s.micros(), delay: c.replyDelay, window: uint32(c.told), seq: seq, ack: c.ack}
}

func (c *Conn) transmitLocked(p *packet, now time.Time) {
	h := c.headerLocked(p.kind, p.seq)
	if p.kind == typeSyn {
		h.id = c.recvID
	}
	if p.tries == 0 {
		c.sent++
	} else if p.lost {
		c.lost--
	}
	c.inFlight += len(p.data)
	p.lost, p.at = false, now
	p.tries++
	if c.deadline.IsZero() {
		c.deadline = now.Add(c.timeoutLocked())
	}
	c.s.write(append(h.append(make([]byte, 0, headerLen+len(p.data))), p.data...), c.addr)
}

func (c *Conn) timeoutLocked() time.Duration {
	d := firstTry
	if c.rtt > 0 {
		d = max(c.rtt+4*c.rttv, minTimeout)
	}
	return d << min(c.timeouts, 5)
}

// flushLocked sends what the windows allow: the packets lost first, then
// those that wait.
func (c *Conn) flushLocked(now time.Time) {
	i := c.sent
	if c.lost > 0 {
		i = 0
	}
	limit := min(int(c.window), c.peerWindow)
	for ; i < len(c.out); i++ {
		p := c.out[i]
		if p.got || p.tries > 0 && !p.lost {
			continue
		}
		if c.state == connecting && p.kind != typeSyn {
			return
		}
		if c.inFlight+len(p.data) > limit && (c.inFlight > 0 || c.peerWindow < len(p.data)) {
			return
		}
		c.transmitLocked(p, now)
	}
}

// ---------------------------------------------------------------------------
// Receiving

func (c *Conn) handle(h header, data []byte) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == dead {
		return
	}
	c.replyDelay = c.s.micros() - h.sentAt
	switch h.kind {
	case typeReset:
		c.dieLocked(syscall.ECONNRESET)
		return
	case typeSyn: // our answer was lost: the same again
		c.answerLocked()
		return
	}
	c.heard = now
	if c.state == connecting {
		if h.kind != typeState || h.ack != c.out[0].seq {
			return // not the answer to our call
		}
		c.state, c.ack = connected, h.seq-1
	}
	c.timeouts = 0
	c.peerWindow = int(min(h.window, maxWindow))
	c.acknowledgedLocked(h, len(data) == 0 && h.kind == typeState, now)
	if c.state == dead {
		return
	}
	if h.kind == typeData && len(data) > 0 || h.kind == typeFin {
		c.receivedLocked(h, data, now)
	}
	c.flushLocked(now)
	if c.ackNow || c.unacked >= 2 {
		c.sendAckLocked()
	}
	c.cond.Broadcast()
}

// after counts the packets from a to b, which can be before.
func after(a, b uint16) int { return int(int16(b - a)) }

// acknowledgedLocked takes the acknowledgements of a packet.
func (c *Conn) acknowledgedLocked(h header, alone bool, now time.Time) {
	if len(c.out) == 0 || c.sent == 0 {
		return
	}
	first := c.out[0].seq
	n := after(first, h.ack) + 1
	if n < 0 || n > c.sent {
		return // older than what is known, or nonsense
	}
	bytes := 0
	got := func(p *packet) {
		if p.got {
			return
		}
		p.got = true
		if p.lost {
			p.lost = false
			c.lost--
		} else {
			c.inFlight -= len(p.data)
		}
		bytes += len(p.data)
		if p.tries == 1 {
			c.roundTrip(now.Sub(p.at))
		}
	}
	limited := c.inFlight+maxData >= min(int(c.window), c.peerWindow)
	fin := false
	for _, p := range c.out[:n] {
		got(p)
		c.queued -= len(p.data)
		fin = fin || p.kind == typeFin
	}
	clear(c.out[:n])
	c.out = c.out[n:]
	c.sent -= n
	if n > 0 {
		c.duplicates = 0
		c.deadline = time.Time{}
		if c.sent > 0 {
			c.deadline = now.Add(c.timeoutLocked())
		}
	} else if alone && c.sent > 0 {
		c.duplicates++
	}
	if fin && c.state == closing {
		c.dieLocked(net.ErrClosed)
		return
	}
	// the packets received after a hole: the bit i is the packet ack+2+i
	for i := 0; i < len(h.sack)*8 && i+1 < c.sent; i++ {
		if h.sack[i/8]&(1<<(i%8)) != 0 {
			got(c.out[i+1])
		}
	}
	c.holes = len(h.sack) > 0
	c.findLostLocked(now)
	if h.delay != 0 {
		c.delays.add(h.delay, now)
	}
	if bytes > 0 && limited {
		c.growLocked(bytes)
	}
}

// findLostLocked marks the packets that three later ones overtook, with the
// time of a round trip and a quarter for those that only arrive out of
// order.
func (c *Conn) findLostLocked(now time.Time) {
	var gone []*packet
	if c.holes {
		later := 0
		for i := c.sent - 1; i >= 0; i-- {
			p := c.out[i]
			switch {
			case p.got:
				later++
			case later >= 3 && !p.lost && now.Sub(p.at) > c.rtt+c.rtt/4:
				gone = append(gone, p)
			}
		}
	} else if c.duplicates == 3 && c.sent > 0 && !c.out[0].lost && !c.out[0].got {
		gone = append(gone, c.out[0])
	}
	for _, p := range gone {
		p.lost = true
		c.lost++
		c.inFlight -= len(p.data)
	}
	if len(gone) == 0 {
		return
	}
	// one reduction for all the losses of a window
	if !c.reduced || after(c.recover, gone[len(gone)-1].seq) > 0 {
		c.reduced = true
		c.recover = c.out[c.sent-1].seq
		c.window = max(c.window/2, minWindow)
		c.threshold = c.window
	}
}

func (c *Conn) roundTrip(d time.Duration) {
	if c.rtt == 0 {
		c.rtt, c.rttv = d, d/2
		return
	}
	c.rttv += ((c.rtt - d).Abs() - c.rttv) / 4
	c.rtt += (d - c.rtt) / 8
}

// growLocked changes the window for the bytes acknowledged: it grows while
// our packets add less than 100 ms of delay to the network, and shrinks
// beyond (LEDBAT).
func (c *Conn) growLocked(bytes int) {
	off := (targetDelay - float64(c.delays.added())) / targetDelay
	switch {
	case c.window < c.threshold && off > .1: // fast at the start
		c.window += float64(bytes)
	default:
		if c.window < c.threshold {
			c.threshold = c.window
		}
		c.window += maxGrowth * max(off, -1) * float64(bytes) / max(c.window, float64(bytes))
	}
	c.window = min(max(c.window, minWindow), maxWindow)
}

// receivedLocked takes the data of a packet, in order or after a hole.
func (c *Conn) receivedLocked(h header, data []byte, now time.Time) {
	if c.unacked++; c.unacked == 1 {
		c.unackedAt = now
	}
	if h.kind == typeFin && c.finSeq == nil {
		seq := h.seq
		c.finSeq = &seq
	}
	d := after(c.ack+1, h.seq)
	if c.state == closing {
		// nobody reads any more: acknowledged and thrown away
		if d >= 0 && d < maxAhead {
			c.ack = h.seq
		}
		c.ackNow = true
		return
	}
	if d < 0 || c.eof {
		c.ackNow = true // received already: our acknowledgement was lost
		return
	}
	if len(data) > c.roomLocked() || d >= maxAhead {
		c.ackNow = true // no room: the other side learns that we are still there
		return
	}
	if d > 0 {
		if _, ok := c.ahead[h.seq]; !ok {
			c.ahead[h.seq] = append([]byte(nil), data...)
			c.aheadBytes += len(data)
		}
		c.ackNow = true
		return
	}
	c.takeLocked(h.seq, append([]byte(nil), data...))
	for len(c.ahead) > 0 {
		b, ok := c.ahead[c.ack+1]
		if !ok {
			break
		}
		delete(c.ahead, c.ack+1)
		c.aheadBytes -= len(b)
		c.takeLocked(c.ack+1, b)
		c.ackNow = true
	}
	if c.eof {
		c.ackNow = true
	}
}

func (c *Conn) takeLocked(seq uint16, b []byte) {
	c.ack = seq
	if len(b) > 0 {
		c.in = append(c.in, b)
		c.inBytes += len(b)
	}
	if c.finSeq != nil && *c.finSeq == seq {
		c.eof = true
		c.ahead, c.aheadBytes = map[uint16][]byte{}, 0
	}
}

// answerLocked takes a call: its number is the one of our first packet.
func (c *Conn) answerLocked() { c.s.write(c.headerLocked(typeState, c.first).append(nil), c.addr) }

// sendAckLocked tells what was received, holes included.
func (c *Conn) sendAckLocked() {
	h := c.headerLocked(typeState, c.seq)
	if len(c.ahead) > 0 {
		last := 0
		for s := range c.ahead {
			last = max(last, after(c.ack+2, s))
		}
		h.sack = make([]byte, min((last/32+1)*4, 128))
		for s := range c.ahead {
			if i := after(c.ack+2, s); i >= 0 && i < len(h.sack)*8 {
				h.sack[i/8] |= 1 << (i % 8)
			}
		}
	}
	c.s.write(h.append(nil), c.addr)
}

var errLost = errors.New("connection lost (µTP)")

// tick looks after the delays: acknowledgements held back, packets without
// answer, end of a connection closed.
func (c *Conn) tick(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == dead {
		return
	}
	if left := now.Sub(c.ended); c.state == closing && (left > lingerAll || left > linger && now.Sub(c.heard) > linger) {
		c.dieLocked(net.ErrClosed)
		return
	}
	if c.unacked > 0 && now.Sub(c.unackedAt) >= tick {
		c.sendAckLocked()
	}
	if c.holes && c.state != connecting {
		c.findLostLocked(now)
		c.flushLocked(now)
	}
	if !c.deadline.IsZero() && now.After(c.deadline) {
		c.timeouts++
		if c.state == connecting && c.timeouts >= synTries {
			c.dieLocked(errTimeout)
			return
		}
		if c.timeouts > maxTimeouts {
			c.dieLocked(errLost)
			return
		}
		// everything sent is taken for lost, and sent again slowly
		for _, p := range c.out[:c.sent] {
			if !p.got && !p.lost {
				p.lost = true
				c.lost++
				c.inFlight -= len(p.data)
			}
		}
		c.threshold = max(c.window/2, minWindow)
		c.window = minWindow
		c.duplicates = 0
		c.deadline = time.Time{}
		c.flushLocked(now)
		if c.deadline.IsZero() && c.sent > 0 {
			c.deadline = now.Add(c.timeoutLocked())
		}
	}
	// the other side has no room: one packet from time to time finds out
	// when it has some again, in case its message was lost
	if c.state != connecting && c.inFlight == 0 && len(c.out) > 0 && now.Sub(c.probed) > time.Second {
		c.probed = now
		if p := c.out[0]; p.lost || p.tries == 0 {
			c.transmitLocked(p, now)
		}
	}
}

// ---------------------------------------------------------------------------
// Delay of the network

// delays follows the delay of our packets, as the other side measures it.
// Its clock is not ours: only the difference with the least delay of the
// last minutes means something, the time our packets wait in the network.
type delays struct {
	least   [3]uint32 // of the last minutes
	minutes int64
	known   int
	recent  [4]uint32
	n       int
}

func less(a, b uint32) bool { return int32(a-b) < 0 }

func (d *delays) add(v uint32, now time.Time) {
	if m := now.Unix() / 60; d.known == 0 || m != d.minutes {
		copy(d.least[1:], d.least[:])
		d.least[0], d.minutes = v, m
		d.known = min(d.known+1, len(d.least))
	} else if less(v, d.least[0]) {
		d.least[0] = v
	}
	d.recent[d.n%len(d.recent)] = v
	d.n++
}

// added is the delay our packets add, in microseconds.
func (d *delays) added() uint32 {
	if d.known == 0 {
		return 0
	}
	base := d.least[0]
	for _, v := range d.least[1:d.known] {
		if less(v, base) {
			base = v
		}
	}
	now := d.recent[0]
	for _, v := range d.recent[1:min(d.n, len(d.recent))] {
		if less(v, now) {
			now = v
		}
	}
	return now - base
}
