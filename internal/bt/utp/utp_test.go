package utp

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// link is a network between two sockets, that loses, repeats, delays and
// mixes the packets.
type link struct {
	loss, repeat float64
	delay        time.Duration // one way
	jitter       time.Duration

	mu      sync.Mutex
	sockets map[netip.AddrPort]*Socket
	stop    []chan struct{}
	packets atomic.Int64
	cut     atomic.Bool
}

var addrA, addrB = netip.MustParseAddrPort("192.0.2.1:1000"), netip.MustParseAddrPort("192.0.2.2:2000")

func (l *link) socket(t testing.TB, a netip.AddrPort) *Socket {
	type item struct {
		at      time.Time
		deliver func()
	}
	line := make(chan item, 1<<16) // without jitter, the packets stay in order
	done := make(chan struct{})
	l.mu.Lock()
	l.stop = append(l.stop, done)
	l.mu.Unlock()
	t.Cleanup(l.end)
	go func() {
		for {
			select {
			case i := <-line:
				time.Sleep(time.Until(i.at))
				i.deliver()
			case <-done:
				return
			}
		}
	}()
	s := New(func(b []byte, to netip.AddrPort) error {
		if len(b) > maxPacket {
			t.Errorf("packet of %d bytes", len(b))
		}
		l.packets.Add(1)
		n := 1
		if rand.Float64() < l.repeat {
			n = 2
		}
		for ; n > 0; n-- {
			if rand.Float64() < l.loss || l.cut.Load() {
				continue
			}
			p := append([]byte(nil), b...)
			d := l.delay
			if l.jitter > 0 {
				d += time.Duration(rand.Int64N(int64(l.jitter)))
			}
			deliver := func() {
				l.mu.Lock()
				s := l.sockets[to]
				l.mu.Unlock()
				if s != nil {
					s.Handle(p, a)
				}
			}
			if l.jitter > 0 {
				time.AfterFunc(d, deliver)
				continue
			}
			select {
			case line <- item{time.Now().Add(d), deliver}:
			default: // too many wait: lost
			}
		}
		return nil
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sockets == nil {
		l.sockets = map[netip.AddrPort]*Socket{}
	}
	l.sockets[a] = s
	t.Cleanup(s.Close)
	return s
}

func (l *link) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.stop {
		close(c)
	}
	l.stop = nil
}

// connect opens a connection from A to B.
func connect(t testing.TB, l *link) (a, b net.Conn, sa, sb *Socket) {
	t.Helper()
	sa, sb = l.socket(t, addrA), l.socket(t, addrB)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := sa.Dial(ctx, addrB)
	if err != nil {
		t.Fatal(err)
	}
	if b, err = sb.Accept(); err != nil {
		t.Fatal(err)
	}
	return a, b, sa, sb
}

func transfer(t testing.TB, from, to net.Conn, size int) time.Duration {
	t.Helper()
	data := make([]byte, size)
	_, _ = crand.Read(data)
	start := time.Now()
	go func() {
		_, _ = from.Write(data)
		_ = from.Close()
	}()
	got, err := io.ReadAll(to)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("%d bytes of %d, same start: %v (%v)", len(got), size, bytes.HasPrefix(data, got), err)
	}
	return time.Since(start)
}

func TestTransfer(t *testing.T) {
	a, b, _, _ := connect(t, &link{})
	d := transfer(t, a, b, 20_000_000)
	t.Logf("%.0f MB/s", 20/d.Seconds())
}

// Both ways at once, with small messages, as the peers do.
func TestBothWays(t *testing.T) {
	a, b, _, _ := connect(t, &link{delay: 5 * time.Millisecond, jitter: 5 * time.Millisecond, loss: .01})
	var wg sync.WaitGroup
	for _, c := range []net.Conn{a, b} {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 3000; i++ {
				if _, err := c.Write([]byte{byte(i), byte(i >> 8), byte(i), byte(i >> 8), 7}[:3+i%3]); err != nil {
					t.Error(err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 3000; i++ {
				m := make([]byte, 3+i%3)
				if _, err := io.ReadFull(c, m); err != nil || m[0] != byte(i) || m[1] != byte(i>>8) {
					t.Errorf("message %d: %v %v", i, m, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// The network of the specification of this task: 5 % of the packets lost,
// some repeated, out of order, a round trip of 200 ms.
func TestBadNetwork(t *testing.T) {
	l := &link{loss: .05, repeat: .03, delay: 85 * time.Millisecond, jitter: 30 * time.Millisecond}
	a, b, _, _ := connect(t, l)
	size := 600_000
	d := transfer(t, a, b, size)
	t.Logf("%d KB/s, %d packets for %d", size/1000/max(1, int(d.Seconds())), l.packets.Load(), size/maxData)
}

// A reader that does not read stops the writer, and nothing is lost when it
// starts again.
func TestSlowReader(t *testing.T) {
	a, b, _, _ := connect(t, &link{})
	data := make([]byte, 4<<20)
	_, _ = crand.Read(data)
	written := make(chan error, 1)
	go func() { _, err := a.Write(data); written <- err }()
	select {
	case err := <-written:
		t.Fatalf("written without a reader: %v", err)
	case <-time.After(3 * time.Second):
	}
	c := b.(*Conn)
	c.mu.Lock()
	held := c.inBytes + c.aheadBytes
	c.mu.Unlock()
	if held > recvMax {
		t.Errorf("%d bytes held", held)
	}
	got := make([]byte, len(data))
	if _, err := io.ReadFull(b, got); err != nil || !bytes.Equal(got, data) {
		t.Fatal("data changed", err)
	}
	if err := <-written; err != nil {
		t.Error(err)
	}
}

func TestDeadlines(t *testing.T) {
	a, b, _, _ := connect(t, &link{})
	_ = a.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, err := a.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("read: %v", err)
	}
	_ = a.SetDeadline(time.Time{})
	go func() { _, _ = b.Write([]byte("x")) }()
	if _, err := a.Read(make([]byte, 1)); err != nil {
		t.Error(err)
	}
	_ = a.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := a.Write(make([]byte, 8<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("write: %v", err)
	}
	_ = a.Close()
	if _, err := a.Read(make([]byte, 1)); !errors.Is(err, net.ErrClosed) {
		t.Errorf("read after the end: %v", err)
	}
	if _, err := a.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Errorf("write after the end: %v", err)
	}
}

// Nobody there, a call given up, a side that disappears, one that restarts:
// every connection ends, and nothing is left behind.
func TestNothingLeft(t *testing.T) {
	before := runtime.NumGoroutine()
	l := &link{}
	a, b, sa, sb := connect(t, l)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := sa.Dial(ctx, netip.MustParseAddrPort("192.0.2.9:1")); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("nobody there: %v", err)
	}
	// calls that go no further
	for i := range 200 {
		sb.Handle(header{kind: typeSyn, id: uint16(i * 3), seq: 1, window: 1000}.append(nil), netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), 1))
	}
	sb.mu.Lock()
	open := len(sb.conns)
	sb.mu.Unlock()
	if open > backlog+1 {
		t.Errorf("%d connections half open", open)
	}
	for range backlog {
		c, err := sb.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
	}
	// the other side is gone without a word
	l.cut.Store(true)
	_, _ = a.Write([]byte("anybody?"))
	_ = b.Close()
	if _, err := a.Read(make([]byte, 1)); err == nil {
		t.Error("the end was not seen")
	}
	left := func(s *Socket) int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.conns) }
	for i := 0; left(sa)+left(sb) > 0; i++ {
		if i > 200 {
			t.Fatalf("%d and %d connections left", left(sa), left(sb))
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.cut.Store(false)
	// a restarted client answers a connection it does not know: it ends
	a, err := sa.Dial(context.Background(), addrB)
	if err != nil {
		t.Fatal(err)
	}
	sb.Close()
	l.socket(t, addrB)
	_, _ = a.Write([]byte("hello"))
	_ = a.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := a.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("after the restart: %v", err)
	}
	// a closed socket sends nothing more
	c, err := sa.Dial(context.Background(), addrB)
	if err != nil {
		t.Fatal(err)
	}
	sa.Close()
	sent := l.packets.Load()
	if _, err := c.Write([]byte("x")); err == nil {
		t.Error("written on a closed socket")
	}
	if _, err := sa.Dial(context.Background(), addrB); err == nil {
		t.Error("called from a closed socket")
	}
	time.Sleep(100 * time.Millisecond)
	if n := l.packets.Load() - sent; n > 0 {
		t.Errorf("%d packets after the end", n)
	}
	for _, s := range l.sockets {
		s.Close()
	}
	l.end()
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i > 100 {
			buf := make([]byte, 1<<16)
			t.Fatalf("%d goroutines, %d before\n%s", runtime.NumGoroutine(), before, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The window gives way when the packets wait in the network.
func TestGivesWay(t *testing.T) {
	c := newConn(nil, addrB)
	c.window = 100_000
	c.threshold = c.window
	now := time.Now()
	for i := 0; i < 200; i++ { // 250 ms more than the least delay
		c.delays.add(1_000_000, now)
	}
	for i := 0; i < 5; i++ {
		c.delays.add(1_250_000, now)
	}
	before := c.window
	for i := 0; i < 100; i++ {
		c.growLocked(10_000)
	}
	if c.window >= before {
		t.Errorf("window %v, %v before", c.window, before)
	}
	for i := 0; i < 5; i++ {
		c.delays.add(1_010_000, now)
	}
	before = c.window
	c.growLocked(10_000)
	if c.window <= before {
		t.Error("the window does not grow on a free network")
	}
	// the clock of the other side starts again at 0
	var d delays
	d.add(0xffffff00, now)
	d.add(0x00000100, now)
	d.add(0x00000100, now)
	d.add(0x00000100, now)
	d.add(0x00000100, now)
	if d.added() != 0x200 {
		t.Errorf("%d", d.added())
	}
}

func FuzzHandle(f *testing.F) {
	f.Add(header{kind: typeSyn, id: 1, seq: 1}.append(nil))
	f.Add(header{kind: typeData, id: 2, seq: 2, ack: 5, sack: []byte{1, 2, 3, 4}}.append(nil))
	f.Add(append(header{kind: typeData, id: 2, seq: 2}.append(nil), "data"...))
	f.Add(header{kind: typeFin, id: 2, seq: 3}.append(nil))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := New(func([]byte, netip.AddrPort) error { return nil })
		defer s.Close()
		c := newConn(s, addrB)
		c.recvID, c.sendID, c.state, c.ack, c.seq = 2, 1, connected, 1, 5
		s.add(c)
		_, _ = c.Write(make([]byte, 5000))
		for i := range 5 {
			s.Handle(b, addrB)
			if len(b) > 17 {
				b = append([]byte(nil), b...)
				b[17] += byte(i)
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.inFlight < 0 || c.lost < 0 || c.queued < 0 || c.inBytes+c.aheadBytes > recvMax {
			t.Fatalf("in flight %d, lost %d, queued %d", c.inFlight, c.lost, c.queued)
		}
	})
}
