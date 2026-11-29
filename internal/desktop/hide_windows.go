//go:build windows

package desktop

import (
	"os/exec"
	"syscall"
)

// HideConsole keeps a console window from flashing when the GUI build
// starts a console program.
func HideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
