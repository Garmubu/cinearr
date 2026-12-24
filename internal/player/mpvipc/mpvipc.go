// Package mpvipc drives a running mpv through its JSON interface
// (--input-ipc-server): commands, properties and events. The connection is
// a named pipe on Windows (dial_windows.go) and a Unix socket elsewhere.
package mpvipc

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// ErrClosed is returned once mpv has gone or the connection was closed.
var ErrClosed = errors.New("mpv connection closed")

// Event is an event of mpv; Name and Data are those of a property observed
// with Observe ("property-change"), Args those of a message sent by a script
// ("client-message").
type Event struct {
	Event string          `json:"event"`
	ID    int64           `json:"id"`
	Name  string          `json:"name"`
	Data  json.RawMessage `json:"data"`
	Args  []string        `json:"args"`
}

type reply struct {
	RequestID int64           `json:"request_id"`
	Error     string          `json:"error"`
	Data      json.RawMessage `json:"data"`
	Event
}

// Conn is a connection to one mpv. Its methods can be called from several
// goroutines at once.
type Conn struct {
	rw     io.ReadWriteCloser
	events chan Event
	done   chan struct{}

	write sync.Mutex // one command written at a time

	mu      sync.Mutex
	next    int64
	waiting map[int64]chan reply
	closed  bool
}

// RandomAddress returns a new address for --input-ipc-server, which no
// other program can guess.
func RandomAddress() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return address("cinearr-" + hex.EncodeToString(b))
}

// Dial connects to the mpv listening on address, trying again until ctx
// ends: mpv opens it shortly after its start.
func Dial(ctx context.Context, address string) (*Conn, error) {
	for {
		rw, err := dial(address)
		if err == nil {
			return New(rw), nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("mpv does not answer: %w", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// New drives mpv over an open connection.
func New(rw io.ReadWriteCloser) *Conn {
	c := &Conn{rw: rw, events: make(chan Event, 256), done: make(chan struct{}), waiting: map[int64]chan reply{}}
	go c.read()
	return c
}

// Events gives the events of mpv; it is closed with the connection. The
// events nobody reads are dropped: they never hold the answers back.
func (c *Conn) Events() <-chan Event { return c.events }

// Done is closed when mpv has gone (closed or crashed) or after Close.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close ends the connection; mpv goes on playing.
func (c *Conn) Close() error {
	err := c.rw.Close()
	<-c.done
	return err
}

func (c *Conn) read() {
	r := bufio.NewReaderSize(c.rw, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		var m reply
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if m.Event.Event != "" {
			m.Event.Data = m.Data // decoded in the field of the answers
			select {
			case c.events <- m.Event:
			default:
			}
			continue
		}
		c.mu.Lock()
		ch := c.waiting[m.RequestID]
		delete(c.waiting, m.RequestID)
		c.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
	_ = c.rw.Close()
	c.mu.Lock()
	c.closed = true
	for id, ch := range c.waiting {
		close(ch)
		delete(c.waiting, id)
	}
	c.mu.Unlock()
	close(c.events)
	close(c.done)
}

// Command runs a command of mpv and returns its data.
func (c *Conn) Command(ctx context.Context, args ...any) (json.RawMessage, error) {
	ch := make(chan reply, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	c.next++
	id := c.next
	c.waiting[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}
	b, err := json.Marshal(map[string]any{"command": args, "request_id": id})
	if err != nil {
		forget()
		return nil, err
	}
	c.write.Lock()
	_, err = c.rw.Write(append(b, '\n'))
	c.write.Unlock()
	if err != nil {
		forget()
		return nil, ErrClosed
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, ErrClosed
		}
		if m.Error != "" && m.Error != "success" {
			return nil, fmt.Errorf("mpv: %s", m.Error)
		}
		return m.Data, nil
	case <-ctx.Done():
		forget()
		return nil, ctx.Err()
	}
}

// Get reads a property into v.
func (c *Conn) Get(ctx context.Context, name string, v any) error {
	data, err := c.Command(ctx, "get_property", name)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// Set changes a property.
func (c *Conn) Set(ctx context.Context, name string, v any) error {
	_, err := c.Command(ctx, "set_property", name, v)
	return err
}

// Observe asks for an event at each change of a property.
func (c *Conn) Observe(ctx context.Context, id int64, name string) error {
	_, err := c.Command(ctx, "observe_property", id, name)
	return err
}
