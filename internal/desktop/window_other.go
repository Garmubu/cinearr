//go:build !windows

package desktop

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"time"
)

func browserCandidates() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		}
	}
	var out []string
	for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable", "brave-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// Engine tells what draws the window: a Chromium-based browser able to open
// app windows ("" when there is none).
func Engine() string {
	for _, p := range browserCandidates() {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Window is a running application window.
type Window struct {
	cmd    *exec.Cmd
	opened time.Time
}

// Wait blocks until the window is closed. It returns false when the browser
// handed the window over to a process already running: nothing tells when
// that one closes.
func (w *Window) Wait() bool {
	_ = w.cmd.Wait()
	return time.Since(w.opened) > 5*time.Second
}

// Stay blocks for as long as the window needs this process: the browser
// goes on by itself.
func (w *Window) Stay() {}

// OpenWindow starts an app window on url, with its profile in dataDir.
func OpenWindow(url, dataDir string, _ func(format string, args ...any)) (*Window, error) {
	b := Engine()
	if b == "" {
		return nil, errors.New("no Chromium browser found")
	}
	_ = os.MkdirAll(browserProfile(dataDir), 0o755)
	cmd := exec.Command(b,
		"--app="+url,
		"--user-data-dir="+browserProfile(dataDir),
		"--window-size=1440,900",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=Translate,TranslateUI",
		"--disable-sync",
		"--autoplay-policy=no-user-gesture-required",
	)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Window{cmd: cmd, opened: time.Now()}, nil
}

// ShowWindow brings forward the window of a Cinearr already running and
// reports whether there was one. On macOS and Linux, Cinearr started again
// opens a window (the browser of the profile shows it in front).
func ShowWindow(dataDir string) bool { return false }

// PrepareWindow installs what draws the window when it is missing: only
// Windows has something for it.
func PrepareWindow(_ func(format string, args ...any)) {}
