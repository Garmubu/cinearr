package portmap

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// NAT-PMP (RFC 6886) and PCP (RFC 6887), its successor: short UDP messages
// to the router. The router chooses the number itself when the one asked is
// taken, and never gives a port that belongs to another.

const (
	methodPMP = "NAT-PMP"
	methodPCP = "PCP"
)

var errVersion = errors.New("not offered by the router")

// ask sends a message to the router until it answers, a few seconds at most.
func ask(ctx context.Context, n Network, at link, message []byte, valid func([]byte) bool) ([]byte, error) {
	conn, err := net.DialUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(at.client, 0)),
		net.UDPAddrFromAddrPort(netip.AddrPortFrom(at.router, n.PMP))) // connected: only the router is heard
	if err != nil {
		return nil, errSilent
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })()
	buf := make([]byte, 64<<10) // Windows gives an error for a packet longer than that
	for wait := 250 * time.Millisecond; wait <= 2*time.Second; wait *= 2 {
		if _, err := conn.Write(message); err != nil {
			return nil, errSilent
		}
		for until := time.Now().Add(wait); ; {
			_ = conn.SetReadDeadline(until)
			if ctx.Err() != nil {
				return nil, errSilent
			}
			size, err := conn.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() && ctx.Err() == nil {
					break // once more
				}
				return nil, errSilent // nothing listens there
			}
			if valid(buf[:size]) {
				return buf[:size], nil
			}
		}
	}
	return nil, errSilent
}

// pair opens the ports wanted one after the other until they have the same
// number: one asks for a port and gives the number granted.
func pair(want Ports, numbers []int, one func(protocol string, inside, outside int) (granted, error), withdraw func(protocol string, inside int)) (granted, error) {
	// the number granted instead of another one is tried before the rest
	for tries := 0; tries < 6 && len(numbers) > 0; tries++ {
		n := numbers[0]
		numbers = numbers[1:]
		var out granted
		err := want.each(func(protocol string, inside int) error {
			g, err := one(protocol, inside, n)
			if err != nil {
				return err
			}
			if out.outside != 0 && g.outside != out.outside {
				numbers = append([]int{g.outside}, numbers...)
				return errTaken
			}
			n = g.outside
			if out.outside == 0 || g.lease < out.lease {
				out = g
			}
			return nil
		})
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, errSilent) { // a router that no longer answers would not hear it
			_ = want.each(func(protocol string, inside int) error { withdraw(protocol, inside); return nil })
		}
		if !errors.Is(err, errTaken) {
			return granted{}, err
		}
	}
	return granted{}, errTaken
}

// ---------------------------------------------------------------------------
// NAT-PMP

type natpmp struct {
	m  *Mapper
	at link
}

func (*natpmp) name() string { return methodPMP }

func (x *natpmp) opening(protocol string, inside, outside int) opening {
	return opening{Method: methodPMP, Router: x.at.router, Client: x.at.client, Protocol: protocol, Inside: inside, Outside: outside}
}

func (x *natpmp) open(ctx context.Context, want Ports, numbers []int) (granted, error) {
	a, err := x.exchange(ctx, []byte{0, 0}, 12)
	if err != nil {
		return granted{}, err
	}
	public := isPublic(netip.AddrFrom4([4]byte(a[8:12])))
	return pair(want, numbers, func(protocol string, inside, outside int) (granted, error) {
		x.m.note(x.opening(protocol, inside, outside))
		g, err := x.ask(ctx, protocol, inside, outside, lease)
		if err != nil {
			return granted{}, err
		}
		x.m.note(x.opening(protocol, inside, g.outside))
		g.public = public
		return g, nil
	}, func(protocol string, inside int) {
		if o := x.opening(protocol, inside, 0); x.remove(ctx, o) == nil {
			x.m.forget(o)
		}
	})
}

// ask opens a port, or closes it when d is 0.
func (x *natpmp) ask(ctx context.Context, protocol string, inside, outside int, d time.Duration) (granted, error) {
	message := make([]byte, 12)
	message[1] = 1
	if protocol == "TCP" {
		message[1] = 2
	}
	binary.BigEndian.PutUint16(message[4:], uint16(inside))
	binary.BigEndian.PutUint16(message[6:], uint16(outside))
	binary.BigEndian.PutUint32(message[8:], uint32(d.Seconds()))
	a, err := x.exchange(ctx, message, 16)
	if err != nil {
		return granted{}, err
	}
	g := granted{outside: int(binary.BigEndian.Uint16(a[10:])), lease: seconds(a[12:])}
	if d > 0 && (g.outside == 0 || g.lease == 0) {
		return granted{}, errAnswer
	}
	return g, nil
}

// exchange sends a message and checks what answers it.
func (x *natpmp) exchange(ctx context.Context, message []byte, size int) ([]byte, error) {
	a, err := ask(ctx, x.m.net, x.at, message, func(b []byte) bool {
		return len(b) >= 4 && (b[0] != 0 || b[1] == 128+message[1] &&
			(len(message) < 12 || len(b) < size || bytes.Equal(b[8:10], message[4:6])))
	})
	if err != nil {
		return nil, err
	}
	switch code := binary.BigEndian.Uint16(a[2:]); {
	case a[0] != 0 || code == 1: // it speaks PCP
		return nil, errVersion
	case code != 0:
		return nil, fmt.Errorf("refused (code %d)", code)
	case len(a) < size:
		return nil, errAnswer
	}
	return a, nil
}

func (x *natpmp) remove(ctx context.Context, o opening) error {
	_, err := x.ask(ctx, o.Protocol, o.Inside, 0, 0)
	return err
}

// seconds is the time a router grants; a day at most is believed.
func seconds(b []byte) time.Duration {
	return min(time.Duration(binary.BigEndian.Uint32(b))*time.Second, 24*time.Hour)
}

// ---------------------------------------------------------------------------
// PCP

type pcp struct {
	m  *Mapper
	at link
}

func (*pcp) name() string { return methodPCP }

func (x *pcp) opening(protocol string, inside, outside int) opening {
	return opening{Method: methodPCP, Router: x.at.router, Client: x.at.client, Protocol: protocol, Inside: inside, Outside: outside}
}

func (x *pcp) open(ctx context.Context, want Ports, numbers []int) (granted, error) {
	return pair(want, numbers, func(protocol string, inside, outside int) (granted, error) {
		x.m.note(x.opening(protocol, inside, outside))
		g, err := x.ask(ctx, protocol, inside, outside, lease)
		if err != nil {
			return granted{}, err
		}
		x.m.note(x.opening(protocol, inside, g.outside))
		return g, nil
	}, func(protocol string, inside int) {
		if o := x.opening(protocol, inside, 0); x.remove(ctx, o) == nil {
			x.m.forget(o)
		}
	})
}

// ask opens a port with a MAP message, or closes it when d is 0.
func (x *pcp) ask(ctx context.Context, protocol string, inside, outside int, d time.Duration) (granted, error) {
	const size = 60
	message := make([]byte, size)
	message[0], message[1] = 2, 1
	binary.BigEndian.PutUint32(message[4:], uint32(d.Seconds()))
	client := x.at.client.As16() // IPv4 written in IPv6
	copy(message[8:], client[:])
	copy(message[24:36], x.m.saved.Nonce)
	message[36] = 17
	if protocol == "TCP" {
		message[36] = 6
	}
	binary.BigEndian.PutUint16(message[40:], uint16(inside))
	binary.BigEndian.PutUint16(message[42:], uint16(outside))
	none := netip.IPv4Unspecified().As16() // any address of the router
	copy(message[44:], none[:])
	a, err := ask(ctx, x.m.net, x.at, message, func(b []byte) bool {
		return len(b) >= 4 && (b[0] != 2 || b[1] == 0x81 && (len(b) < size || bytes.Equal(b[24:37], message[24:37]) && bytes.Equal(b[40:42], message[40:42])))
	})
	if err != nil {
		return granted{}, err
	}
	switch {
	case a[0] != 2 || a[3] == 1:
		return granted{}, errVersion
	case a[3] != 0:
		return granted{}, fmt.Errorf("refused (code %d)", a[3])
	case len(a) < size:
		return granted{}, errAnswer
	}
	g := granted{outside: int(binary.BigEndian.Uint16(a[42:])), lease: seconds(a[4:]),
		public: isPublic(netip.AddrFrom16([16]byte(a[44:60])).Unmap())}
	if d > 0 && (g.outside == 0 || g.lease == 0) {
		return granted{}, errAnswer
	}
	return g, nil
}

func (x *pcp) remove(ctx context.Context, o opening) error {
	_, err := x.ask(ctx, o.Protocol, o.Inside, 0, 0)
	return err
}
