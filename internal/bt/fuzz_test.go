package bt

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"

	"cinearr/internal/torrent"
)

// Random contents: "make fuzz" searches for new ones, the tests replay those
// below.

// deafConn is a connection where nobody answers.
type deafConn struct{ net.Conn }

func (deafConn) Close() error         { return nil }
func (deafConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 6881} }

// loose is the loop of a torrent without its goroutines: known tells whether
// its metadata are, all whether it has every piece.
func loose(t testing.TB, dir string, m *Meta, known, all bool) *runner {
	s := NewSession(dir, func(string, ...any) {})
	x := &Torrent{hash: m.Hash, name: "Film", savePath: dir, public: true, placed: true}
	r := newRunner(s, x)
	r.dialing = 1000 // enough calls in progress: no address is called
	if known {
		x.meta, r.meta = m, m
		r.have, r.avail = newBitfield(m.NumPieces()), make([]int, m.NumPieces())
		if all {
			r.have = fullBitfield(m.NumPieces())
		} else {
			r.have.set(1)
		}
		r.haveN = r.have.count(m.NumPieces())
		r.seed = all
		r.st.Store(newStorage(dir, m))
	}
	go func() { // the writer
		for range r.writes {
		}
	}()
	t.Cleanup(func() { close(r.writes); r.cancel() })
	return r
}

// FuzzMessages: no message makes the loop fail, nor its counts wrong.
func FuzzMessages(f *testing.F) {
	m := fuzzMeta(f)
	add := func(flags byte, list ...oddMessage) {
		b := []byte{flags}
		for _, x := range list {
			b = append(b, frame(byte(x.id), x.body)...)
		}
		f.Add(b)
	}
	usual := []oddMessage{{"", msgBitfield, fullBitfield(m.NumPieces())}, {"", msgUnchoke, nil}, {"", msgPiece, append(u32(0, 0), make([]byte, blockSize)...)},
		{"", msgInterested, nil}, {"", msgRequest, u32(1, 0, blockSize)}, {"", msgReject, u32(0, blockSize, blockSize)}, {"", msgCancel, u32(1, 0, blockSize)},
		ext("", 0, "d1:md11:ut_metadatai3e6:ut_pexi1ee1:pi6881e13:metadata_sizei100ee"), ext("", extMetadata, "d8:msg_typei0e5:piecei0ee"),
		ext("", extMetadata, "d8:msg_typei1e5:piecei0ee", make([]byte, 100)...), ext("", extPex, "d5:added6:\x08\x08\x08\x08\x01\x01e"), {"", msgPort, []byte{1, 1}}}
	for flags := range byte(8) {
		add(flags, usual...)
		add(flags, oddMessage{"", msgHaveAll, nil}, oddMessage{"", msgAllowedFast, u32(0)}, oddMessage{"", msgSuggest, u32(2)}, oddMessage{"", msgHaveNone, nil})
	}
	for _, x := range oddMessages(m.NumPieces(), uint32(m.PieceLength), uint32(m.PieceSize(m.NumPieces()-1))) {
		if len(x.body) < 1000 {
			add(1, x)
			add(2, x, usual[0])
		}
	}
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) == 0 {
			return
		}
		flags, in := b[0], bytes.NewReader(b[1:])
		r := loose(t, dir, m, flags&1 != 0, flags&4 != 0)
		var p *peer
		var buf [4]byte
		for i := range 300 {
			x, err := readMessage(in, &buf)
			if err != nil {
				return
			}
			if p == nil || !r.peers[p] {
				p = newPeer(r, deafConn{}, "192.0.2.1:6881", hello{ext: true, fast: flags&2 != 0}, false)
				if r.meta != nil {
					p.have = newBitfield(m.NumPieces())
				}
				r.peers[p] = true
			}
			r.handle(event{p: p, m: x})
			if i%10 == 0 {
				r.tick()
			}
			sound(t, r)
		}
	})
}

// sound checks the counts of the loop.
func sound(t *testing.T, r *runner) {
	t.Helper()
	if r.meta == nil {
		return
	}
	for i, n := range r.avail {
		have := 0
		for p := range r.peers {
			if p.have.has(i) {
				have++
			}
		}
		if n != have {
			t.Fatalf("piece %d: %d peers counted, %d have it", i, n, have)
		}
	}
	asked := map[blockKey]int{}
	for p := range r.peers {
		if p.haveN != p.have.count(r.meta.NumPieces()) {
			t.Fatalf("%d pieces counted, %d there", p.haveN, p.have.count(r.meta.NumPieces()))
		}
		for k := range p.pending {
			asked[k]++
		}
	}
	for _, part := range r.pieces {
		left := 0
		for b, got := range part.got {
			if int(part.asked[b]) != asked[blockKey{part.index, b * blockSize}] {
				t.Fatalf("block %d of piece %d: asked %d times, %d wait", b, part.index, part.asked[b], asked[blockKey{part.index, b * blockSize}])
			}
			if !got {
				left++
			}
		}
		if left != part.left {
			t.Fatalf("piece %d: %d blocks left, %d counted", part.index, left, part.left)
		}
	}
}

// fuzzMeta is a torrent of five pieces of 32 KiB, the last one cut.
func fuzzMeta(t testing.TB) *Meta {
	info := map[string]any{"name": "Film", "piece length": int64(32 << 10), "pieces": make([]byte, 5*20),
		"files": []any{map[string]any{"length": int64(100_000), "path": []any{"a.mkv"}}, map[string]any{"length": int64(40_000), "path": []any{"b.srt"}}}}
	m, err := ParseTorrent(torrent.Encode(map[string]any{"info": info}))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// FuzzTorrentFile: a .torrent is refused, or its files follow each other
// without a hole.
func FuzzTorrentFile(f *testing.F) {
	f.Add(fuzzMeta(f).TorrentFile())
	f.Add([]byte("d4:infod6:lengthi9223372036854775807e4:name1:x12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"))
	f.Add([]byte("d4:infod5:filesld6:lengthi4611686018427387904e4:pathl1:aeed6:lengthi4611686018427387904e4:pathl1:beee4:name1:x12:piece lengthi1e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := ParseTorrent(b)
		if err != nil {
			return
		}
		var sum int64
		for _, x := range m.Files {
			if x.Length < 0 || x.Offset != sum {
				t.Fatalf("%+v at %d", x, sum)
			}
			sum += x.Length
		}
		if sum != m.Length || m.Length <= 0 {
			t.Fatalf("%d bytes, %d in the files", m.Length, sum)
		}
		for i := range min(m.NumPieces(), 50) {
			n := m.PieceSize(i)
			var got int64
			for _, x := range m.ranges(int64(i)*m.PieceLength, n) {
				if x.offset < 0 || x.length <= 0 || x.offset+x.length > m.Files[x.file].Length {
					t.Fatalf("piece %d: %+v", i, x)
				}
				got += x.length
			}
			if n <= 0 || got != n {
				t.Fatalf("piece %d: %d bytes of %d", i, got, n)
			}
		}
		if again, err := ParseTorrent(m.TorrentFile()); err != nil || again.Hash != m.Hash {
			t.Fatal("not read again: ", err)
		}
	})
}

// FuzzReadMessage: a message has the length it tells, and never more than the
// limit.
func FuzzReadMessage(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0})
	f.Add(frame(msgHave, u32(1)))
	f.Add(u32(maxMessage + 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		var buf [4]byte
		m, err := readMessage(bytes.NewReader(b), &buf)
		if err == nil && m.id >= 0 && len(m.payload)+1 != int(binary.BigEndian.Uint32(b)) || len(m.payload) > maxMessage {
			t.Fatalf("%d bytes", len(m.payload))
		}
	})
}

// FuzzCompactPeers reads the addresses given by a tracker or by a peer.
func FuzzCompactPeers(f *testing.F) {
	f.Add([]byte{127, 0, 0, 1, 1, 1}, false)
	f.Fuzz(func(t *testing.T, b []byte, v6 bool) {
		n := 4
		if v6 {
			n = 16
		}
		for _, a := range compactPeers(b, n) {
			if _, _, err := net.SplitHostPort(a); err != nil {
				t.Fatal(err)
			}
		}
	})
}
