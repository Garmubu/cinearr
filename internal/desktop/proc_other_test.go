//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// A browser using a profile of its own (the window of Cinearr) is found
// through its profile and closed.
func TestCloseProfileWindows(t *testing.T) {
	b := FindBrowser()
	if b == "" {
		t.Skip("no Chromium browser here")
	}
	profile, err := os.MkdirTemp("", "cinearr-window-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	cmd := exec.Command(b, "--headless=new", "--no-sandbox", "--user-data-dir="+profile, "--no-first-run", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Skipf("browser not started: %v", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }() // reaps the browser once it ends
	defer func() { _ = cmd.Process.Kill() }()
	pid := 0
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && pid == 0; time.Sleep(200 * time.Millisecond) {
		pid = profileBrowser(profile)
	}
	if pid == 0 {
		t.Skip("the browser did not start here")
	}
	if profileBrowser(profile+"-other") != 0 {
		t.Error("another profile matched")
	}
	if !CloseProfileWindows(profile, 10*time.Second) {
		t.Fatal("browser not found")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("the browser still runs")
	}
	if profileBrowser(profile) != 0 {
		t.Error("the profile is still in use")
	}
	if CloseProfileWindows(profile, time.Second) {
		t.Error("nothing should be left to close")
	}
}
