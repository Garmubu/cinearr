package mpvipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMPV answers like mpv on the other end of rw: properties in memory,
// and a property-change event at each change of one observed.
func fakeMPV(rw io.ReadWriteCloser) {
	var mu sync.Mutex
	props := map[string]any{"mpv-version": "mpv fake", "time-pos": 1.5, "sub-delay": 0.0}
	observed := map[string]float64{}
	send := func(v any) {
		b, _ := json.Marshal(v)
		mu.Lock()
		defer mu.Unlock()
		_, _ = rw.Write(append(b, '\n'))
	}
	r := bufio.NewReader(rw)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var q struct {
			Command   []any `json:"command"`
			RequestID int64 `json:"request_id"`
		}
		_ = json.Unmarshal(line, &q)
		ok := map[string]any{"request_id": q.RequestID, "error": "success"}
		switch q.Command[0] {
		case "get_property":
			v, known := props[q.Command[1].(string)]
			if !known {
				ok["error"] = "property not found"
			}
			ok["data"] = v
		case "set_property":
			name := q.Command[1].(string)
			props[name] = q.Command[2]
			if id, on := observed[name]; on {
				send(map[string]any{"event": "property-change", "id": id, "name": name, "data": q.Command[2]})
			}
		case "observe_property":
			observed[q.Command[2].(string)] = q.Command[1].(float64)
		case "silence":
			continue
		case "crash":
			_ = rw.Close()
			return
		}
		send(ok)
	}
}

func pair(t *testing.T) *Conn {
	t.Helper()
	a, b := net.Pipe()
	go fakeMPV(b)
	c := New(a)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestCommands(t *testing.T) {
	c := pair(t)
	ctx := context.Background()
	var version string
	if err := c.Get(ctx, "mpv-version", &version); err != nil || version != "mpv fake" {
		t.Fatal(version, err)
	}
	if err := c.Get(ctx, "nothing", &version); err == nil || !strings.Contains(err.Error(), "property not found") {
		t.Fatal(err)
	}
	if err := c.Observe(ctx, 7, "sub-delay"); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(ctx, "sub-delay", 0.3); err != nil {
		t.Fatal(err)
	}
	if e := <-c.Events(); e.Event != "property-change" || e.ID != 7 || e.Name != "sub-delay" || string(e.Data) != "0.3" {
		t.Fatalf("%+v", e)
	}
	// an answer that never comes does not hold the next ones
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := c.Command(short, "silence"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	var pos float64
	if err := c.Get(ctx, "time-pos", &pos); err != nil || pos != 1.5 {
		t.Fatal(pos, err)
	}
}

// Reads and writes at the same time, with events nobody reads.
func TestConcurrent(t *testing.T) {
	c := pair(t)
	ctx := context.Background()
	_ = c.Observe(ctx, 1, "sub-delay")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 300; n++ {
				var pos float64
				err := c.Get(ctx, "time-pos", &pos)
				if err == nil {
					err = c.Set(ctx, "sub-delay", float64(n)/10)
				}
				if err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
}

// mpv that goes away ends the commands under way and the connection, and
// leaves no goroutine.
func TestGone(t *testing.T) {
	before := runtime.NumGoroutine()
	a, b := net.Pipe()
	go fakeMPV(b)
	c := New(a)
	waiting := make(chan error, 1)
	go func() { _, err := c.Command(context.Background(), "silence"); waiting <- err }()
	time.Sleep(20 * time.Millisecond)
	if _, err := c.Command(context.Background(), "crash"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := <-waiting; !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	<-c.Done()
	if _, open := <-c.Events(); open {
		t.Fatal("events still open")
	}
	if err := c.Set(context.Background(), "pause", true); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i > 100 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Without mpv, Dial gives up at the end of its context.
func TestDialNobody(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	a := RandomAddress()
	if a == RandomAddress() {
		t.Fatal("same address twice")
	}
	if _, err := Dial(ctx, a); err == nil {
		t.Fatal("connected to nothing")
	}
}
