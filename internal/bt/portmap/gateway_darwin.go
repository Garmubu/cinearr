package portmap

import (
	"net/netip"
	"syscall"
)

const scoped = 0x1000000 // RTF_IFSCOPE: the route of one interface only

// gateway is the router that leads to the Internet.
func gateway() (netip.Addr, bool) {
	// the package that replaces these functions is not in the standard library
	table, err := syscall.RouteRIB(syscall.NET_RT_DUMP, 0) //nolint:staticcheck
	if err != nil {
		return netip.Addr{}, false
	}
	list, err := syscall.ParseRoutingMessage(table) //nolint:staticcheck
	if err != nil {
		return netip.Addr{}, false
	}
	for _, x := range list {
		r, ok := x.(*syscall.RouteMessage) //nolint:staticcheck
		if !ok || r.Header.Flags&(syscall.RTF_UP|syscall.RTF_GATEWAY) != syscall.RTF_UP|syscall.RTF_GATEWAY || r.Header.Flags&scoped != 0 {
			continue
		}
		addrs, err := syscall.ParseRoutingSockaddr(x) //nolint:staticcheck
		if err != nil || len(addrs) <= syscall.RTAX_GATEWAY {
			continue
		}
		to, ok1 := addrs[syscall.RTAX_DST].(*syscall.SockaddrInet4)
		via, ok2 := addrs[syscall.RTAX_GATEWAY].(*syscall.SockaddrInet4)
		if ok1 && ok2 && to.Addr == [4]byte{} {
			return netip.AddrFrom4(via.Addr), true
		}
	}
	return netip.Addr{}, false
}
