package mse

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

// FuzzExchange: once the keys are exchanged, whatever the other side writes,
// encrypted as it should, the connection is taken or refused.
func FuzzExchange(f *testing.F) {
	part := func(methods uint32, pad uint16, rest ...byte) []byte {
		b := binary.BigEndian.AppendUint32(append([]byte(nil), verify...), methods)
		return append(binary.BigEndian.AppendUint16(b, pad), rest...)
	}
	for _, server := range []bool{true, false} {
		for _, b := range [][]byte{part(encrypted, 0, 0, 0), part(plain, 0, 0, 1, 'x'), part(0, 0, 0, 0), part(encrypted, maxPad+1), part(encrypted, 0xFFFF),
			part(encrypted, 0, 0xFF, 0xFF), part(encrypted, 0, 0x10, 0x01), part(encrypted, 2, 1, 2, 0, 0), {}, make([]byte, 700)} {
			f.Add(b, server)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, server bool) {
		ours, theirs := net.Pipe()
		defer theirs.Close()
		go func() { // the other side
			defer theirs.Close()
			x, public, err := newExchange()
			if err != nil {
				return
			}
			go func() { _, _ = theirs.Write(public) }()
			got := make([]byte, keyLen)
			if _, err := io.ReadFull(theirs, got); err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, theirs) }()
			secret, err := x.secret(got)
			if err != nil {
				return
			}
			name := "keyB"
			if server {
				name = "keyA"
				who := hash([]byte("req2"), key[:])
				for i, c := range hash([]byte("req3"), secret) {
					who[i] ^= c
				}
				_, _ = theirs.Write(append(hash([]byte("req1"), secret), who...))
			}
			out := make([]byte, len(b))
			stream(name, secret, key[:]).XORKeyStream(out, b)
			_, _ = theirs.Write(out)
		}()
		old := time.Now()
		var c net.Conn
		var err error
		if server {
			c, err = Server(ours, Preferred, func() [][20]byte { return [][20]byte{key} })
		} else {
			c, err = Client(ours, key)
		}
		if err == nil {
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			_, _ = io.Copy(io.Discard, c)
		}
		ours.Close()
		if d := time.Since(old); d > 5*time.Second {
			t.Fatal("too long: ", d)
		}
	})
}
