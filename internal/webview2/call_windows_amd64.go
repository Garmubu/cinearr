package webview2

import "unsafe"

// rectArgs gives a RECT as argument: its address, as any structure over 8
// bytes.
func rectArgs(r *Rect) []uintptr { return []uintptr{uintptr(unsafe.Pointer(r))} }

// callDouble calls a method that takes a double. syscall puts the first
// arguments in the floating point registers too.
func callDouble(o *object, method int, bits uint64) { o.call(method, uintptr(bits)) }
