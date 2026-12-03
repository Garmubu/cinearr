//go:build !windows

package desktop

// keepIdentity: the docks of macOS and Linux group the windows of Cinearr
// with the browser that shows them.
func keepIdentity(profileDir string) {}

// ShowProfileWindow: on macOS and Linux, Cinearr started again opens a
// window (the browser of the profile shows it in front).
func ShowProfileWindow(profileDir string) bool { return false }
