package desktop

import "runtime"

var procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")

func keepAwake() (release func()) {
	const continuous, systemRequired = 0x80000000, 0x1
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		runtime.LockOSThread() // the request is that of a thread
		defer runtime.UnlockOSThread()
		_, _, _ = procSetThreadExecutionState.Call(continuous | systemRequired)
		<-done
		_, _, _ = procSetThreadExecutionState.Call(continuous)
	}()
	return func() { close(done); <-ended }
}
