// Package mse encrypts the connections between BitTorrent clients (Message
// Stream Encryption, also called protocol encryption): a Diffie-Hellman
// exchange, then RC4, with the info-hash of the torrent as shared secret.
//
// It keeps some networks from recognising and slowing BitTorrent, and
// reaches the clients that ask for it. It is no protection against someone
// who knows the torrent, and it does not hide the IP address.
package mse

import (
	"bytes"
	"crypto/rand"
	"crypto/rc4"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"time"
)

// Policy is what the user chose.
type Policy int

// The policies.
const (
	Preferred Policy = iota // encrypted when the other client can
	Required                // encrypted, or no connection
	Disabled                // never encrypted
)

const (
	plain     = 1 // methods of the exchange
	encrypted = 2

	keyLen = 96  // bytes of a public key
	maxPad = 512 // random bytes that hide the size of the messages

	header = "\x13BitTorrent protocol"
)

// Timeout bounds the exchange, whatever the other side does.
var Timeout = 10 * time.Second

var (
	errRefused = errors.New("connection refused by the encryption setting")
	errFormat  = errors.New("not an encrypted BitTorrent connection")

	prime, _ = new(big.Int).SetString("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A63A36210000000000090563", 16)
	two      = big.NewInt(2)
	verify   = make([]byte, 8)
)

func hash(parts ...[]byte) []byte {
	h := sha1.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// stream is one direction of the connection. The first kilobyte of RC4,
// which leaks its key, is left out.
func stream(name string, secret, key []byte) *rc4.Cipher {
	c, _ := rc4.NewCipher(hash([]byte(name), secret, key))
	var drop [1024]byte
	c.XORKeyStream(drop[:], drop[:])
	return c
}

// exchange is our half of the Diffie-Hellman exchange.
type exchange struct{ private *big.Int }

func newExchange() (exchange, []byte, error) {
	b := make([]byte, 20+2)
	if _, err := rand.Read(b); err != nil {
		return exchange{}, nil, err
	}
	x := exchange{new(big.Int).SetBytes(b[:20])}
	pad := make([]byte, int(binary.BigEndian.Uint16(b[20:]))%(maxPad+1))
	_, _ = rand.Read(pad)
	public := new(big.Int).Exp(two, x.private, prime).FillBytes(make([]byte, keyLen))
	return x, append(public, pad...), nil
}

func (x exchange) secret(public []byte) ([]byte, error) {
	y := new(big.Int).SetBytes(public)
	if y.Cmp(two) < 0 || y.Cmp(new(big.Int).Sub(prime, two)) > 0 {
		return nil, errFormat // a key that would give a known secret
	}
	return new(big.Int).Exp(y, x.private, prime).FillBytes(make([]byte, keyLen)), nil
}

// skipTo reads until the bytes mark, hidden after some random ones.
func skipTo(r io.Reader, mark []byte) error {
	window := make([]byte, 0, maxPad+len(mark))
	for len(window) < cap(window) {
		// never more than what is needed: the rest belongs to what follows
		n := len(window) + 1
		if len(window) < len(mark) {
			n = len(mark)
		}
		start := len(window)
		window = window[:n]
		if _, err := io.ReadFull(r, window[start:]); err != nil {
			return err
		}
		if bytes.HasSuffix(window, mark) {
			return nil
		}
	}
	return errFormat
}

// conn is a connection once the exchange is over.
type conn struct {
	net.Conn
	r   io.Reader
	in  *rc4.Cipher // nil: in clear
	out *rc4.Cipher
}

func (c *conn) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if c.in != nil {
		c.in.XORKeyStream(b[:n], b[:n])
	}
	return n, err
}

// Write is called by one goroutine at a time, as the writer of a peer.
func (c *conn) Write(b []byte) (int, error) {
	if c.out == nil {
		return c.Conn.Write(b)
	}
	e := make([]byte, len(b))
	c.out.XORKeyStream(e, b)
	return c.Conn.Write(e)
}

// Encrypted reports whether the connection is encrypted.
func Encrypted(c net.Conn) bool {
	x, ok := c.(*conn)
	return ok && x.in != nil
}

// Client encrypts a connection we opened, for the torrent key.
func Client(c net.Conn, key [20]byte) (net.Conn, error) {
	_ = c.SetDeadline(time.Now().Add(Timeout))
	defer c.SetDeadline(time.Time{})
	x, first, err := newExchange()
	if err != nil {
		return nil, err
	}
	if _, err := c.Write(first); err != nil {
		return nil, err
	}
	public := make([]byte, keyLen)
	if _, err := io.ReadFull(c, public); err != nil {
		return nil, err
	}
	secret, err := x.secret(public)
	if err != nil {
		return nil, err
	}
	out, in := stream("keyA", secret, key[:]), stream("keyB", secret, key[:])
	who := hash([]byte("req2"), key[:])
	for i, b := range hash([]byte("req3"), secret) {
		who[i] ^= b
	}
	// check value, methods we take, no padding, no first message
	ask := binary.BigEndian.AppendUint32(append([]byte(nil), verify...), encrypted)
	ask = append(ask, 0, 0, 0, 0)
	out.XORKeyStream(ask, ask)
	if _, err := c.Write(append(append(hash([]byte("req1"), secret), who...), ask...)); err != nil {
		return nil, err
	}
	// their check value, after their random bytes
	mark := make([]byte, len(verify))
	in.XORKeyStream(mark, verify)
	if err := skipTo(c, mark); err != nil {
		return nil, err
	}
	answer := make([]byte, 6)
	if _, err := io.ReadFull(c, answer); err != nil {
		return nil, err
	}
	in.XORKeyStream(answer, answer)
	pad := int(binary.BigEndian.Uint16(answer[4:]))
	if binary.BigEndian.Uint32(answer) != encrypted || pad > maxPad {
		return nil, errFormat
	}
	if err := discard(c, in, pad); err != nil {
		return nil, err
	}
	return &conn{Conn: c, r: c, in: in, out: out}, nil
}

func discard(r io.Reader, in *rc4.Cipher, n int) error {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	in.XORKeyStream(b, b)
	return err
}

// Server recognises a connection received, encrypted or not. keys gives the
// torrents it can be for.
func Server(c net.Conn, policy Policy, keys func() [][20]byte) (net.Conn, error) {
	_ = c.SetDeadline(time.Now().Add(Timeout))
	defer c.SetDeadline(time.Time{})
	first := make([]byte, len(header))
	if _, err := io.ReadFull(c, first); err != nil {
		return nil, err
	}
	if string(first) == header {
		if policy == Required {
			return nil, errRefused
		}
		return &conn{Conn: c, r: io.MultiReader(bytes.NewReader(first), c)}, nil
	}
	if policy == Disabled {
		return nil, errRefused
	}
	public := append(first, make([]byte, keyLen-len(first))...)
	if _, err := io.ReadFull(c, public[len(first):]); err != nil {
		return nil, err
	}
	x, ours, err := newExchange()
	if err != nil {
		return nil, err
	}
	secret, err := x.secret(public)
	if err != nil {
		return nil, err
	}
	if _, err := c.Write(ours); err != nil {
		return nil, err
	}
	if err := skipTo(c, hash([]byte("req1"), secret)); err != nil {
		return nil, err
	}
	who := make([]byte, sha1.Size)
	if _, err := io.ReadFull(c, who); err != nil {
		return nil, err
	}
	for i, b := range hash([]byte("req3"), secret) {
		who[i] ^= b
	}
	var key []byte
	for _, k := range keys() {
		if bytes.Equal(hash([]byte("req2"), k[:]), who) {
			key = k[:]
		}
	}
	if key == nil {
		return nil, errors.New("unknown torrent")
	}
	in, out := stream("keyA", secret, key), stream("keyB", secret, key)
	ask := make([]byte, len(verify)+4+2)
	if _, err := io.ReadFull(c, ask); err != nil {
		return nil, err
	}
	in.XORKeyStream(ask, ask)
	methods, pad := binary.BigEndian.Uint32(ask[8:]), int(binary.BigEndian.Uint16(ask[12:]))
	if !bytes.Equal(ask[:8], verify) || pad > maxPad {
		return nil, errFormat
	}
	if err := discard(c, in, pad); err != nil {
		return nil, err
	}
	size := make([]byte, 2)
	if _, err := io.ReadFull(c, size); err != nil {
		return nil, err
	}
	in.XORKeyStream(size, size)
	// their first message, sent with the exchange: the BitTorrent handshake
	begin := make([]byte, binary.BigEndian.Uint16(size))
	if len(begin) > 4096 {
		return nil, errFormat
	}
	if _, err := io.ReadFull(c, begin); err != nil {
		return nil, err
	}
	method := uint32(encrypted)
	if methods&encrypted == 0 {
		if method = plain; methods&plain == 0 || policy == Required {
			return nil, errRefused
		}
	}
	answer := append(binary.BigEndian.AppendUint32(append([]byte(nil), verify...), method), 0, 0)
	out.XORKeyStream(answer, answer)
	if _, err := c.Write(answer); err != nil {
		return nil, err
	}
	if method == plain {
		in.XORKeyStream(begin, begin)
		return &conn{Conn: c, r: io.MultiReader(bytes.NewReader(begin), c)}, nil
	}
	return &conn{Conn: c, r: io.MultiReader(bytes.NewReader(begin), c), in: in, out: out}, nil
}
