package desktop

import (
	"testing"
	"time"
)

// TestKeepAwake: the request ends at once, whether the system knows how to keep the
// computer awake or not.
func TestKeepAwake(t *testing.T) {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		release := KeepAwake()
		release()
		release()
		whileOpen("a program that is missing")()
	}()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the request does not end")
	}
}
