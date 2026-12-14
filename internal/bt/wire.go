package bt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Messages of the peer wire protocol (BEP 3, BEP 10).
const (
	msgChoke         = 0
	msgUnchoke       = 1
	msgInterested    = 2
	msgNotInterested = 3
	msgHave          = 4
	msgBitfield      = 5
	msgRequest       = 6
	msgPiece         = 7
	msgCancel        = 8
	msgExtended      = 20
)

// blockSize is the size of the blocks asked to the peers.
const blockSize = 16 << 10

// maxMessage bounds a message from a peer (a block and its header, or the
// bitfield of a big torrent).
const maxMessage = 1<<20 + 64

const protocol = "BitTorrent protocol"

// handshake sends ours and reads the peer's. The hash is the torrent's
// when we call the peer; for an incoming connection it is read first and
// lookup tells whether the torrent is one of ours.
func handshake(c net.Conn, hash *[20]byte, peerID [20]byte, lookup func([20]byte) bool) (theirID [20]byte, ext bool, err error) {
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	defer c.SetDeadline(time.Time{})
	send := func(h [20]byte) error {
		var b bytes.Buffer
		b.WriteByte(byte(len(protocol)))
		b.WriteString(protocol)
		reserved := [8]byte{}
		reserved[5] |= 0x10 // extension protocol
		b.Write(reserved[:])
		b.Write(h[:])
		b.Write(peerID[:])
		_, err := c.Write(b.Bytes())
		return err
	}
	if hash != nil {
		if err = send(*hash); err != nil {
			return
		}
	}
	var head [68]byte
	if _, err = io.ReadFull(c, head[:]); err != nil {
		return
	}
	if head[0] != byte(len(protocol)) || string(head[1:20]) != protocol {
		err = errors.New("not a BitTorrent peer")
		return
	}
	ext = head[25]&0x10 != 0
	var theirHash [20]byte
	copy(theirHash[:], head[28:48])
	copy(theirID[:], head[48:68])
	if hash != nil {
		if theirHash != *hash {
			err = errors.New("peer answered for another torrent")
		}
		return
	}
	if !lookup(theirHash) {
		err = errors.New("unknown torrent")
		return
	}
	err = send(theirHash)
	return
}

// message is a message of a peer (id < 0: keep-alive).
type message struct {
	id      int
	payload []byte
}

func readMessage(r io.Reader, buf *[4]byte) (message, error) {
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return message{}, err
	}
	n := binary.BigEndian.Uint32(buf[:])
	if n == 0 {
		return message{id: -1}, nil
	}
	if n > maxMessage {
		return message{}, fmt.Errorf("message too long (%d bytes)", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return message{}, err
	}
	return message{id: int(b[0]), payload: b[1:]}, nil
}

// frame builds a message to send.
func frame(id byte, payload ...[]byte) []byte {
	n := 1
	for _, p := range payload {
		n += len(p)
	}
	b := make([]byte, 4, 4+n)
	binary.BigEndian.PutUint32(b, uint32(n))
	b = append(b, id)
	for _, p := range payload {
		b = append(b, p...)
	}
	return b
}

func u32(v ...uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.BigEndian.PutUint32(b[4*i:], x)
	}
	return b
}

// bitfield is a set of pieces.
type bitfield []byte

func newBitfield(n int) bitfield { return make(bitfield, (n+7)/8) }

func (b bitfield) has(i int) bool {
	return i >= 0 && i/8 < len(b) && b[i/8]&(0x80>>(i%8)) != 0
}

func (b bitfield) set(i int) {
	if i >= 0 && i/8 < len(b) {
		b[i/8] |= 0x80 >> (i % 8)
	}
}

func (b bitfield) unset(i int) {
	if i >= 0 && i/8 < len(b) {
		b[i/8] &^= 0x80 >> (i % 8)
	}
}

func (b bitfield) count(n int) int {
	c := 0
	for i := 0; i < n; i++ {
		if b.has(i) {
			c++
		}
	}
	return c
}
