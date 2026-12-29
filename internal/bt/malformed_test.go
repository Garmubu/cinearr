package bt

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/bt/utp"
	"cinearr/internal/torrent"
)

// oddMessage is a message that a peer should not send.
type oddMessage struct {
	name string
	id   int
	body []byte
}

// ext is a message of the extension protocol.
func ext(name string, number byte, dict string, data ...byte) oddMessage {
	return oddMessage{name, msgExtended, append(append([]byte{number}, dict...), data...)}
}

// oddMessages are messages too short, too long, or whose values are those of
// nothing in a torrent of n pieces, the last one of tail bytes.
func oddMessages(n int, pieceLength, tail uint32) []oddMessage {
	last, most := uint32(n), uint32(math.MaxUint32)
	list := []oddMessage{
		{"choke with a value", msgChoke, []byte{1}},
		{"unchoke with a value", msgUnchoke, []byte{1}},
		{"interested with a value", msgInterested, []byte{1}},
		{"not interested with a value", msgNotInterested, u32(0)},
		{"have, short", msgHave, []byte{0, 0, 1}},
		{"have, long", msgHave, []byte{0, 0, 0, 1, 0}},
		{"have of no piece", msgHave, u32(last)},
		{"have of the greatest number", msgHave, u32(most)},
		{"bitfield, empty", msgBitfield, nil},
		{"bitfield, short", msgBitfield, make([]byte, (n+7)/8-1)},
		{"bitfield, long", msgBitfield, make([]byte, (n+7)/8+1)},
		{"bitfield, the longest", msgBitfield, make([]byte, maxMessage-1)},
		{"request, empty", msgRequest, nil},
		{"request, short", msgRequest, u32(0, 0, blockSize)[:11]},
		{"request, long", msgRequest, append(u32(0, 0, blockSize), 0)},
		{"request of no piece", msgRequest, u32(last, 0, blockSize)},
		{"request of the greatest numbers", msgRequest, u32(most, most, most)},
		{"request of nothing", msgRequest, u32(0, 0, 0)},
		{"request too large", msgRequest, u32(0, 0, maxBlock+1)},
		{"request after the piece", msgRequest, u32(0, pieceLength, 1)},
		{"request across the end of the piece", msgRequest, u32(0, pieceLength-10, 11)},
		{"request across the end of the torrent", msgRequest, u32(last-1, 0, tail+1)},
		{"request from the greatest offset", msgRequest, u32(0, most, blockSize)},
		{"cancel, short", msgCancel, u32(0, 0)},
		{"cancel of no piece", msgCancel, u32(last, 0, blockSize)},
		{"piece, empty", msgPiece, nil},
		{"piece, short", msgPiece, u32(0, 0)[:7]},
		{"piece without data", msgPiece, u32(0, 0)},
		{"piece that does not exist", msgPiece, append(u32(last, 0), 1)},
		{"piece of the greatest numbers", msgPiece, append(u32(most, most), 1)},
		{"piece after its end", msgPiece, append(u32(0, pieceLength), 1)},
		{"piece too large", msgPiece, append(u32(0, 0), make([]byte, pieceLength+1)...)},
		{"port, empty", msgPort, nil},
		{"port, short", msgPort, []byte{1}},
		{"port, long", msgPort, []byte{1, 2, 3}},
		{"suggest, short", msgSuggest, []byte{1}},
		{"suggest no piece", msgSuggest, u32(last)},
		{"allowed fast, long", msgAllowedFast, u32(0, 0)},
		{"allowed fast of no piece", msgAllowedFast, u32(most)},
		{"have all with a value", msgHaveAll, []byte{1}},
		{"have none with a value", msgHaveNone, []byte{1}},
		{"reject, short", msgReject, u32(0, 0)},
		{"reject of no piece", msgReject, u32(last, 0, blockSize)},
		{"metadata request of no part", msgExtended, append([]byte{extMetadata}, torrent.Encode(map[string]any{"msg_type": 0, "piece": 1})...)},
	}
	return append(list, oddExtended()...)
}

// oddExtended are the messages of the extension protocol that make no sense,
// whether the metadata are known or not.
func oddExtended() []oddMessage {
	list := []oddMessage{
		{"extended, empty", msgExtended, nil},
		ext("hello, empty", 0, ""),
		ext("hello, cut", 0, "d1:md11:ut_metadatai3e"),
		ext("hello, a list", 0, "le"),
		ext("hello, a text longer than everything", 0, "d1:v9223372036854775807:xe"),
		ext("hello, a number too long", 0, "d1:pi99999999999999999999ee"),
		ext("hello, nested without end", 0, strings.Repeat("l", 100_000)),
		ext("hello, negative port", 0, "d1:pi-1ee"),
		ext("hello, port too large", 0, "d1:pi65536ee"),
		ext("hello, negative size", 0, "d13:metadata_sizei-1ee"),
		ext("hello, the least size", 0, fmt.Sprintf("d13:metadata_sizei%dee", int64(math.MinInt64))),
		ext("hello, negative number", 0, "d1:md11:ut_metadatai-1eee"),
		ext("hello, number too large", 0, "d1:md6:ut_pexi256eee"),
		ext("metadata, empty", extMetadata, ""),
		ext("metadata, not a dictionary", extMetadata, "i0e"),
		ext("metadata, without a part", extMetadata, "d8:msg_typei0ee"),
		ext("metadata, without a type", extMetadata, "d5:piecei0ee"),
		ext("peers, empty", extPex, ""),
		ext("peers, a list", extPex, "le"),
		ext("peers, cut addresses", extPex, "d5:added5:abcdee"),
		ext("peers, cut IPv6 addresses", extPex, "d6:added617:abcdefghijklmnopqe"),
	}
	for _, kind := range []int{0, 1} {
		for _, part := range []int64{-1, math.MinInt64, math.MaxInt64, 1 << 50, 1<<49 + 1, 1<<49 - 1, maxMetadata} {
			list = append(list, ext(fmt.Sprintf("metadata, type %d, part %d", kind, part), extMetadata, fmt.Sprintf("d8:msg_typei%de5:piecei%dee", kind, part), 1, 2, 3))
		}
	}
	return list
}

// lines keeps the log of a session.
type lines struct {
	t    *testing.T
	mu   sync.Mutex
	list []string
}

func (l *lines) add(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.list = append(l.list, fmt.Sprintf(format, args...))
}

func (l *lines) with(text string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, x := range l.list {
		if strings.Contains(x, text) {
			n++
		}
	}
	return n
}

// watched downloads a torrent in a session whose log is kept.
func watched(t *testing.T, link string, data []byte, dest string) (*Session, *lines) {
	t.Helper()
	log := &lines{t: t}
	s := NewSession(t.TempDir(), log.add)
	s.Configure(Config{Port: freePort(t), RatioLimit: -1, Encryption: mse.Disabled, MaxPeers: 200})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	var err error
	if link != "" {
		_, err = s.AddMagnet(link, AddOptions{SavePath: dest})
	} else {
		_, err = s.AddTorrent(data, AddOptions{SavePath: dest})
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, log
}

// TestMalformedMessages: each of these messages costs the peer that sends it
// its connection, and the download ends with the others.
func TestMalformedMessages(t *testing.T) {
	const pieceLength = 32 << 10
	tr := newTracker(t)
	dir := t.TempDir()
	src := content(t, dir, 1_000_000)
	data, err := MakeTorrent(src, pieceLength, []string{tr.url()})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := ParseTorrent(data)
	hash := m.HexHash()
	dest := t.TempDir()
	s, log := watched(t, "", data, dest)
	waitFor(t, "running", func() bool { st, _ := s.Get(hash); return st.State == StateDownloading })
	odd := oddMessages(m.NumPieces(), pieceLength, uint32(m.PieceSize(m.NumPieces()-1)))
	for _, x := range odd {
		p := connect(t, s.Port(), hash, true)
		if strings.HasPrefix(x.name, "metadata request") { // it has to say that it takes the answer
			p.tell(msgExtended, []byte("\x00d1:md11:ut_metadatai3eee"))
		}
		p.tell(x.id, x.body)
		if !p.closed() {
			t.Errorf("%s: still connected", x.name)
		}
		p.Close()
	}
	if n := log.with("malformed message"); n == 0 || n > 20 {
		t.Errorf("%d lines in the log", n)
	}
	// without the Fast Extension, then twice what is only said once
	for _, id := range []int{msgHaveAll, msgHaveNone, msgSuggest, msgAllowedFast, msgReject} {
		p := connect(t, s.Port(), hash, false)
		p.tell(id, make([]byte, messages[id].size))
		if !p.closed() {
			t.Errorf("%s not announced: still connected", messages[id].name)
		}
		p.Close()
	}
	p := connect(t, s.Port(), hash, true)
	p.tell(msgHaveNone)
	p.tell(msgHaveAll)
	if !p.closed() {
		t.Error("everything and nothing: still connected")
	}
	// a length that no message has
	for _, n := range []uint32{maxMessage + 1, math.MaxUint32} {
		p := connect(t, s.Port(), hash, true)
		p.Write(u32(n))
		if !p.closed() {
			t.Errorf("message of %d bytes: still connected", n)
		}
	}

	seed := newSession(t, Config{})
	if _, err := seed.AddTorrent(data, AddOptions{SavePath: dir}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seed", func() bool { st, _ := seed.Get(hash); return st.State == StateSeeding })
	s.Pause(hash) // asks the tracker again
	waitFor(t, "paused", func() bool { st, _ := s.Get(hash); return st.State == StatePaused })
	s.Resume(hash)
	waitFor(t, "download", func() bool { st, _ := s.Get(hash); return st.Done })
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	if n := log.with("unexpected error"); n > 0 {
		t.Errorf("%d unexpected errors: %v", n, log.list)
	}
	if n := log.with("127.0.0.1"); n > 0 {
		t.Errorf("addresses in the log: %v", log.list)
	}
}

// TestMalformedMetadata: the same while the metadata of a magnet link are not
// known.
func TestMalformedMetadata(t *testing.T) {
	tr := newTracker(t)
	dir := t.TempDir()
	src := content(t, dir, 200_000)
	data, err := MakeTorrent(src, 16<<10, []string{tr.url()})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := ParseTorrent(data)
	hash, dest := m.HexHash(), t.TempDir()
	s, log := watched(t, "magnet:?xt=urn:btih:"+hash+"&tr="+url.QueryEscape(tr.url()), nil, dest)
	waitFor(t, "running", func() bool { st, _ := s.Get(hash); return st.State == StateMetadata })
	odd := append(oddExtended(),
		oddMessage{"have, short", msgHave, []byte{1}},
		oddMessage{"request, short", msgRequest, []byte{1}},
		oddMessage{"request of nothing", msgRequest, u32(0, 0, 0)},
		oddMessage{"piece not asked", msgPiece, append(u32(0, 0), 1)},
		oddMessage{"extended, empty", msgExtended, nil})
	for _, x := range odd {
		p := connect(t, s.Port(), hash, true)
		p.tell(x.id, x.body)
		if !p.closed() {
			t.Errorf("%s: still connected", x.name)
		}
		p.Close()
	}
	// it says it has 100 bytes, and gives something else
	for _, x := range []oddMessage{
		ext("too short", extMetadata, "d8:msg_typei1e5:piecei0ee", 1, 2, 3),
		ext("too long", extMetadata, "d8:msg_typei1e5:piecei0ee", make([]byte, blockSize+1)...),
		ext("after the end", extMetadata, "d8:msg_typei1e5:piecei1ee", make([]byte, 100)...),
	} {
		p := connect(t, s.Port(), hash, true)
		p.tell(msgExtended, []byte("\x00d1:md11:ut_metadatai3ee13:metadata_sizei100ee"))
		p.tell(x.id, x.body)
		if !p.closed() {
			t.Errorf("part %s: still connected", x.name)
		}
		p.Close()
	}

	seed := newSession(t, Config{})
	if _, err := seed.AddTorrent(data, AddOptions{SavePath: dir}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seed", func() bool { st, _ := seed.Get(hash); return st.State == StateSeeding })
	s.Pause(hash)
	waitFor(t, "paused", func() bool { st, _ := s.Get(hash); return st.State == StatePaused })
	s.Resume(hash)
	waitFor(t, "download", func() bool { st, _ := s.Get(hash); return st.Done })
	sameFiles(t, src, filepath.Join(dest, "Film (2001)"))
	if n := log.with("unexpected error"); n > 0 {
		t.Errorf("%d unexpected errors: %v", n, log.list)
	}
}

// TestToleratedMessages: what is only late, unknown or too much does not cost
// a peer its connection.
func TestToleratedMessages(t *testing.T) {
	src := content(t, t.TempDir(), 300_000)
	data, err := MakeTorrent(src, 32<<10, []string{newTracker(t).url()})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := ParseTorrent(data)
	hash := m.HexHash()
	s, _ := watched(t, "", data, t.TempDir())
	waitFor(t, "running", func() bool { st, _ := s.Get(hash); return st.State == StateDownloading })
	p := connect(t, s.Port(), hash, true)
	p.tell(msgHaveNone)
	many := torrent.Encode(map[string]any{"added": bytes.Repeat([]byte{8, 8, 8, 8, 1, 1}, pexTooLong+1)})
	for _, x := range []oddMessage{
		{"unknown message", 21, []byte{1, 2, 3}},
		{"unknown message", 255, nil},
		{"request of a piece we do not have", msgRequest, u32(0, 0, blockSize)},
		{"block not asked", msgPiece, append(u32(1, 0), make([]byte, blockSize)...)},
		{"cancel of nothing", msgCancel, u32(0, 0, blockSize)},
		{"port 0", msgPort, []byte{0, 0}},
		ext("hello of others", 0, "d1:md11:ut_metadatai3e6:ut_pexi1e4:testi9999eee1:pi0e13:metadata_sizei0ee"),
		ext("hello, more metadata than we take", 0, fmt.Sprintf("d13:metadata_sizei%dee", maxMetadata+1)),
		ext("hello, followed by something", 0, "de", 1, 2, 3),
		ext("unknown extension", 99, "nothing"),
		ext("metadata, unknown type", extMetadata, "d8:msg_typei9e5:piecei0ee"),
		ext("metadata, late part", extMetadata, "d8:msg_typei1e5:piecei0ee", 1),
		ext("too many peers", extPex, string(many)),
	} {
		p.tell(x.id, x.body)
		p.tell(msgRequest, u32(2, 0, blockSize)) // answered while we are connected
		if m := p.until(msgReject); binary.BigEndian.Uint32(m.payload) != 2 && binary.BigEndian.Uint32(p.until(msgReject).payload) != 2 {
			t.Errorf("%s: %+v", x.name, m)
		}
	}
}

// TestMalformedTorrent: sizes that no torrent has.
func TestMalformedTorrent(t *testing.T) {
	const most = int64(math.MaxInt64)
	file := func(n int64) any { return map[string]any{"length": n, "path": []any{"a"}} }
	for name, info := range map[string]map[string]any{
		"one size":           {"length": most},
		"a sum too large":    {"files": []any{file(most), file(most), file(2)}},
		"a sum that is back": {"files": []any{file(1 << 62), file(1 << 62), file(1 << 62), file(1<<62 + 100)}},
		"negative":           {"files": []any{file(200), file(-100)}},
	} {
		info["name"], info["piece length"], info["pieces"] = "x", int64(16384), make([]byte, 20)
		if m, err := ParseTorrent(torrent.Encode(map[string]any{"info": info})); err == nil {
			t.Errorf("%s: accepted, %d bytes", name, m.Length)
		}
	}
}

// TestUnexpectedErrors: as a last resort, an error in what a peer sent costs
// this peer, or this torrent, and is one line in the log.
func TestUnexpectedErrors(t *testing.T) {
	src := content(t, t.TempDir(), 300_000)
	data, _ := MakeTorrent(src, 32<<10, []string{newTracker(t).url()})
	m, _ := ParseTorrent(data)
	log := &lines{t: t}
	s := NewSession(t.TempDir(), log.add)
	r := newRunner(s, &Torrent{hash: m.Hash, name: "Film", savePath: t.TempDir(), meta: m, placed: true})
	if err := r.init(m); err != nil {
		t.Fatal(err)
	}
	add := func() *peer {
		c, other := net.Pipe()
		t.Cleanup(func() { c.Close(); other.Close() })
		p := newPeer(r, c, "10.0.0.1:1", hello{fast: true, ext: true}, true)
		p.have = newBitfield(m.NumPieces())
		r.peers[p] = true
		return p
	}
	bad, good := add(), add()
	avail := r.avail
	r.avail = nil // the counts of the pieces are lost: a bug
	r.guard(event{p: bad, m: message{id: msgHave, payload: u32(1)}})
	r.avail = avail
	if r.peers[bad] || !r.peers[good] {
		t.Errorf("%d peers left", len(r.peers))
	}
	if n := log.with("peer dropped, unexpected error: runtime error: index out of range [1] with length 0 (runner.go:"); n != 1 {
		t.Errorf("log: %v", log.list)
	}
	r.guard(event{p: good, m: message{id: msgHave, payload: u32(1)}})
	if !good.have.has(1) {
		t.Error("the others stopped")
	}

	// the loop of a torrent
	broken := *m
	broken.Length = 0 // the last piece has a negative size: a bug
	x := newSession(t, Config{})
	x.mu.Lock()
	x.torrents[m.Hash] = &Torrent{hash: m.Hash, name: "Film", savePath: filepath.Dir(src), meta: &broken, placed: true, public: true}
	x.mu.Unlock()
	x.wakeUp()
	waitFor(t, "its error", func() bool { st, _ := x.Get(m.HexHash()); return st.State == StateError })
	if st, _ := x.Get(m.HexHash()); st.Error != errUnexpected.Error() {
		t.Errorf("%+v", st)
	}

	// a packet
	syn, _ := hex.DecodeString("410012340000000000000000000100000001")
	u := &udpPort{s: s, utp: &utp.Socket{}} // never opened
	u.take(append(syn, 0, 0), netip.MustParseAddrPort("10.0.0.1:1"))
	if n := log.with("packet left out, unexpected error"); n != 1 {
		t.Errorf("log: %v", log.list)
	}
}

// TestOddityLimit: whatever the others send, the log stays readable.
func TestOddityLimit(t *testing.T) {
	log := &lines{t: t}
	s := NewSession(t.TempDir(), log.add)
	for range 1000 {
		s.oddity("x")
	}
	s.oddAt = time.Now().Add(-2 * time.Minute)
	s.oddity("y")
	if x, y := log.with("x"), log.with("y"); x != 20 || y != 1 {
		t.Errorf("%d and %d lines", x, y)
	}
}
