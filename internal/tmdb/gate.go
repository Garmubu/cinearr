package tmdb

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Every request to TMDB goes through one gate, whatever the client: TMDB
// limits an address to about 40 requests a second over 20 connections. What
// the user is waiting for goes first: a request made ahead (see ahead) only
// starts when nothing else is asked, and leaves some of the rate free.
const (
	maxRequests = 20 // at the same time
	maxTries    = 3  // of a request TMDB refuses for being one too many
	maxPause    = 10 * time.Second
)

// Requests started within a second, and the same for those made ahead
// (variables for the tests).
var maxRate, aheadRate = 40, 30

// urgency tells whether somebody is waiting for the requests of a task.
type urgency struct {
	once sync.Once
	now  chan struct{} // closed once somebody is
}

type urgencyKey struct{}

// ahead returns a context whose requests give way to the others, until the
// urgency is raised.
func ahead(ctx context.Context) (context.Context, *urgency) {
	u := &urgency{now: make(chan struct{})}
	return context.WithValue(ctx, urgencyKey{}, u), u
}

// raise makes the requests of the task, waiting or to come, as urgent as the
// others.
func (u *urgency) raise() {
	u.once.Do(func() {
		close(u.now)
		requests.mu.Lock()
		defer requests.mu.Unlock()
		requests.next()
	})
}

func (u *urgency) raised() bool {
	if u == nil { // an ordinary request
		return true
	}
	select {
	case <-u.now:
		return true
	default:
		return false
	}
}

type gate struct {
	mu      sync.Mutex
	busy    int         // requests in progress
	urgent  int         // those of them somebody is waiting for
	starts  []time.Time // of the last second
	pause   time.Time   // no request before
	waiting []*waiter   // in the order of their arrival
	timer   *time.Timer
}

type waiter struct {
	u      *urgency
	urgent bool // counted as such when it started
	start  chan struct{}
}

var requests gate

// enter waits until a request may start; leave is to be called at its end.
func (g *gate) enter(ctx context.Context) (leave func(), err error) {
	u, _ := ctx.Value(urgencyKey{}).(*urgency)
	w := &waiter{u: u, start: make(chan struct{})}
	g.mu.Lock()
	g.waiting = append(g.waiting, w)
	g.next()
	g.mu.Unlock()
	select {
	case <-w.start:
	case <-ctx.Done():
		g.mu.Lock()
		defer g.mu.Unlock()
		if i := slices.Index(g.waiting, w); i >= 0 {
			g.waiting = slices.Delete(g.waiting, i, i+1)
		} else { // started at the same moment
			g.end(w)
		}
		return nil, ctx.Err()
	}
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.end(w)
	}, nil
}

// next starts the requests that may start. The gate is locked.
func (g *gate) next() {
	for len(g.waiting) > 0 && g.busy < maxRequests {
		i, rate := slices.IndexFunc(g.waiting, func(w *waiter) bool { return w.u.raised() }), maxRate
		urgent := i >= 0
		if !urgent {
			if g.urgent > 0 {
				return // called again when they end
			}
			i, rate = 0, aheadRate
		}
		now := time.Now()
		g.starts = slices.DeleteFunc(g.starts, func(t time.Time) bool { return now.Sub(t) >= time.Second })
		wait := g.pause.Sub(now)
		if n := len(g.starts); n >= rate {
			wait = max(wait, g.starts[n-rate].Add(time.Second).Sub(now))
		}
		if wait > 0 {
			if g.timer != nil {
				g.timer.Stop()
			}
			g.timer = time.AfterFunc(wait, func() {
				g.mu.Lock()
				defer g.mu.Unlock()
				g.next()
			})
			return
		}
		w := g.waiting[i]
		g.waiting = slices.Delete(g.waiting, i, i+1)
		g.starts = append(g.starts, now)
		g.busy++
		if w.urgent = urgent; urgent {
			g.urgent++
		}
		close(w.start)
	}
}

func (g *gate) end(w *waiter) {
	g.busy--
	if w.urgent {
		g.urgent--
	}
	g.next()
}

// hold stops the requests for a while: TMDB answered that there are too many.
func (g *gate) hold(d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := time.Now().Add(d); t.After(g.pause) {
		g.pause = t
	}
}

// retryAfter is how long TMDB asks to wait, from one second to maxPause.
func retryAfter(h http.Header) time.Duration {
	s, _ := strconv.Atoi(h.Get("Retry-After"))
	return min(max(time.Duration(s)*time.Second, time.Second), maxPause)
}
