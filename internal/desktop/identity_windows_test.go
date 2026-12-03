//go:build windows

package desktop

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// The app window of a browser gets the identity of Cinearr (its own
// taskbar button, pinned as Cinearr), and a second launch finds it again.
func TestWindowIdentity(t *testing.T) {
	b := FindBrowser()
	if b == "" {
		t.Skip("no Chromium browser here")
	}
	profile, err := os.MkdirTemp("", "cinearr-window-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile) // best effort: the browser may keep a file open a moment
	cmd := exec.Command(b, "--app=about:blank", "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check")
	if err := cmd.Start(); err != nil {
		t.Skipf("browser not started: %v", err)
	}
	defer func() { CloseProfileWindows(profile, 10*time.Second); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var windows []uintptr
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && len(windows) == 0; time.Sleep(250 * time.Millisecond) {
		windows = appWindows(profile)
	}
	if len(windows) == 0 {
		t.Skip("no window shown here")
	}
	time.Sleep(time.Second) // the browser sets its own identity first
	exe := `C:\Program Files\Cinearr\cinearr.exe`
	withCOM(func() {
		for _, h := range windows {
			if !setIdentity(h, exe) {
				t.Errorf("identity not set on window %x", h)
			}
			if id := windowAppID(h); id != AppID {
				t.Errorf("AppUserModelID = %q", id)
			}
			s, ok := windowStore(h)
			if !ok {
				t.Fatal("no property store")
			}
			if c := s.get(&pkeyRelaunchCommand); c != `"`+exe+`"` {
				t.Errorf("relaunch command = %q", c)
			}
			if n := s.get(&pkeyRelaunchDisplayName); n != "Cinearr" {
				t.Errorf("relaunch name = %q", n)
			}
			s.release()
			if !setIdentity(h, exe) {
				t.Error("a window that already has the identity")
			}
		}
	})
	if !ShowProfileWindow(profile) {
		t.Error("the window of the profile was not found")
	}
	if ShowProfileWindow(profile + "-other") {
		t.Error("a window found for another profile")
	}
}

// windowAppID reads the AppUserModelID of a window ("" for the one of its
// process).
func windowAppID(hwnd uintptr) string {
	s, ok := windowStore(hwnd)
	if !ok {
		return ""
	}
	defer s.release()
	return s.get(&pkeyAppID)
}
