//go:build unix

package portmap

import "syscall"

// sendFrom chooses the network a multicast packet leaves by.
func sendFrom(fd uintptr, client [4]byte) error {
	return syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, client)
}
