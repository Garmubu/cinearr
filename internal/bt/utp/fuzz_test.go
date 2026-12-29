package utp

import (
	"net/netip"
	"testing"
	"time"
)

// FuzzPackets: whatever packets come, in any order, each connection goes on or
// ends, and its counts stay right.
func FuzzPackets(f *testing.F) {
	from := netip.MustParseAddrPort("192.0.2.1:6881")
	syn := header{kind: typeSyn, id: 7, seq: 1, window: 1 << 20}
	pack := func(list ...[]byte) (out []byte) {
		for _, p := range list {
			out = append(append(out, byte(len(p))), p...)
		}
		return out
	}
	data := func(seq uint16, b string) []byte {
		return append(header{kind: typeData, id: 8, seq: seq, window: 1 << 20}.append(nil), b...)
	}
	sack := header{kind: typeState, id: 8, seq: 2, sack: []byte{0xFF, 0xFF, 0xFF, 0xFF}}.append(nil)
	f.Add(pack(syn.append(nil), data(2, "abc"), data(4, "ghi"), data(3, "def"), sack))
	f.Add(pack(syn.append(nil), header{kind: typeFin, id: 8, seq: 2}.append(nil), header{kind: typeReset, id: 8}.append(nil)))
	f.Add(pack(syn.append(nil), []byte{1, 1, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 1}))
	f.Add(pack([]byte{0x41}, nil, make([]byte, 20)))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := New(func([]byte, netip.AddrPort) error { return nil })
		defer s.Close()
		s.Handle(syn.append(nil), from)
		x, err := s.Accept()
		if err != nil {
			t.Fatal(err)
		}
		c := x.(*Conn)
		_ = c.SetDeadline(time.Now()) // nothing waits
		for range 6 {
			_, _ = c.Write(make([]byte, 3000)) // something to acknowledge
		}
		first := c.first
		for i := 0; len(b) > 0 && i < 300; i++ {
			n := min(int(b[0]), len(b)-1)
			p := b[1 : 1+n]
			b = b[1+n:]
			if len(p) > headerLen && p[1]&2 != 0 { // near what we sent
				p = append([]byte{}, p...)
				p[18], p[19] = byte((first+uint16(p[19]%16))>>8), byte(first+uint16(p[19]%16))
			}
			s.Handle(p, from)
			c.tick(time.Now().Add(time.Duration(i) * time.Second / 4))
			c.mu.Lock()
			flight, lost, queued := 0, 0, 0
			for j, p := range c.out {
				queued += len(p.data)
				if j < c.sent && !p.got && !p.lost {
					flight += len(p.data)
				}
				if p.lost {
					lost++
				}
			}
			if c.inFlight != flight || c.lost != lost || c.queued != queued || c.sent > len(c.out) {
				t.Errorf("%d bytes on the way, %d counted; %d lost, %d counted; %d waiting, %d counted", flight, c.inFlight, lost, c.lost, queued, c.queued)
			}
			if c.inBytes < 0 || c.aheadBytes < 0 || c.inBytes+c.aheadBytes > recvMax+maxData {
				t.Errorf("%d and %d bytes received", c.inBytes, c.aheadBytes)
			}
			c.mu.Unlock()
		}
	})
}
