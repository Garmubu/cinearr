package app

import "testing"

// go test -race: two goroutines change the same variable. Without the detection,
// this test passes.
func TestTrialRace(t *testing.T) {
	n, done := len(trialFormat), make(chan struct{})
	go func() {
		n++
		close(done)
	}()
	n++
	<-done
	if n < 3 {
		t.Error(n)
	}
}
