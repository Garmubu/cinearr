package portmap

import (
	"encoding/binary"
	"net/netip"
	"syscall"
	"unsafe"
)

var getBestRoute = syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetBestRoute")

// gateway is the router that leads to the Internet.
func gateway() (netip.Addr, bool) {
	if getBestRoute.Find() != nil {
		return netip.Addr{}, false
	}
	const nextHop, kind, indirect = 3, 5, 4 // fields of MIB_IPFORWARDROW, and the kind of a route by a router
	var row [14]uint32
	to := internet.As4()
	r, _, _ := getBestRoute.Call(uintptr(binary.NativeEndian.Uint32(to[:])), 0, uintptr(unsafe.Pointer(&row)))
	if r != 0 || row[kind] != indirect {
		return netip.Addr{}, false
	}
	return netip.AddrFrom4([4]byte(binary.NativeEndian.AppendUint32(nil, row[nextHop]))), true
}

// sendFrom chooses the network a multicast packet leaves by.
func sendFrom(fd uintptr, client [4]byte) error {
	return syscall.SetsockoptInet4Addr(syscall.Handle(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, client)
}
