package dht

import (
	"bytes"
	"crypto/rand"
	"hash/crc32"
	"math/bits"
	"net/netip"
)

// ID is the identifier of a node, or an info-hash: both live in the same
// space, where the distance of two identifiers is their XOR.
type ID [20]byte

func randomID() (id ID) {
	_, _ = rand.Read(id[:])
	return id
}

// closer reports whether a is closer to target than b.
func closer(target, a, b ID) bool {
	for i := range target {
		if x, y := a[i]^target[i], b[i]^target[i]; x != y {
			return x < y
		}
	}
	return false
}

// prefix is the number of leading bits two identifiers share (160: equal).
func prefix(a, b ID) int {
	for i := range a {
		if x := a[i] ^ b[i]; x != 0 {
			return i*8 + bits.LeadingZeros8(x)
		}
	}
	return len(a) * 8
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// secureCRC is the start of the identifiers that BEP 42 allows to the
// address ip, for the random number r (0 to 7).
func secureCRC(ip netip.Addr, r byte) uint32 {
	var b []byte
	if ip = ip.Unmap(); ip.Is4() {
		a := ip.As4()
		b = []byte{a[0] & 0x03, a[1] & 0x0f, a[2] & 0x3f, a[3]}
	} else {
		a := ip.As16()
		mask := [8]byte{0x01, 0x03, 0x07, 0x0f, 0x1f, 0x3f, 0x7f, 0xff}
		b = make([]byte, 8)
		for i := range b {
			b[i] = a[i] & mask[i]
		}
	}
	b[0] |= r << 5
	return crc32.Checksum(b, castagnoli)
}

// secureID makes an identifier bound to the address ip (BEP 42): the other
// nodes trust it more, and nobody can choose a place in the network at will.
func secureID(ip netip.Addr) ID {
	id := randomID()
	c := secureCRC(ip, id[19]&7)
	id[0], id[1] = byte(c>>24), byte(c>>16)
	id[2] = byte(c>>8)&0xf8 | id[2]&7
	return id
}

// secure reports whether id is one that BEP 42 allows to ip. The addresses
// of a local network are exempt.
func secure(id ID, ip netip.Addr) bool {
	if local(ip) {
		return true
	}
	c := secureCRC(ip, id[19]&7)
	return bytes.Equal(id[:2], []byte{byte(c >> 24), byte(c >> 16)}) && id[2]&0xf8 == byte(c>>8)&0xf8
}

func local(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}
