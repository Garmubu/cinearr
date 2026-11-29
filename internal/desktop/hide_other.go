//go:build !windows

package desktop

import "os/exec"

// HideConsole keeps a console window from flashing when the GUI build
// starts a console program (Windows only).
func HideConsole(cmd *exec.Cmd) {}
