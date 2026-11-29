//go:build windows

package desktop

import "syscall"

// The system libraries called by the Windows code of this package.
var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
)
