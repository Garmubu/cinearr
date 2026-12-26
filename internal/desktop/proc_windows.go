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

// windowName reads the title of a window, of another process too.
func windowName(h uintptr) string {
	buf := make([]uint16, 1024)
	n, _, _ := procGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

// profileBrowser returns the process of the Chromium browser that uses
// profileDir, or 0: up to 0.9.0_7, a browser drew the window of Cinearr.
// Chromium keeps one process per profile and finds it again through a
// hidden message window ("Chrome_MessageWindow") named after the profile
// folder.
func profileBrowser(profileDir string) uint32 {
	want := filepath.Clean(profileDir)
	var h uintptr
	for {
		h, _, _ = procFindWindowEx.Call(hwndMessage, h, uintptr(unsafe.Pointer(text("Chrome_MessageWindow"))), 0)
		if h == 0 {
			return 0
		}
		if name := windowName(h); name != "" && strings.EqualFold(filepath.Clean(name), want) {
			return windowPID(h)
		}
	}
}

// CloseWindows closes the window of the Cinearr of dataDir, whatever draws
// it: this process, another one, or the browser of an older version. It
// waits for it up to timeout, and reports whether there was one.
func CloseWindows(dataDir string, timeout time.Duration) bool {
	found := false
	if w := own.Load(); w != nil {
		w.close(timeout)
		found = true
	}
	if pid := drawer(dataDir); pid != 0 {
		found = true
		closeWindowsOf(pid)
		// that Cinearr stops by itself: it is not ended by force
		for end := time.Now().Add(timeout); time.Now().Before(end) && drawer(dataDir) == pid; {
			time.Sleep(50 * time.Millisecond)
		}
	}
	return closeBrowser(browserProfile(dataDir), timeout) || found
}

func closeWindowsOf(pid uint32) {
	for _, w := range topWindows() {
		if windowPID(w) == pid {
			procPostMessage.Call(w, wmClose, 0, 0)
		}
	}
}

// closeBrowser closes the windows of the browser that uses profileDir and
// waits up to timeout for it to end, ending it after that. It reports
// whether such a browser was running.
func closeBrowser(profileDir string, timeout time.Duration) bool {
	pid := profileBrowser(profileDir)
	if pid == 0 {
		return false
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE|syscall.PROCESS_TERMINATE, false, pid)
	closeWindowsOf(pid)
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

// ShowWindow brings forward the window of a Cinearr already running and
// reports whether there was one: Cinearr started again from its shortcut
// shows it rather than opening a second window.
func ShowWindow(dataDir string) bool {
	pid := drawer(dataDir)
	if pid == 0 {
		pid = profileBrowser(browserProfile(dataDir))
	}
	if pid == 0 {
		return false
	}
	if h := mainWindow(map[uint32]bool{pid: true}); h != 0 {
		foreground(h)
		return true
	}
	return drawer(dataDir) != 0 // about to show
}
