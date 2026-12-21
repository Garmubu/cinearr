package mpvipc

import (
	"context"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// TestLive drives a real mpv: the position read every second while
// sub-delay changes at the same time, then mpv killed. It runs only with
// CINEARR_TEST_MPV=<path of mpv>, for CINEARR_TEST_MPV_MINUTES minutes
// (10 seconds by default).
func TestLive(t *testing.T) {
	exe := os.Getenv("CINEARR_TEST_MPV")
	if exe == "" {
		t.Skip("CINEARR_TEST_MPV not set")
	}
	length := 10 * time.Second
	if m, err := strconv.Atoi(os.Getenv("CINEARR_TEST_MPV_MINUTES")); err == nil && m > 0 {
		length = time.Duration(m) * time.Minute
	}
	before := runtime.NumGoroutine()
	addr := RandomAddress()
	cmd := exec.Command(exe, "--no-config", "--vo=null", "--ao=null", "--input-ipc-server="+addr, "av://lavfi:testsrc=size=320x240:rate=25")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	ctx, cancel := context.WithTimeout(context.Background(), length+2*time.Minute)
	defer cancel()
	c, err := Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	var version string
	if err := c.Get(ctx, "mpv-version", &version); err != nil {
		t.Fatal(err)
	}
	t.Log(version)
	for { // until the first picture
		var pos float64
		if c.Get(ctx, "time-pos", &pos) == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := c.Observe(ctx, 1, "sub-delay"); err != nil {
		t.Fatal(err)
	}
	go func() {
		for range c.Events() {
		}
	}()

	stop := time.Now().Add(length)
	writes := make(chan int)
	worst := time.Duration(0)
	go func() {
		n := 0
		for ; time.Now().Before(stop); n++ {
			want := float64(n%100) / 10
			start := time.Now()
			if err := c.Set(ctx, "sub-delay", want); err != nil {
				t.Errorf("sub-delay: %v", err)
				break
			}
			var got float64
			if err := c.Get(ctx, "sub-delay", &got); err != nil || math.Abs(got-want) > 0.001 {
				t.Errorf("sub-delay = %v, want %v (%v)", got, want, err)
				break
			}
			worst = max(worst, time.Since(start))
			time.Sleep(20 * time.Millisecond)
		}
		writes <- n
	}()
	last, reads := -1.0, 0
	for ; time.Now().Before(stop); reads++ {
		var pos float64
		if err := c.Get(ctx, "time-pos", &pos); err != nil {
			t.Fatal(err)
		}
		if pos <= last {
			t.Fatalf("position %v after %v", pos, last)
		}
		last = pos
		time.Sleep(time.Second)
	}
	t.Logf("%d positions, %d delays, slowest pair of commands %v", reads, <-writes, worst)

	_ = cmd.Process.Kill()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the end of mpv was not seen")
	}
	<-exited
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i > 200 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
