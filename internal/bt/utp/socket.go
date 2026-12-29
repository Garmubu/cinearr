// Package utp is the transport of BitTorrent over UDP (BEP 29): connections
// that give way to the other uses of the network (LEDBAT), and that reach
// peers whose TCP port is closed. A connection is a net.Conn: the code of
// the peers does not know which transport it uses.
//
// The owner of the UDP port gives the packets received to Handle and sends
// those of the function given to New.
package utp

import (
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Types of packets.
const (
	typeData  = 0
	typeFin   = 1
	typeState = 2
	typeReset = 3
	typeSyn   = 4

	headerLen = 20
	// maxPacket goes through every network (the least packet of IPv6),
	// tunnels included: a packet too large would be lost without a word.
	maxPacket = 1232
	maxData   = maxPacket - headerLen

	maxConns = 500 // connections open, of every torrent
	backlog  = 64  // connections received and not taken yet
	tick     = 20 * time.Millisecond
)

// packet is a packet received.
type header struct {
	kind   byte
	id     uint16
	sentAt uint32 // microseconds, on the clock of the sender
	delay  uint32 // delay it measured on our last packet
	window uint32
	seq    uint16
	ack    uint16
	sack   []byte // packets received after a hole (selective acknowledgement)
}

func parse(b []byte) (h header, data []byte, ok bool) {
	if len(b) < headerLen || b[0]&0x0f != 1 || b[0]>>4 > typeSyn {
		return h, nil, false
	}
	h = header{kind: b[0] >> 4, id: binary.BigEndian.Uint16(b[2:]), sentAt: binary.BigEndian.Uint32(b[4:]), delay: binary.BigEndian.Uint32(b[8:]),
		window: binary.BigEndian.Uint32(b[12:]), seq: binary.BigEndian.Uint16(b[16:]), ack: binary.BigEndian.Uint16(b[18:])}
	next, rest := b[1], b[headerLen:]
	for next != 0 {
		if len(rest) < 2 || len(rest) < 2+int(rest[1]) {
			return h, nil, false
		}
		if next == 1 {
			h.sack = rest[2 : 2+int(rest[1])]
		}
		next, rest = rest[0], rest[2+int(rest[1]):]
	}
	return h, rest, true
}

func (h header) append(b []byte) []byte {
	ext := byte(0)
	if len(h.sack) > 0 {
		ext = 1
	}
	b = append(b, h.kind<<4|1, ext)
	b = binary.BigEndian.AppendUint16(b, h.id)
	b = binary.BigEndian.AppendUint32(b, h.sentAt)
	b = binary.BigEndian.AppendUint32(b, h.delay)
	b = binary.BigEndian.AppendUint32(b, h.window)
	b = binary.BigEndian.AppendUint16(b, h.seq)
	b = binary.BigEndian.AppendUint16(b, h.ack)
	if ext == 1 {
		b = append(append(b, 0, byte(len(h.sack))), h.sack...)
	}
	return b
}

type connKey struct {
	addr netip.AddrPort
	id   uint16 // the one the other side writes
}

// Socket shares one UDP port between the connections.
type Socket struct {
	send   func(b []byte, to netip.AddrPort) error
	start  time.Time
	accept chan *Conn
	quit   chan struct{}
	wake   chan struct{}
	done   chan struct{}

	mu     sync.Mutex
	closed bool
	conns  map[connKey]*Conn
	resets int // sent in this tick
}

// New shares a UDP port, whose packets go through send.
func New(send func(b []byte, to netip.AddrPort) error) *Socket {
	s := &Socket{send: send, start: time.Now(), accept: make(chan *Conn, backlog), quit: make(chan struct{}),
		wake: make(chan struct{}, 1), done: make(chan struct{}), conns: map[connKey]*Conn{}}
	go s.run()
	return s
}

// micros is our clock.
func (s *Socket) micros() uint32 { return uint32(time.Since(s.start).Microseconds()) }

// run looks after the delays of the connections, while there are some.
func (s *Socket) run() {
	defer close(s.done)
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		s.mu.Lock()
		list := make([]*Conn, 0, len(s.conns))
		for _, c := range s.conns {
			list = append(list, c)
		}
		s.resets = 0
		s.mu.Unlock()
		if len(list) == 0 {
			t.Stop()
			select {
			case <-s.wake:
				t.Reset(tick)
			case <-s.quit:
				return
			}
		}
		now := time.Now()
		for _, c := range list {
			c.guard(func() { c.tick(now) })
		}
		select {
		case <-t.C:
		case <-s.quit:
			return
		}
	}
}

// Close ends every connection at once: nothing is sent any more.
func (s *Socket) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	list := s.conns
	s.conns = map[connKey]*Conn{}
	s.mu.Unlock()
	close(s.quit)
	<-s.done
	for _, c := range list {
		c.mu.Lock()
		c.dieLocked(net.ErrClosed)
		c.mu.Unlock()
	}
}

func (s *Socket) write(b []byte, to netip.AddrPort) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if !closed {
		_ = s.send(b, to) // a packet not sent is a packet lost: sent again later
	}
}

func (s *Socket) add(c *Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := connKey{c.addr, c.recvID}
	if s.closed || len(s.conns) >= maxConns || s.conns[k] != nil {
		return false
	}
	s.conns[k] = c
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return true
}

func (s *Socket) remove(c *Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := (connKey{c.addr, c.recvID}); s.conns[k] == c {
		delete(s.conns, k)
	}
}

// Handle reads a packet received; b can be used again once it returns.
func (s *Socket) Handle(b []byte, from netip.AddrPort) {
	h, data, ok := parse(b)
	if !ok {
		return
	}
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
	id := h.id
	if h.kind == typeSyn {
		id++ // the one the caller will write from now on
	}
	s.mu.Lock()
	c := s.conns[connKey{from, id}]
	if c == nil && h.kind == typeReset {
		// some answer with the number they write, others with the one they read
		if c = s.conns[connKey{from, id + 1}]; c == nil {
			c = s.conns[connKey{from, id - 1}]
		}
	}
	reset := c == nil && h.kind != typeSyn && h.kind != typeReset && s.resets < 20
	if reset {
		s.resets++
	}
	s.mu.Unlock()
	switch {
	case c != nil:
		c.guard(func() { c.handle(h, data) })
	case h.kind == typeSyn:
		s.received(h, from)
	case reset: // a connection we no longer have: the other side stops waiting
		s.write(header{kind: typeReset, id: h.id, sentAt: s.micros(), ack: h.seq, seq: uint16(rand.Uint32())}.append(nil), from)
	}
}

// received takes a connection called by another client.
func (s *Socket) received(h header, from netip.AddrPort) {
	c := newConn(s, from)
	c.recvID, c.sendID = h.id+1, h.id
	c.first, c.ack = uint16(rand.Uint32()), h.seq
	c.seq = c.first
	c.state = connected
	c.replyDelay = s.micros() - h.sentAt
	if h.window > 0 {
		c.peerWindow = int(h.window)
	}
	if !s.add(c) {
		return
	}
	c.mu.Lock() // nothing is written before our answer
	defer c.mu.Unlock()
	select {
	case s.accept <- c:
		c.answerLocked()
	default: // too many wait: the caller tries again
		s.remove(c)
	}
}

// Accept waits for a connection called by another client.
func (s *Socket) Accept() (net.Conn, error) {
	select {
	case c := <-s.accept:
		return c, nil
	case <-s.quit:
		return nil, net.ErrClosed
	}
}

var errTimeout = errors.New("no answer (µTP)")

// Dial calls another client.
func (s *Socket) Dial(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
	c := newConn(s, netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port()))
	c.state = connecting
	added := false
	for range 10 {
		c.recvID = uint16(rand.Uint32())
		c.sendID = c.recvID + 1
		if added = s.add(c); added {
			break
		}
	}
	if !added {
		return nil, errors.New("too many connections (µTP)")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq = 1
	c.queueLocked(&packet{kind: typeSyn})
	c.flushLocked(time.Now())
	defer context.AfterFunc(ctx, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.state == connecting {
			c.dieLocked(ctx.Err())
		}
	})()
	for c.state == connecting {
		c.cond.Wait()
	}
	if c.state != connected {
		return nil, c.err
	}
	return c, nil
}
