// Package desktop opens the interface in a window of its own.
//
// On Windows, Cinearr draws that window itself with WebView2
// (window_windows.go). On macOS and Linux, a Chromium-based browser already
// present is started in "app" mode with its own profile (window_other.go):
// the result is a native window without address bar or tabs. No web engine
// has to be bundled. When nothing can draw the window, the default browser
// is used.
package desktop

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// AppID is the application identity of Cinearr on Windows (its
// AppUserModelID): the window has it, and so does the shortcut the
// installer creates (packaging/windows/cinearr.iss), so that the taskbar
// groups them and pins Cinearr.
const AppID = "Garmubu.Cinearr"

// browserProfile is, in the data folder, the profile of the browser that
// draws the window of Cinearr, which belongs to it alone; on Windows, that
// was so up to 0.9.0_7.
func browserProfile(dataDir string) string { return filepath.Join(dataDir, "window") }

// OpenBrowser opens url in the default browser.
func OpenBrowser(url string) error { return OpenPath(url) }

// OpenPath opens a folder or URL with the system handler.
func OpenPath(p string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", p)
	case "darwin":
		cmd = exec.Command("open", p)
	default:
		cmd = exec.Command("xdg-open", p)
	}
	front := openInFront(p)
	if err := cmd.Start(); err != nil {
		return err
	}
	front()
	return nil
}
