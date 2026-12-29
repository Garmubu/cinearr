package cast

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"cinearr/internal/diag"
)

// The protocol of the Chromecasts (Cast V2): messages in JSON, each in a protocol buffer
// (CastMessage) preceded by its length, over one TLS connection.

// message is a CastMessage: a text about a subject (its namespace), from a program to
// another. Those of a device are named receiver-0 for itself, and by a number of their
// own for the program that it runs.
type message struct {
	source, destination, namespace, payload string
}

const (
	sender   = "sender-cinearr"
	platform = "receiver-0"

	aboutLink     = "urn:x-cast:com.google.cast.tp.connection"
	aboutPulse    = "urn:x-cast:com.google.cast.tp.heartbeat"
	aboutReceiver = "urn:x-cast:com.google.cast.receiver"
	aboutMedia    = "urn:x-cast:com.google.cast.media"
)

// The fields of a CastMessage.
const (
	fieldVersion = 1 + iota
	fieldSource
	fieldDestination
	fieldNamespace
	fieldKind // of the payload: 0 is a text
	fieldText
)

// The ways a protocol buffer writes a value.
const wireNumber, wireLong, wireBytes, wireShort = 0, 1, 2, 5

func (m message) pack() []byte {
	var b []byte
	text := func(field int, s string) {
		b = append(b, byte(field<<3|wireBytes))
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	b = append(b, fieldVersion<<3|wireNumber, 0)
	text(fieldSource, m.source)
	text(fieldDestination, m.destination)
	text(fieldNamespace, m.namespace)
	b = append(b, fieldKind<<3|wireNumber, 0)
	text(fieldText, m.payload)
	return b
}

var errMessage = errors.New("a message that makes no sense")

func unpack(b []byte) (m message, err error) {
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return m, errMessage
		}
		b = b[n:]
		switch key & 7 {
		case wireNumber:
			if _, n = binary.Uvarint(b); n <= 0 {
				return m, errMessage
			}
		case wireLong:
			n = 8
		case wireShort:
			n = 4
		case wireBytes:
			size, k := binary.Uvarint(b)
			if k <= 0 || size > uint64(len(b)-k) {
				return m, errMessage
			}
			n = k + int(size)
			s := string(b[k:n])
			switch key >> 3 {
			case fieldSource:
				m.source = s
			case fieldDestination:
				m.destination = s
			case fieldNamespace:
				m.namespace = s
			case fieldText:
				m.payload = s
			}
		default:
			return m, errMessage
		}
		if n > len(b) {
			return m, errMessage
		}
		b = b[n:]
	}
	return m, nil
}

// maxMessage is the longest message that is read.
const maxMessage = 1 << 20

// readMessage reads a message and the length that precedes it.
func readMessage(r io.Reader) (message, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return message{}, err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > maxMessage {
		return message{}, errMessage
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return message{}, err
	}
	return unpack(b)
}

// answer is what a device says about its program or about the video.
type answer struct {
	Type      string          `json:"type"`
	RequestID int             `json:"requestId"`
	Reason    string          `json:"reason"`
	Detail    int             `json:"detailedErrorCode"`
	Status    json.RawMessage `json:"status"`

	from string
}

// link is the connection to a Chromecast.
type link struct {
	conn net.Conn
	hear func(answer) // what it says without being asked

	writing sync.Mutex

	mu      sync.Mutex
	last    int // number of the last request
	waiting map[int]chan answer
	err     error // the connection is over
	over    chan struct{}
}

// dial connects to a device of the local network. Its certificate is its own: nothing
// tells who it is but its address, as for any program that sends it a video.
func dial(ctx context.Context, to netip.AddrPort, hear func(answer)) (*link, error) {
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 4 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			if at, err := netip.ParseAddrPort(address); err != nil || !System.Near(at.Addr().Unmap()) {
				return errFar
			}
			return nil
		}},
		Config: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
	}
	c, err := d.DialContext(ctx, "tcp", to.String())
	if err != nil {
		return nil, err
	}
	l := &link{conn: c, hear: hear, waiting: map[int]chan answer{}, over: make(chan struct{})}
	go l.read()
	if err := l.join(platform); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

// close ends the connection.
func (l *link) close() { _ = l.conn.Close() }

func (l *link) read() {
	defer close(l.over)
	for {
		m, err := readMessage(l.conn)
		if err != nil {
			l.close()
			l.mu.Lock()
			l.err = err
			l.mu.Unlock()
			return
		}
		a := answer{from: m.source}
		if _ = json.Unmarshal([]byte(m.payload), &a); a.Type == "" {
			continue
		}
		if m.namespace == aboutPulse {
			if a.Type == "PING" { // without an answer, it hangs up
				_ = l.send(platform, aboutPulse, map[string]any{"type": "PONG"})
			}
			continue
		}
		l.mu.Lock()
		asked := l.waiting[a.RequestID]
		if a.RequestID != 0 {
			delete(l.waiting, a.RequestID)
		}
		l.mu.Unlock()
		if asked != nil && a.RequestID != 0 {
			asked <- a
		} else {
			diag.Debugf("[television] from %s: %s", m.source, m.payload)
		}
		l.hear(a)
	}
}

func (l *link) send(to, about string, what map[string]any) error {
	payload, err := json.Marshal(what)
	if err != nil {
		return err
	}
	b := message{source: sender, destination: to, namespace: about, payload: string(payload)}.pack()
	l.writing.Lock()
	defer l.writing.Unlock()
	_ = l.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = l.conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
	return err
}

// join opens the conversation with a program of the device.
func (l *link) join(program string) error {
	return l.send(program, aboutLink, map[string]any{"type": "CONNECT", "origin": map[string]any{}})
}

// ask sends a request, and waits for its answer.
func (l *link) ask(ctx context.Context, to, about string, what map[string]any) (answer, error) {
	c := make(chan answer, 1)
	l.mu.Lock()
	l.last++
	id := l.last
	l.waiting[id] = c
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.waiting, id)
		l.mu.Unlock()
	}()
	what["requestId"] = id
	if err := l.send(to, about, what); err != nil {
		return answer{}, err
	}
	select {
	case a := <-c:
		return a, nil
	case <-l.over:
		l.mu.Lock()
		defer l.mu.Unlock()
		return answer{}, fmt.Errorf("connection lost: %w", l.err)
	case <-ctx.Done():
		return answer{}, fmt.Errorf("%v: %w", what["type"], ctx.Err())
	}
}
