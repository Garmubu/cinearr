package desktop

import (
	"os/exec"
	"sync"

	"cinearr/internal/diag"
)

// KeepAwake keeps the computer from going to sleep by itself until release is called: it
// gives a film to a television, and nobody uses it meanwhile. The screen may turn off.
func KeepAwake() (release func()) { return sync.OnceFunc(keepAwake()) }

// whileOpen runs a program that ends when its input is closed, by release or with
// Cinearr. One that is missing does nothing.
func whileOpen(name string, args ...string) (release func()) {
	cmd := exec.Command(name, args...)
	in, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		diag.Debugf("[desktop] the computer may go to sleep: %v", err)
		return func() {}
	}
	return func() {
		_ = in.Close()
		_ = cmd.Wait()
	}
}
