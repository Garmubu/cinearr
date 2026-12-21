package crossseed

import (
	"context"
	"sync"
	"time"
)

// Every is the pause between two requests of the cross-seed to the same
// indexer (searches and .torrent files).
const Every = 10 * time.Second

// Limiter spaces the requests to each indexer.
type Limiter struct {
	mu    sync.Mutex
	Every time.Duration
	next  map[string]time.Time
}

// Wait returns when a request to the indexer id may be made.
func (l *Limiter) Wait(ctx context.Context, id string) error {
	l.mu.Lock()
	if l.next == nil {
		l.next = map[string]time.Time{}
	}
	now := time.Now()
	at := l.next[id]
	if at.Before(now) {
		at = now
	}
	l.next[id] = at.Add(l.Every)
	l.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(at)):
		return nil
	}
}
