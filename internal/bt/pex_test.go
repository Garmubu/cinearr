package bt

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"cinearr/internal/torrent"
)

// C only knows B, slow and incomplete, and finds the seeder A through it.
func TestPex(t *testing.T) {
	ab, bc := newTracker(t), newTracker(t)
	a := newSession(t, Config{})
	src, hash := shared(t, a, []string{ab.url()}, AddOptions{}, nil)
	link := "magnet:?xt=urn:btih:" + hash + "&tr=" + url.QueryEscape(bc.url())
	b, c := newSession(t, Config{DownLimit: 20_000}), newSession(t, Config{})
	if _, err := b.AddMagnet(link+"&tr="+url.QueryEscape(ab.url()), AddOptions{SavePath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "B downloads", func() bool { st, _ := b.Get(hash); return st.Progress > 0 })
	dest := t.TempDir()
	if _, err := c.AddMagnet(link, AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "C downloads from A", func() bool { st, _ := c.Get(hash); return st.Done })
	if st, _ := b.Get(hash); st.Done {
		t.Fatal("B finished first: the test proves nothing")
	}
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
}

// rawPeer is a peer driven by the test, connected to a session.
type rawPeer struct {
	net.Conn
	t    *testing.T
	exts map[string]any // the extensions the session proposes
}

func dialRaw(t *testing.T, s *Session, hash string) *rawPeer {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(s.Port()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	h, _ := parseHash(hash)
	var id [20]byte
	copy(id[:], fmt.Sprintf("-XX0000-%012d", time.Now().UnixNano()%1e12))
	if _, err := handshake(conn, &h, id, false, nil); err != nil {
		t.Fatal(err)
	}
	p := &rawPeer{Conn: conn, t: t}
	p.send(0, map[string]any{"m": map[string]any{"ut_pex": 7, "ut_metadata": 3}, "p": 6999})
	p.next(0, func(d map[string]any, _ []byte) bool { p.exts, _ = d["m"].(map[string]any); return true })
	return p
}

func (p *rawPeer) send(id byte, d map[string]any) {
	p.t.Helper()
	if _, err := p.Write(frame(msgExtended, []byte{id}, torrent.Encode(d))); err != nil {
		p.t.Fatal(err)
	}
}

// next reads the messages until an extension message id that ok takes; it
// reports false after 3 seconds.
func (p *rawPeer) next(id byte, ok func(d map[string]any, raw []byte) bool) bool {
	_ = p.SetReadDeadline(time.Now().Add(3 * time.Second))
	var buf [4]byte
	for {
		m, err := readMessage(p, &buf)
		if err != nil {
			return false
		}
		if m.id == msgExtended && len(m.payload) > 0 && m.payload[0] == id {
			v, _ := torrent.Decode(m.payload[1:])
			if d, _ := v.(map[string]any); ok(d, m.payload) {
				return true
			}
		}
	}
}

// target is an address that notes whether it is called.
func target(t *testing.T) (compact []byte, called func() bool) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	c := make(chan struct{})
	go func() {
		if conn, err := ln.Accept(); err == nil {
			close(c)
			_, _ = io.Copy(io.Discard, conn)
		}
	}()
	b := binary.BigEndian.AppendUint16([]byte{127, 0, 0, 1}, uint16(ln.Addr().(*net.TCPAddr).Port))
	return b, func() bool {
		select {
		case <-c:
			return true
		case <-time.After(2500 * time.Millisecond):
			return false
		}
	}
}

// The addresses received are called; the messages malformed, too long or
// too frequent are left out.
func TestPexMessages(t *testing.T) {
	tr := newTracker(t)
	s := newSession(t, Config{})
	_, hash := shared(t, s, []string{tr.url()}, AddOptions{}, nil)
	fill := func(first []byte, n int) []byte {
		out := append([]byte(nil), first...)
		for i := 0; i < n; i++ {
			out = append(out, 203, 0, 113, byte(i), byte(i>>8), 1)
		}
		return out
	}
	for name, change := range map[string]func([]byte) []byte{
		"malformed": func(b []byte) []byte { return append(b, 1, 2) },
		"too long":  func(b []byte) []byte { return fill(b, pexTooLong) },
	} {
		p := dialRaw(t, s, hash)
		addr, called := target(t)
		p.send(byte(extPex), map[string]any{"added": change(addr)})
		if called() {
			t.Errorf("%s message read", name)
		}
	}
	p := dialRaw(t, s, hash)
	if p.exts["ut_pex"] != int64(extPex) {
		t.Fatalf("extensions proposed: %v", p.exts)
	}
	addr, called := target(t)
	p.send(byte(extPex), map[string]any{"added": addr})
	if !called() {
		t.Error("the peer received was not called")
	}
	addr, called = target(t)
	p.send(byte(extPex), map[string]any{"added": addr})
	if called() {
		t.Error("a second message within the minute was read")
	}
}

// What a peer is told: once a minute, 50 addresses at most, only the
// changes, never its own address nor a peer that cannot be called.
func TestPexSent(t *testing.T) {
	s := NewSession(t.TempDir(), t.Logf)
	r := newRunner(s, &Torrent{public: true})
	add := func(addr string, incoming bool, listen int) *peer {
		p := newPeer(r, nil, addr, hello{ext: true}, incoming)
		p.pex.listen = listen
		r.peers[p] = true
		return p
	}
	to := add("203.0.113.1:6881", false, 0)
	to.pex.id = 7
	first := add("203.0.113.2:40000", true, 6882) // called us: its port of listening counts
	add("203.0.113.3:40000", true, 0)             // it tells none
	add("[2001:db8::5]:6881", false, 0)
	add("tracker-name.example:6881", false, 0)
	sent := func() map[string]any {
		select {
		case b := <-to.send:
			if b[4] != msgExtended || b[5] != 7 {
				t.Fatalf("message %v", b[:6])
			}
			v, _ := torrent.Decode(b[6:])
			return v.(map[string]any)
		default:
			return nil
		}
	}
	now := time.Now()
	r.sendPex(now)
	m := sent()
	if fmt.Sprint(compactPeers(m["added"].([]byte), 4), compactPeers(m["added6"].([]byte), 16), m["added.f"], m["added6.f"]) != "[203.0.113.2:6882] [[2001:db8::5]:6881] [0] [16]" {
		t.Errorf("first message: %v", m)
	}
	delete(r.peers, first)
	for i := 0; i < 60; i++ {
		add(fmt.Sprintf("198.51.100.%d:6881", i), false, 0)
	}
	if r.sendPex(now.Add(pexEvery - time.Second)); sent() != nil {
		t.Error("two messages within a minute")
	}
	r.sendPex(now.Add(pexEvery))
	m = sent()
	if n := len(m["added"].([]byte)) / 6; n != pexMax || fmt.Sprint(compactPeers(m["dropped"].([]byte), 4)) != "[203.0.113.2:6882]" {
		t.Errorf("%d added, dropped %v", n, m["dropped"])
	}
	r.sendPex(now.Add(2 * pexEvery))
	if n := len(sent()["added"].([]byte)) / 6; n != 10 {
		t.Errorf("%d added in the third message", n)
	}
	if r.sendPex(now.Add(3 * pexEvery)); sent() != nil {
		t.Error("a message without any change")
	}
}

// A private torrent neither proposes, nor sends, nor reads the exchange.
func TestPexPrivate(t *testing.T) {
	tr := newTracker(t)
	for name, setup := range map[string]func(s *Session) string{
		"private flag": func(s *Session) string { _, h := shared(t, s, []string{tr.url()}, AddOptions{}, private); return h },
		"private site": func(s *Session) string {
			_, h := shared(t, s, []string{tr.url()}, AddOptions{Private: true}, nil)
			return h
		},
	} {
		s := newSession(t, Config{})
		hash := setup(s)
		other := newSession(t, Config{}) // a peer to tell about
		link := "magnet:?xt=urn:btih:" + hash + "&tr=" + url.QueryEscape(tr.url())
		if _, err := other.AddMagnet(link, AddOptions{SavePath: t.TempDir(), Private: true}); err != nil {
			t.Fatal(err)
		}
		p := dialRaw(t, s, hash)
		if _, ok := p.exts["ut_pex"]; ok {
			t.Errorf("%s: exchange proposed", name)
		}
		addr, called := target(t)
		p.send(byte(extPex), map[string]any{"added": addr})
		if called() {
			t.Errorf("%s: message read", name)
		}
		if p.next(7, func(map[string]any, []byte) bool { return true }) {
			t.Errorf("%s: message sent", name)
		}
	}
}

// A peer that only gives dead addresses cannot fill the list, and they are
// forgotten once called in vain.
func TestPexDeadAddresses(t *testing.T) {
	s := NewSession(t.TempDir(), t.Logf)
	r := newRunner(s, &Torrent{public: true})
	r.dialing = 1000 // no call during the test
	n := 0
	for i := 0; i < 20; i++ {
		p := &peer{addr: fmt.Sprintf("203.0.113.%d:1", i)}
		for j := 0; j < 50; j++ {
			var b []byte
			for k := 0; k < 50; k++ {
				n++
				b = binary.BigEndian.AppendUint16(append(b, 198, 51, byte(n>>16), byte(n>>8)), uint16(n&0xff+1))
			}
			p.pex.received = time.Time{}
			r.readPex(p, torrent.Encode(map[string]any{"added": b}))
		}
		if p.pex.given > pexFromPeer {
			t.Fatalf("%d addresses taken from one peer", p.pex.given)
		}
	}
	if len(r.known) != pexInAll {
		t.Fatalf("%d addresses kept, %d given", len(r.known), n)
	}
	// the tracker still has its place
	if !r.addPeer("192.0.2.1:6881", fromTracker) {
		t.Error("no place left for the peers of the trackers")
	}
	for range 3 {
		for a := range r.known {
			r.handle(event{dialed: true, addr: a})
		}
	}
	if len(r.known) != 1 || r.pexKnown != 0 {
		t.Errorf("%d addresses left, %d counted", len(r.known), r.pexKnown)
	}
	// and the Internet has nothing to say of our local network
	p := &peer{addr: "203.0.113.200:1"}
	r.readPex(p, torrent.Encode(map[string]any{"added": []byte{192, 168, 1, 1, 0, 80}}))
	if len(r.known) != 1 {
		t.Error("an address of the local network was taken")
	}
}
