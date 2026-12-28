package portmap

import (
	"net"
	"net/netip"
)

// internet is an address of the Internet: the system tells which way leads
// there. Nothing is sent to it.
var internet = netip.AddrFrom4([4]byte{1, 1, 1, 1})

// route is the router of this computer (Network.Route). There is none for an
// address of the Internet, which needs no opening, nor when the traffic does
// not leave by that router: with a VPN on the whole system, opening a port
// of the router would show the real address.
func route() (router, client netip.Addr, ok bool) {
	router, ok = gateway()
	if !ok || !router.Is4() || router.IsUnspecified() {
		return netip.Addr{}, netip.Addr{}, false
	}
	client = sourceTo(router)
	if !client.IsValid() || isPublic(client) || client != sourceTo(internet) {
		return netip.Addr{}, netip.Addr{}, false
	}
	return router, client, true
}

// sourceTo is our address in a conversation with another one. A UDP socket
// is connected without sending anything.
func sourceTo(a netip.Addr) netip.Addr {
	c, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, 9)))
	if err != nil {
		return netip.Addr{}
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
}

var shared = netip.MustParsePrefix("100.64.0.0/10") // addresses a provider shares (RFC 6598)

// isPublic reports whether an IPv4 address is one of the Internet.
func isPublic(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() && !shared.Contains(a)
}
