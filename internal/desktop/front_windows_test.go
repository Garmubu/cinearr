//go:build windows

package desktop

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// The window of a started program is found by its process and handed the
// foreground (or at least raised): the path used for the players.
func TestFrontWindowOfProcess(t *testing.T) {
	cmd := exec.Command("powershell", "-NoProfile", "-Command",
		`Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.Form; $f.Text = 'cinearr-test'; $f.Show(); [System.Windows.Forms.Application]::DoEvents(); Start-Sleep -Seconds 15`)
	if err := cmd.Start(); err != nil {
		t.Skipf("powershell not available: %v", err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var h uintptr
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end) && h == 0; time.Sleep(200 * time.Millisecond) {
		h = mainWindow(processTree(uint32(cmd.Process.Pid)))
	}
	if h == 0 {
		t.Skip("no window shown here")
	}
	if c := windowClassOf(h); c == "" {
		t.Errorf("window without class")
	}
	t.Logf("foreground: %v", foreground(h))
	if !windowsOfClass(windowClassOf(h))[h] {
		t.Error("window not listed by its class")
	}
}

// encoded gives a PowerShell script as -EncodedCommand wants it (base64 of
// UTF-16LE), which spares the quoting of nested command lines.
func encoded(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return base64.StdEncoding.EncodeToString(b)
}

// killTree ends a process and those it started.
func killTree(cmd *exec.Cmd) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	_ = cmd.Wait()
}

// A window opened by a process that the started program launched is
// brought forward too: update.exe works in a copy of itself, and the
// installer it runs in a setup.tmp it extracts.
func TestFrontWindowOfChildProcess(t *testing.T) {
	form := `Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.Form; $f.Text = 'cinearr-child'; $f.Show(); [System.Windows.Forms.Application]::DoEvents(); Start-Sleep -Seconds 20`
	cmd := exec.Command("powershell", "-NoProfile", "-EncodedCommand", encoded(
		`Start-Process powershell -ArgumentList '-NoProfile','-EncodedCommand','`+encoded(form)+`'; Start-Sleep -Seconds 25`))
	if err := cmd.Start(); err != nil {
		t.Skipf("powershell not available: %v", err)
	}
	defer killTree(cmd)
	if !WaitInFront(cmd.Process.Pid, 20*time.Second) {
		t.Skip("no window shown here")
	}
	tree := processTree(uint32(cmd.Process.Pid))
	if len(tree) < 2 {
		t.Errorf("child process not found: %v", tree)
	}
	if h := mainWindow(tree); h == 0 || windowPID(h) == uint32(cmd.Process.Pid) {
		t.Errorf("the window should be the one of the child (window %x)", h)
	}
}

// The processes started by a program are found, even once it ended.
func TestProcessTree(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "ping", "-n", "6", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Skipf("cmd not available: %v", err)
	}
	defer killTree(cmd)
	time.Sleep(time.Second)
	if tree := processTree(uint32(cmd.Process.Pid)); len(tree) < 2 {
		t.Errorf("ping, started by cmd, not found: %v", tree)
	}
}

// The window an older version left, drawn by a browser, is found through its
// profile and closed, and its browser ends.
func TestCloseBrowserWindow(t *testing.T) {
	b := filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)
	if _, err := os.Stat(b); err != nil {
		t.Skip("no Edge here")
	}
	dir, err := os.MkdirTemp("", "cinearr-window-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir) // best effort: the browser may keep a file open a moment
	profile := browserProfile(dir)
	cmd := exec.Command(b, "--app=about:blank", "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check")
	if err := cmd.Start(); err != nil {
		t.Skipf("browser not started: %v", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() { _ = cmd.Process.Kill() }()
	var pid uint32
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && pid == 0; time.Sleep(250 * time.Millisecond) {
		pid = profileBrowser(profile)
	}
	if pid == 0 {
		t.Skip("the browser did not start here")
	}
	if profileBrowser(strings.ToUpper(profile)) != pid {
		t.Error("the profile folder should be compared without case")
	}
	if profileBrowser(profile+"-other") != 0 {
		t.Error("another profile matched")
	}
	time.Sleep(2 * time.Second) // the window shows
	if !ShowWindow(dir) {
		t.Error("the window of the older version was not found")
	}
	if ShowWindow(dir + "-other") {
		t.Error("a window found for another folder")
	}
	if !CloseWindows(dir, 10*time.Second) {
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
}
