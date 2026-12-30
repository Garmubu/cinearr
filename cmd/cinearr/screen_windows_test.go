package main

import (
	"slices"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	windowsOf   []uint32 // the processes looked at
	windowsSeen int
	// made once: Windows limits the number of callbacks
	countWindow = syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var pid uint32
		_, _ = windows.GetWindowThreadProcessId(h, &pid)
		class := make([]uint16, 64)
		_, _ = windows.GetClassName(h, &class[0], int32(len(class)))
		if slices.Contains(windowsOf, pid) && windows.IsWindowVisible(h) && windows.UTF16ToString(class) == "Cinearr" {
			windowsSeen++
		}
		return 1
	})
)

// shown counts the windows of Cinearr opened by the clicks.
func (c *computer) shown() int {
	windowsOf, windowsSeen = nil, 0
	for _, p := range c.started {
		windowsOf = append(windowsOf, uint32(p.Process.Pid))
	}
	_ = windows.EnumWindows(countWindow, nil)
	return windowsSeen
}
