package webview2

import (
	"syscall"
	"unsafe"
)

// rectArgs gives a RECT as argument: on ARM64, a structure of 16 bytes goes
// in two registers.
func rectArgs(r *Rect) []uintptr {
	w := (*[2]uintptr)(unsafe.Pointer(r))
	return w[:]
}

// doubleCall is the address of the function of call_windows_arm64.s.
var doubleCall uintptr

// callDouble calls a method that takes a double, which goes in a floating
// point register: syscall only fills the others.
func callDouble(o *object, method int, bits uint64) {
	syscall.SyscallN(doubleCall, uintptr(unsafe.Pointer(o)), uintptr(bits), o.methods[method])
}
