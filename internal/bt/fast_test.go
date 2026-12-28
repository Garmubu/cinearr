package bt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/torrent"
)

// The example of the norm.
func TestAllowedFastSet(t *testing.T) {
	hash := [20]byte(bytes.Repeat([]byte{0xAA}, 20))
	ip := netip.MustParseAddr("80.4.4.200")
	want := []int{1059, 431, 808, 1217, 287, 376, 1188, 353, 508}
	for _, k := range []int{7, 9} {
		if got := allowedFast(ip, hash, 1313, k); !slices.Equal(got, want[:k]) {
			t.Errorf("%d pieces: %v", k, got)
		}
	}
	if got := allowedFast(netip.MustParseAddr("::ffff:80.4.4.1"), hash, 1313, 7); !slices.Equal(got, want[:7]) {
		t.Errorf("same network: %v", got)
	}
	if got := allowedFast(ip, hash, 3, 10); len(got) != 3 {
		t.Errorf("a torrent of 3 pieces: %v", got)
	}
	if got := allowedFast(netip.MustParseAddr("2001:db8::1"), hash, 1313, 10); got != nil {
		t.Errorf("IPv6: %v", got)
	}
}

// client is a peer driven by the test.
type client struct {
	t *testing.T
	net.Conn
}

// connect calls a session.
func connect(t *testing.T, port int, hash string, fast bool) *client {
	t.Helper()
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	p := &client{t: t, Conn: c}
	h, _ := parseHash(hash)
	p.greet(h, fast)
	return p
}

func (p *client) greet(h [20]byte, fast bool) {
	p.t.Helper()
	b := append([]byte{19}, protocol...)
	b = append(b, 0, 0, 0, 0, 0, 0x10, 0, 0)
	if fast {
		b[27] |= 0x04
	}
	b = append(b, h[:]...)
	b = append(b, fmt.Sprintf("-XX0001-%012d", rand.IntN(1e12))...)
	p.Write(b)
	p.SetReadDeadline(time.Now().Add(10 * time.Second))
	head := make([]byte, 68)
	if _, err := io.ReadFull(p, head); err != nil {
		p.t.Fatal("handshake: ", err)
	}
	if head[27]&0x04 == 0 {
		p.t.Error("the extension is not announced")
	}
}

// next is the next message, keep-alives aside; id -2: closed, -3: nothing.
func (p *client) next(wait time.Duration) message {
	var b [4]byte
	for {
		p.SetReadDeadline(time.Now().Add(wait))
		m, err := readMessage(p, &b)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return message{id: -3}
		} else if err != nil {
			return message{id: -2}
		}
		if m.id >= 0 {
			return m
		}
	}
}

// until reads up to a message of this kind.
func (p *client) until(id int) message {
	p.t.Helper()
	for range 2000 {
		m := p.next(10 * time.Second)
		if m.id == id {
			return m
		}
		if m.id < 0 {
			break
		}
	}
	p.t.Fatalf("no message %d", id)
	return message{}
}

// ids are the kinds of the messages that come during a time.
func (p *client) ids(d time.Duration) (out []int) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		switch m := p.next(time.Until(end)); m.id {
		case -2, -3:
			return out
		default:
			out = append(out, m.id)
		}
	}
	return out
}

func (p *client) closed() bool {
	for {
		switch p.next(5 * time.Second).id {
		case -2:
			return true
		case -3:
			return false
		}
	}
}

func (p *client) tell(id int, payload ...[]byte) { p.Write(frame(byte(id), payload...)) }

func ask3(b []byte) (piece, begin, length int) {
	return int(binary.BigEndian.Uint32(b)), int(binary.BigEndian.Uint32(b[4:])), int(binary.BigEndian.Uint32(b[8:]))
}

// To a peer without the extension, nothing changes: no new message, and a
// request while it is choked stays without an answer.
func TestPeerWithoutFast(t *testing.T) {
	s := newSession(t, Config{Encryption: mse.Disabled})
	_, hash := shared(t, s, nil, AddOptions{}, nil)
	p := connect(t, s.Port(), hash, false)
	p.tell(msgRequest, u32(0, 0, blockSize))
	if got := p.ids(1500 * time.Millisecond); !slices.Equal(got, []int{msgExtended, msgBitfield}) {
		t.Errorf("messages %v", got)
	}
	p.tell(msgInterested)
	p.until(msgUnchoke)
	p.tell(msgRequest, u32(0, 0, blockSize))
	p.tell(msgRequest, u32(9999, 0, blockSize))
	if got := p.ids(1500 * time.Millisecond); !slices.Equal(got, []int{msgPiece}) {
		t.Errorf("messages %v once unchoked", got)
	}
	// a message of the extension that it did not announce
	p.tell(msgHaveNone)
	if !p.closed() {
		t.Error("still connected")
	}
}

// A peer that has nothing may not say it: what it gets later is asked for.
func TestPeerWithoutBitfield(t *testing.T) {
	s := newSession(t, Config{Encryption: mse.Disabled})
	src := content(t, t.TempDir(), 300_000)
	data, _ := MakeTorrent(src, 64<<10, []string{newTracker(t).url()})
	hash, err := s.AddTorrent(data, AddOptions{SavePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { st, _ := s.Get(hash); return st.State == StateDownloading })
	p := connect(t, s.Port(), hash, false)
	p.tell(msgUnchoke)
	p.tell(msgHave, u32(2))
	if i, _, _ := ask3(p.until(msgRequest).payload); i != 2 {
		t.Errorf("piece %d", i)
	}
}

// What a peer that has the extension receives: the pieces in one message,
// some of them given while it is choked, an answer to every request.
func TestFastSeeder(t *testing.T) {
	s := newSession(t, Config{Encryption: mse.Disabled})
	dir := t.TempDir()
	data, err := MakeTorrent(content(t, dir, 3_000_000), 32<<10, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := s.AddTorrent(data, AddOptions{SavePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seeding", func() bool { st, _ := s.Get(hash); return st.State == StateSeeding })
	p := connect(t, s.Port(), hash, true)
	if m := p.next(5 * time.Second); m.id != msgHaveAll || len(m.payload) != 0 {
		t.Fatalf("first message: %+v", m)
	}
	p.until(msgExtended)
	p.tell(msgHaveNone)
	h, _ := parseHash(hash)
	s.mu.Lock()
	pieces := s.torrents[h].meta.NumPieces()
	s.mu.Unlock()
	want := allowedFast(netip.MustParseAddr("127.0.0.1"), h, pieces, allowedFastSet)
	var given []int
	for range want {
		given = append(given, int(binary.BigEndian.Uint32(p.until(msgAllowedFast).payload)))
	}
	if !slices.Equal(given, want) {
		t.Errorf("given %v, want %v", given, want)
	}
	// a piece of the set comes although we are choked, once
	p.tell(msgRequest, u32(uint32(given[0]), 0, blockSize))
	if m := p.until(msgPiece); int(binary.BigEndian.Uint32(m.payload)) != given[0] {
		t.Error("another piece")
	}
	for i := range 3 {
		p.tell(msgRequest, u32(uint32(given[0]), 0, blockSize))
		m := p.next(5 * time.Second)
		if i == 0 && m.id != msgPiece || i > 0 && m.id != msgReject { // 32 KiB in a piece
			t.Errorf("request %d: message %d", i, m.id)
		}
	}
	// the others are refused, as what does not exist
	other := 0
	for slices.Contains(given, other) {
		other++
	}
	for _, q := range [][3]uint32{{uint32(other), 0, blockSize}, {uint32(other), 0, 1 << 30}, {1 << 31, 1 << 31, 1 << 31}, {uint32(given[1]), 1 << 20, blockSize}, {uint32(given[1]), 0, 0}} {
		p.tell(msgRequest, u32(q[:]...))
		if m := p.next(5 * time.Second); m.id != msgReject || !bytes.Equal(m.payload, u32(q[:]...)) {
			t.Errorf("%v: %+v", q, m)
		}
	}
	p.tell(msgInterested)
	p.until(msgUnchoke)
	p.tell(msgRequest, u32(uint32(other), 0, blockSize))
	p.until(msgPiece)
	// a choke: it comes before the refusals of the requests that wait
	s.up.set(20_000)
	for range 10 {
		p.tell(msgRequest, u32(uint32(other), 0, blockSize))
	}
	p.until(msgPiece)
	p.tell(msgNotInterested) // choked at the next look, within 10 seconds
	answers, choked := 1, false
	for answers < 10 {
		switch m := p.next(15 * time.Second); m.id {
		case msgChoke:
			choked = true
		case msgReject:
			if !choked {
				t.Fatal("refused before the choke")
			}
			answers++
		case msgPiece:
			answers++
		default:
			t.Fatalf("message %d after %d answers", m.id, answers)
		}
	}
	if !choked {
		t.Skip("everything was sent before the choke")
	}
}

// fakeSeeds is a torrent whose peers are driven by the test.
func fakeSeeds(t *testing.T, n int) (s *Session, src, hash string, conns []*client) {
	src = content(t, t.TempDir(), 3_000_000)
	tr := newTracker(t)
	data, err := MakeTorrent(src, 64<<10, []string{tr.url()})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := ParseTorrent(data)
	var lns []net.Listener
	tr.peers[string(m.Hash[:])] = map[string]bool{}
	for range n {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		lns = append(lns, ln)
		tr.peers[string(m.Hash[:])][ln.Addr().String()] = true
	}
	s = newSession(t, Config{Encryption: mse.Disabled})
	if hash, err = s.AddTorrent(data, AddOptions{SavePath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	for _, ln := range lns {
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		p := &client{t: t, Conn: c}
		p.greet(m.Hash, true)
		if first := p.next(5 * time.Second); first.id != msgHaveNone {
			t.Errorf("first message %d", first.id)
		}
		conns = append(conns, p)
	}
	return s, src, hash, conns
}

// give answers the requests for a piece from the files.
func give(t *testing.T, src string, m *Meta, b []byte) []byte {
	i, begin, length := ask3(b)
	data := make([]byte, length)
	if err := newStorage(filepath.Dir(src), m).ReadAt(data, int64(i)*m.PieceLength+int64(begin)); err != nil {
		t.Error(err)
	}
	return append(u32(uint32(i), uint32(begin)), data...)
}

// A choked download takes what is allowed, and nothing else; a block refused
// is asked to the other peer at once, and no longer to the first one.
func TestFastDownload(t *testing.T) {
	s, src, hash, ps := fakeSeeds(t, 2)
	h, _ := parseHash(hash)
	m := s.torrents[h].meta
	p, q := ps[0], ps[1]
	p.tell(msgAllowedFast, u32(1)) // before it says what it has
	p.tell(msgSuggest, u32(3))
	p.tell(msgHaveAll)
	for range 4 { // 64 KiB
		b := p.until(msgRequest).payload
		if i, _, _ := ask3(b); i != 1 {
			t.Fatalf("piece %d asked while choked", i)
		}
		p.tell(msgPiece, give(t, src, m, b))
	}
	if i := binary.BigEndian.Uint32(p.until(msgHave).payload); i != 1 {
		t.Errorf("piece %d", i)
	}
	if got := p.ids(time.Second); slices.Contains(got, msgRequest) {
		t.Errorf("asked while choked: %v", got)
	}
	p.tell(msgUnchoke)
	first := p.until(msgRequest).payload
	if i, _, _ := ask3(first); i != 3 {
		t.Errorf("piece %d first, not the one suggested", i)
	}
	asked := [][]byte{first}
	for {
		m := p.next(700 * time.Millisecond)
		if m.id != msgRequest {
			break
		}
		asked = append(asked, m.payload)
	}
	q.tell(msgHaveAll)
	q.tell(msgUnchoke)
	var others [][]byte // asked to the other one, which has as many requests as it can take
	for m := q.next(700 * time.Millisecond); m.id >= 0; m = q.next(700 * time.Millisecond) {
		if m.id == msgRequest {
			others = append(others, m.payload)
		}
	}
	p.tell(msgReject, first)
	time.Sleep(100 * time.Millisecond)
	q.tell(msgPiece, give(t, src, m, others[0]))
	if got := q.until(msgRequest).payload; !bytes.Equal(got, first) {
		t.Errorf("refused %v, then asked to the other %v", first, got)
	}
	for m := p.next(500 * time.Millisecond); m.id >= 0; m = p.next(500 * time.Millisecond) {
		if m.id == msgRequest && bytes.Equal(m.payload, first) {
			t.Error("asked again to the peer that refused")
		}
	}
	// the first one chokes and refuses the rest, the other gives everything
	p.tell(msgChoke)
	for _, b := range asked[1:] {
		p.tell(msgReject, b)
	}
	q.tell(msgPiece, give(t, src, m, first))
	for _, b := range others[1:] {
		q.tell(msgPiece, give(t, src, m, b))
	}
	go func() {
		var b [4]byte
		q.SetReadDeadline(time.Now().Add(20 * time.Second))
		for {
			x, err := readMessage(q, &b)
			if err != nil {
				return
			}
			if x.id == msgRequest {
				q.tell(msgPiece, give(t, src, m, x.payload))
			}
		}
	}()
	waitFor(t, "download", func() bool { st, _ := s.Get(hash); return st.Done })
	sameFiles(t, src, filepath.Join(s.torrents[h].savePath, "Film (2001)"))
}

// A peer that lets us download and refuses everything is left.
func TestFastRefusals(t *testing.T) {
	_, _, _, ps := fakeSeeds(t, 1)
	p := ps[0]
	p.tell(msgHaveAll)
	p.tell(msgUnchoke)
	n := 0
	for {
		m := p.next(5 * time.Second)
		if m.id == msgRequest {
			n++
			p.tell(msgReject, m.payload)
		}
		if m.id == -3 {
			t.Fatal("still connected")
		} else if m.id == -2 {
			break
		}
	}
	if n > maxRefusals+maxPending {
		t.Errorf("%d requests refused", n)
	}
}

// Messages cut short, out of range or repeated: the peer is left, or they
// are passed over, without a crash nor more memory.
func TestFastMalformed(t *testing.T) {
	for name, send := range map[string]func(p *client){
		"have all too long":      func(p *client) { p.tell(msgHaveAll, []byte{1}) },
		"have all twice":         func(p *client) { p.tell(msgHaveAll); p.tell(msgHaveAll) },
		"have none after all":    func(p *client) { p.tell(msgHaveAll); p.tell(msgHaveNone) },
		"reject cut":             func(p *client) { p.tell(msgReject, u32(1, 2)) },
		"allowed fast cut":       func(p *client) { p.tell(msgAllowedFast, []byte{1, 2}) },
		"allowed fast too far":   func(p *client) { p.tell(msgAllowedFast, u32(1<<31+5)) },
		"suggest too far":        func(p *client) { p.tell(msgSuggest, u32(5000)) },
		"rejects without a need": func(p *client) { p.Write(bytes.Repeat(frame(msgReject, u32(0, 0, blockSize)), 50)) },
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, ps := fakeSeeds(t, 1)
			send(ps[0])
			if !ps[0].closed() {
				t.Error("still connected")
			}
		})
	}
	t.Run("repeated", func(t *testing.T) {
		s, _, hash, ps := fakeSeeds(t, 1)
		p := ps[0]
		p.tell(msgHaveNone)
		var b []byte
		for i := range 20_000 {
			b = append(b, frame(msgAllowedFast, u32(uint32(i%5)))...)
			b = append(b, frame(msgSuggest, u32(uint32(i%5)))...)
			b = append(b, frame(msgRequest, u32(uint32(i), 0, blockSize))...)
		}
		go p.Write(b)
		p.ids(2 * time.Second) // it reads the refusals, or not
		h, _ := parseHash(hash)
		s.mu.Lock()
		r := s.torrents[h].run
		s.mu.Unlock()
		if r == nil {
			t.Fatal("the torrent stopped")
		}
		st, _ := s.Get(hash)
		if st.Error != "" {
			t.Error(st.Error)
		}
	})
}

// A magnet link: what the peer says before the metadata are known is kept.
func TestFastMagnet(t *testing.T) {
	dir := t.TempDir()
	src := content(t, dir, 300_000)
	data, _ := MakeTorrent(src, 64<<10, nil)
	m, _ := ParseTorrent(data)
	s := newSession(t, Config{Encryption: mse.Disabled})
	tr := newTracker(t)
	hash, err := s.AddMagnet("magnet:?xt=urn:btih:"+m.HexHash()+"&tr="+url.QueryEscape(tr.url()), AddOptions{SavePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { st, _ := s.Get(hash); return st.State == StateMetadata })
	p := connect(t, s.Port(), hash, true)
	p.tell(msgHaveAll)
	p.tell(msgAllowedFast, u32(1<<32-1))
	p.tell(msgAllowedFast, u32(2))
	p.tell(msgExtended, []byte{0}, torrent.Encode(map[string]any{"m": map[string]any{"ut_metadata": 3}, "metadata_size": len(m.Info)}))
	for {
		x := p.until(msgExtended)
		if x.payload[0] == 3 && strings.Contains(string(x.payload), "msg_typei0e") {
			break
		}
	}
	p.tell(msgExtended, []byte{extMetadata}, torrent.Encode(map[string]any{"msg_type": 1, "piece": 0, "total_size": len(m.Info)}), m.Info)
	for {
		x := p.until(msgRequest)
		if i, _, _ := ask3(x.payload); i != 2 {
			t.Fatalf("piece %d asked while choked", i)
		}
		p.tell(msgPiece, give(t, src, m, x.payload))
		if st, _ := s.Get(hash); st.Progress > 0 {
			break
		}
		if _, begin, _ := ask3(x.payload); begin == 48<<10 {
			break
		}
	}
	waitFor(t, "a piece while choked", func() bool { st, _ := s.Get(hash); return st.Progress > 0 })
	_ = os.Remove(src)
}

// A torrent removed with its files while it downloads leaves nothing: the
// piece being written ends before the files are deleted.
func TestRemoveWhileDownloading(t *testing.T) {
	a := newSession(t, Config{})
	dir := t.TempDir()
	tr := newTracker(t)
	data, err := MakeTorrent(content(t, dir, 60_000_000), 256<<10, []string{tr.url()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddTorrent(data, AddOptions{SavePath: dir}); err != nil {
		t.Fatal(err)
	}
	b := newSession(t, Config{})
	for i := range 15 {
		dest := t.TempDir()
		hash, err := b.AddTorrent(data, AddOptions{SavePath: dest})
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
			if st, _ := b.Get(hash); st.Downloaded > 0 || st.Progress > 0 || st.DownRate > 0 {
				break
			} else if time.Now().After(end) {
				t.Fatal("no download")
			}
		}
		if err := b.Remove(hash, true, nil); err != nil {
			t.Error(err)
		}
		time.Sleep(50 * time.Millisecond)
		if left, _ := filepath.Glob(filepath.Join(dest, "*")); len(left) != 0 {
			t.Fatalf("time %d: %v left", i, left)
		}
	}
}
