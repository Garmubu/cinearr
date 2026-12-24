package mse

import (
	"bytes"
	"crypto/rand"
	"io"
	"net"
	"runtime"
	"testing"
	"time"
)

var key = [20]byte{1, 2, 3}

// pair is a connection on the loopback.
func pair(t testing.TB) (client, server net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

type accepted struct {
	c   net.Conn
	err error
}

func serve(c net.Conn, p Policy, keys ...[20]byte) chan accepted {
	out := make(chan accepted, 1)
	go func() {
		x, err := Server(c, p, func() [][20]byte { return keys })
		if err != nil {
			c.Close()
		}
		out <- accepted{x, err}
	}()
	return out
}

func TestExchange(t *testing.T) {
	for i := 0; i < 30; i++ { // the random bytes have another length each time
		c, s := pair(t)
		wait := serve(s, Policy(i%2), [20]byte{9}, key)
		a, err := Client(c, key)
		b := <-wait
		if err != nil || b.err != nil {
			t.Fatal(err, b.err)
		}
		if !Encrypted(a) || !Encrypted(b.c) {
			t.Fatal("not encrypted")
		}
		data := make([]byte, 100_000)
		_, _ = rand.Read(data)
		for _, way := range [][2]net.Conn{{a, b.c}, {b.c, a}} {
			go func() { _, _ = way[0].Write(data) }()
			got := make([]byte, len(data))
			if _, err := io.ReadFull(way[1], got); err != nil || !bytes.Equal(got, data) {
				t.Fatal("data changed", err)
			}
		}
	}
}

// Nothing of the protocol shows on the wire.
func TestNothingInClear(t *testing.T) {
	c, s := pair(t)
	var wire bytes.Buffer
	wait := serve(&spyConn{s, &wire}, Preferred, key)
	a, err := Client(c, key)
	if err != nil {
		t.Fatal(err)
	}
	b := <-wait
	go func() { _, _ = a.Write([]byte(header + "the rest")) }()
	got := make([]byte, len(header)+8)
	if _, err := io.ReadFull(b.c, got); err != nil || !bytes.HasPrefix(got, []byte(header)) {
		t.Fatal(err, got)
	}
	if bytes.Contains(wire.Bytes(), []byte("BitTorrent")) || bytes.Contains(wire.Bytes(), key[:]) {
		t.Error("the protocol or the torrent shows")
	}
}

type spyConn struct {
	net.Conn
	seen *bytes.Buffer
}

func (s *spyConn) Read(b []byte) (int, error) {
	n, err := s.Conn.Read(b)
	s.seen.Write(b[:n])
	return n, err
}

// A connection in clear is recognised, and its first bytes are kept.
func TestClear(t *testing.T) {
	for _, p := range []Policy{Preferred, Disabled, Required} {
		c, s := pair(t)
		wait := serve(s, p, key)
		_, _ = c.Write([]byte(header + "rest"))
		b := <-wait
		if p == Required {
			if b.err == nil {
				t.Error("a connection in clear was taken")
			}
			continue
		}
		if b.err != nil || Encrypted(b.c) {
			t.Fatal(b.err)
		}
		got := make([]byte, len(header)+4)
		if _, err := io.ReadFull(b.c, got); err != nil || string(got) != header+"rest" {
			t.Errorf("%q %v", got, err)
		}
	}
}

// An unknown torrent, an encrypted call to a client that refuses it.
func TestRefused(t *testing.T) {
	for _, tc := range []struct {
		p    Policy
		keys [][20]byte
	}{{Preferred, [][20]byte{{7}}}, {Preferred, nil}, {Disabled, [][20]byte{key}}} {
		c, s := pair(t)
		wait := serve(s, tc.p, tc.keys...)
		_, err := Client(c, key)
		if b := <-wait; err == nil || b.err == nil {
			t.Errorf("%+v: taken (%v, %v)", tc, err, b.err)
		}
	}
}

// The exchanges cut, too long, random or slow end within the delay, and
// leave nothing behind.
func TestHostile(t *testing.T) {
	old := Timeout
	Timeout = 300 * time.Millisecond
	defer func() { Timeout = old }()
	before := runtime.NumGoroutine()
	random := func(n int) []byte { b := make([]byte, n); _, _ = rand.Read(b); return b }
	degenerate := make([]byte, keyLen) // the key 0 gives the secret 0
	for name, b := range map[string][]byte{
		"silent": {}, "cut key": random(50), "key alone": random(keyLen), "too long": random(1 << 20), "null key": degenerate,
		"one": append(make([]byte, keyLen-1), 1), "cut header": []byte(header[:5]),
	} {
		for side := 0; side < 2; side++ {
			c, s := pair(t)
			go func() { _, _ = c.Write(b) }()
			go func() { _, _ = io.Copy(io.Discard, c) }()
			start := time.Now()
			var err error
			if side == 0 {
				_, err = Server(s, Preferred, func() [][20]byte { return [][20]byte{key} })
			} else {
				_, err = Client(s, key)
			}
			if err == nil {
				t.Errorf("%s: taken", name)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("%s: %v", name, d)
			}
			c.Close()
			s.Close()
		}
	}
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i > 100 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func BenchmarkEncrypted(b *testing.B) {
	c, s := pair(b)
	wait := serve(s, Preferred, key)
	x, err := Client(c, key)
	if err != nil {
		b.Fatal(err)
	}
	y := <-wait
	go func() { _, _ = io.Copy(io.Discard, y.c) }()
	buf := make([]byte, 16<<10)
	b.SetBytes(int64(len(buf)))
	for i := 0; i < b.N; i++ {
		if _, err := x.Write(buf); err != nil {
			b.Fatal(err)
		}
	}
}
