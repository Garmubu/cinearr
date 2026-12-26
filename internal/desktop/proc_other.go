//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// profileBrowser returns the process of the Chromium browser that uses
// profileDir, or 0: Chromium keeps in the profile folder a "SingletonLock"
// link to "<host>-<pid>". The process must still be running and name the
// profile on its command line (the lock of a browser that crashed may
// point to a number used since by another program).
func profileBrowser(profileDir string) int {
	target, err := os.Readlink(filepath.Join(profileDir, "SingletonLock"))
	i := strings.LastIndex(target, "-")
	if err != nil || i < 0 {
		return 0
	}
	host, _ := os.Hostname()
	pid, err := strconv.Atoi(target[i+1:])
	if err != nil || pid <= 0 || target[:i] != host {
		return 0
	}
	out, err := exec.Command("ps", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	if err != nil || !strings.Contains(string(out), filepath.Clean(profileDir)) {
		return 0
	}
	return pid
}

// CloseWindows closes the browser that draws the windows of the Cinearr of
// dataDir (they have a profile of their own) and waits up to timeout for it
// to end, ending it after that. It reports whether such a browser was
// running.
func CloseWindows(dataDir string, timeout time.Duration) bool {
	pid := profileBrowser(browserProfile(dataDir))
	if pid == 0 {
		return false
	}
	_ = syscall.Kill(pid, syscall.SIGTERM) // Chromium closes its windows and quits
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return true
}
