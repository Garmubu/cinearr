//go:build windows

package desktop

import (
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// processTree returns pid and the processes it started, directly or not.
// A program often opens its window in a child: update.exe works in a copy
// of itself, and an Inno Setup installer in a setup.tmp it extracts. The
// parent recorded for a process stays even once that parent ended.
func processTree(pid uint32) map[uint32]bool {
	tree := map[uint32]bool{pid: true}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return tree
	}
	defer syscall.CloseHandle(snap)
	parent := map[uint32]uint32{}
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		if e.ProcessID != 0 && e.ProcessID != e.ParentProcessID {
			parent[e.ProcessID] = e.ParentProcessID
		}
	}
	for grew := true; grew; {
		grew = false
		for p, pp := range parent {
			if !tree[p] && tree[pp] {
				tree[p] = true
				grew = true
			}
		}
	}
	return tree
}

var (
	procFindWindowEx  = user32.NewProc("FindWindowExW")
	procGetWindowText = user32.NewProc("GetWindowTextW")
	procPostMessage   = user32.NewProc("PostMessageW")
)

const (
	hwndMessage = ^uintptr(2) // HWND_MESSAGE, (HWND)-3: the message-only windows
	wmClose     = 0x0010
)

// profileBrowser returns the process of the Chromium browser that uses
// profileDir, or 0. Chromium keeps one process per profile and finds it
// again through a hidden message window ("Chrome_MessageWindow") named
// after the profile folder.
func profileBrowser(profileDir string) uint32 {
	want := filepath.Clean(profileDir)
	class, _ := syscall.UTF16PtrFromString("Chrome_MessageWindow")
	buf := make([]uint16, 1024)
	var h uintptr
	for {
		h, _, _ = procFindWindowEx.Call(hwndMessage, h, uintptr(unsafe.Pointer(class)), 0)
		if h == 0 {
			return 0
		}
		n, _, _ := procGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if name := syscall.UTF16ToString(buf[:n]); name != "" && strings.EqualFold(filepath.Clean(name), want) {
			return windowPID(h)
		}
	}
}

// CloseProfileWindows closes the windows of the browser that uses
// profileDir (the windows of Cinearr have a profile of their own) and
// waits up to timeout for it to end, ending it after that. It reports
// whether such a browser was running.
func CloseProfileWindows(profileDir string, timeout time.Duration) bool {
	pid := profileBrowser(profileDir)
	if pid == 0 {
		return false
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE|syscall.PROCESS_TERMINATE, false, pid)
	for _, w := range topWindows() {
		if windowPID(w) == pid {
			procPostMessage.Call(w, wmClose, 0, 0)
		}
	}
	if err != nil {
		return true
	}
	defer syscall.CloseHandle(h)
	if ev, _ := syscall.WaitForSingleObject(h, uint32(timeout/time.Millisecond)); ev != syscall.WAIT_OBJECT_0 {
		// still running (a browser may stay in the background)
		_ = syscall.TerminateProcess(h, 0)
		_, _ = syscall.WaitForSingleObject(h, 2000)
	}
	return true
}
