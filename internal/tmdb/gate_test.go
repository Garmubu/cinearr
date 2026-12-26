package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// At most 40 requests start within a second, 20 at the same time.
func TestGateLimits(t *testing.T) {
	var mu sync.Mutex
	var starts []time.Time
	var busy, most atomic.Int32
	g := &gate{}
	var wg sync.WaitGroup
	for range 90 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			leave, err := g.enter(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			defer leave()
			n := busy.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			mu.Lock()
			starts = append(starts, time.Now())
			mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			busy.Add(-1)
		}()
	}
	wg.Wait()
	if most.Load() > maxRequests {
		t.Errorf("%d at the same time", most.Load())
	}
	for i := maxRate; i < len(starts); i++ {
		if d := starts[i].Sub(starts[i-maxRate]); d < 900*time.Millisecond {
			t.Fatalf("%d requests in %s", maxRate+1, d)
		}
	}
	if d := starts[89].Sub(starts[0]); d < 1900*time.Millisecond || d > 5*time.Second {
		t.Errorf("90 requests in %s", d)
	}
	if g.busy != 0 || g.urgent != 0 || len(g.waiting) != 0 {
		t.Errorf("not empty: %+v", g)
	}
}

// What was asked ahead gives way, until somebody waits for it.
func TestGateUrgency(t *testing.T) {
	g := &requests
	g.reset()
	defer g.reset()
	leave, _ := g.enter(context.Background())
	ctx, u := ahead(context.Background())
	in := make(chan func(), 1)
	go func() { l, _ := g.enter(ctx); in <- l }()
	select {
	case <-in:
		t.Fatal("started while the user waits for another request")
	case <-time.After(50 * time.Millisecond):
	}
	u.raise()
	(<-in)()
	leave()
	// alone, it starts by itself; given up while it waits, it leaves the line
	ctx, _ = ahead(context.Background())
	l, err := g.enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	l()
	leave, _ = g.enter(context.Background())
	ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := g.enter(ctx); err == nil {
		t.Error("no error")
	}
	leave()
	if g.busy != 0 || g.urgent != 0 || len(g.waiting) != 0 {
		t.Errorf("not empty: %d %d %d", g.busy, g.urgent, len(g.waiting))
	}
}

// TMDB answers that there are too many requests: all of them wait for the
// time it gives, then the refused ones are sent again.
func TestTooManyRequests(t *testing.T) {
	requests.reset()
	defer requests.reset()
	var n atomic.Int32
	var again atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 || strings.Contains(r.URL.RawQuery, "always") {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		again.CompareAndSwap(0, time.Now().UnixNano())
		_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"T"}]}`))
	}))
	defer srv.Close()
	old := APIBase
	APIBase = srv.URL
	defer func() { APIBase = old }()
	c := New("key", "en-US")
	start := time.Now()
	if list, err := c.Search(context.Background(), "x", 0); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if d := time.Unix(0, again.Load()).Sub(start); d < 900*time.Millisecond || n.Load() != 2 {
		t.Errorf("%d requests, the second one after %s", n.Load(), d)
	}
	n.Store(1)
	if _, err := c.Search(context.Background(), "always", 0); err == nil || !strings.Contains(err.Error(), "429") || n.Load() != 1+maxTries {
		t.Errorf("%d requests, %v", n.Load()-1, err)
	}
	for in, want := range map[string]time.Duration{"": time.Second, "0": time.Second, "3": 3 * time.Second, "900": maxPause, "x": time.Second} {
		if got := retryAfter(http.Header{"Retry-After": {in}}); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}
