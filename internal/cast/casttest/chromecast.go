package casttest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"

	"cinearr/internal/cast"
)

// Chromecast is a Chromecast. Its fields are set before it starts, or changed with Do.
type Chromecast struct {
	Name string
	// Can is what it announces that it can do ("ca"), 4101 when it is empty.
	Can string
	// Deaf does not reach the video, Unable does and does not play it.
	Deaf, Unable bool
	// Busy refuses to start its player, and Late says that it starts before it runs.
	Busy, Late bool
	// Fixed has no volume of its own.
	Fixed bool
	// Seconds is the duration of the videos, and Speed the seconds that pass in one.
	Seconds, Speed float64

	mu       sync.Mutex
	asked    int // searches
	links    map[net.Conn]bool
	pongs    int
	actions  []string
	session  string // of its player, "" when it does not run
	ready    time.Time
	load     map[string]any // of the last video
	number   int            // of the video
	state    string
	reason   string
	at       float64
	since    time.Time
	volume   float64
	read     []byte
	subtitle string
	ln       net.Listener
}

// Start starts the device; Network leads to it.
func (c *Chromecast) Start() error {
	c.Name, c.Can = orDefault(c.Name, "Télé \\ salon"), orDefault(c.Can, "4101")
	c.Seconds, c.Speed = orDefault(c.Seconds, 5400), orDefault(c.Speed, 1)
	c.links, c.state, c.volume = map[net.Conn]bool{}, "IDLE", .1
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	about := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, about, about, key.Public(), key)
	if err != nil {
		return err
	}
	c.ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}}})
	if err != nil {
		return err
	}
	go func() {
		for {
			conn, err := c.ln.Accept()
			if err != nil {
				return
			}
			c.Do(func() { c.links[conn] = true })
			go c.talk(conn)
		}
	}()
	return nil
}

// Off is a device that is unplugged.
func (c *Chromecast) Off() {
	_ = c.ln.Close()
	c.Drop()
}

// Drop cuts its connections, as a network that fails: what it plays goes on.
func (c *Chromecast) Drop() { c.Do(c.hangUp) }

// Restart is a device that is unplugged a moment: it plays nothing any more.
func (c *Chromecast) Restart() {
	c.Do(func() {
		c.hangUp()
		c.session, c.number, c.state = "", 0, "IDLE"
	})
}

func (c *Chromecast) hangUp() {
	for conn := range c.links {
		_ = conn.Close()
	}
	clear(c.links)
}

// Do changes the device while it runs.
func (c *Chromecast) Do(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
}

// Network is that of a computer next to the device, without a DLNA television.
func (c *Chromecast) Network() cast.Network {
	return Together(nil, c)
}

// Together is the network of a television and of a Chromecast; one of them may be nil.
func Together(t *Television, c *Chromecast) cast.Network {
	n := cast.Network{
		SSDP:   "127.0.0.1:9",
		MDNS:   func(context.Context, *net.Interface) ([]*mdns.ServiceEntry, error) { return nil, nil },
		Near:   func(a netip.Addr) bool { return a.IsLoopback() },
		Second: 30 * time.Millisecond, // the time flies
		Addresses: func() ([]netip.Addr, []net.Interface, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, []net.Interface{{Name: "test"}}, nil
		},
	}
	if t != nil {
		n.SSDP = t.ssdp.LocalAddr().String()
	}
	if c != nil {
		n.MDNS = c.announce
	}
	return n
}

// announce gives the device as it announces itself, among other things.
func (c *Chromecast) announce(context.Context, *net.Interface) ([]*mdns.ServiceEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	port := c.ln.Addr().(*net.TCPAddr).Port
	entry := func(name string, ip net.IP, port int, text ...string) *mdns.ServiceEntry {
		return &mdns.ServiceEntry{Name: name, AddrV4: ip, Port: port, InfoFields: text}
	}
	here := net.IPv4(127, 0, 0, 1)
	return []*mdns.ServiceEntry{
		entry("Printer._ipp._tcp.local.", here, 631),
		entry("Speaker._googlecast._tcp.local.", here, port, "id=1", "fn=Speaker", "md=Speaker", "ca=2052"),
		entry("Far._googlecast._tcp.local.", net.IPv4(8, 8, 8, 8), port, "id=2", "fn=Far"),
		entry("Nowhere._googlecast._tcp.local.", nil, 0),
		entry("Chromecast-abc._googlecast._tcp.local.", here, port, "id=abc", "fn="+written(c.Name), "md=Chromecast Ultra", "ca="+c.Can),
	}, nil
}

// written is a text as the module that reads the announces gives it.
func written(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch {
		case s[i] == '\\':
			b.WriteString(`\\`)
		case s[i] >= 128:
			b.WriteString(`\` + string([]byte{'0' + s[i]/100, '0' + s[i]/10%10, '0' + s[i]%10}))
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// Counts are the searches that reached it, its connections, and the answers to its calls.
func (c *Chromecast) Counts() (searches, connections, pongs int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked, len(c.links), c.pongs
}

// Actions are the requests that change something.
func (c *Chromecast) Actions() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.actions)
}

// Given is what it was given: the request LOAD, what it read of the video, and the subtitle.
func (c *Chromecast) Given() (load map[string]any, video []byte, subtitle string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load, slices.Clone(c.read), c.subtitle
}

// Shows is the state of the video, its position, and the volume of the device.
func (c *Chromecast) Shows() (state string, seconds, volume float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state, c.position(), c.volume
}

// Take starts another program there, for somebody else; a video when session is "".
func (c *Chromecast) Take(session string) {
	c.Do(func() {
		if c.session = orDefault(session, c.session); session == "" {
			c.number++
			c.set("PLAYING")
		}
	})
	c.tell()
}

// Press pauses the video, or plays it, from its own remote control.
func (c *Chromecast) Press(state string) {
	c.Do(func() { c.set(state) })
	c.tell()
}

func (c *Chromecast) position() float64 {
	if c.state == "PLAYING" {
		return min(c.at+time.Since(c.since).Seconds()*c.Speed, c.Seconds)
	}
	return c.at
}

func (c *Chromecast) set(state string) { c.at, c.since, c.state = c.position(), time.Now(), state }

// tell sends the status of the device, and of its video, to everybody.
func (c *Chromecast) tell() {
	c.mu.Lock()
	links := make([]net.Conn, 0, len(c.links))
	for l := range c.links {
		links = append(links, l)
	}
	status, videos, program := c.programs(), c.videos(), "web-"+c.session
	c.mu.Unlock()
	for _, l := range links {
		_ = say(l, "receiver-0", "*", receiver, map[string]any{"type": "RECEIVER_STATUS", "requestId": 0, "status": status})
		if len(videos) > 0 {
			_ = say(l, program, "*", video, map[string]any{"type": "MEDIA_STATUS", "requestId": 0, "status": videos})
		}
	}
}

const (
	connection = "urn:x-cast:com.google.cast.tp.connection"
	heartbeat  = "urn:x-cast:com.google.cast.tp.heartbeat"
	receiver   = "urn:x-cast:com.google.cast.receiver"
	video      = "urn:x-cast:com.google.cast.media"
)

func (c *Chromecast) programs() map[string]any {
	kind := "attenuation"
	if c.Fixed {
		kind = "fixed"
	}
	out := map[string]any{"volume": map[string]any{"level": c.volume, "muted": false, "controlType": kind, "stepInterval": .05}}
	if c.session != "" && time.Now().After(c.ready) {
		out["applications"] = []any{map[string]any{"appId": map[bool]string{true: "CC1AD845", false: "OTHER"}[strings.HasPrefix(c.session, "session")],
			"displayName": "Default Media Receiver", "sessionId": c.session, "transportId": "web-" + c.session,
			"namespaces": []any{map[string]any{"name": video}}}}
	}
	return out
}

func (c *Chromecast) videos() []any {
	if c.number == 0 {
		return []any{}
	}
	if c.state == "PLAYING" && c.position() >= c.Seconds {
		c.set("IDLE")
		c.reason = "FINISHED"
	}
	media := map[string]any{"duration": c.Seconds}
	if of, _ := c.load["media"].(map[string]any); of != nil {
		media["contentId"], media["contentType"] = of["contentId"], of["contentType"]
	}
	out := map[string]any{"mediaSessionId": c.number, "playerState": c.state, "currentTime": c.position(), "playbackRate": 1,
		"supportedMediaCommands": 12303, "volume": map[string]any{"level": 1, "muted": false}, "media": media}
	if c.state == "IDLE" {
		out["idleReason"] = c.reason
	}
	return []any{out}
}

func (c *Chromecast) talk(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		c.Do(func() { delete(c.links, conn) })
	}()
	joined := map[string]bool{}
	_ = say(conn, "Tr@n$p0rt-0", "Tr@n$p0rt-0", heartbeat, map[string]any{"type": "PING"})
	for {
		from, to, about, payload, err := listen(conn)
		if err != nil {
			return
		}
		var in map[string]any
		if json.Unmarshal([]byte(payload), &in) != nil {
			return
		}
		kind, _ := in["type"].(string)
		id := in["requestId"]
		switch about {
		case connection:
			joined[to] = kind == "CONNECT"
			c.mu.Lock()
			unknown := to != "receiver-0" && to != "web-"+c.session
			c.mu.Unlock()
			if unknown {
				_ = say(conn, to, from, connection, map[string]any{"type": "CLOSE"})
			}
			continue
		case heartbeat:
			if kind == "PONG" {
				c.Do(func() { c.pongs++ })
			}
			continue
		}
		if !joined[to] {
			return // nobody it knows: it hangs up
		}
		answer := func(what map[string]any) {
			what["requestId"] = id
			_ = say(conn, to, from, about, what)
		}
		c.mu.Lock()
		if kind != "GET_STATUS" {
			c.actions = append(c.actions, kind)
		}
		program := "web-" + c.session
		switch {
		case about == receiver:
			c.device(kind, in)
			busy, starts := c.Busy && kind == "LAUNCH", c.ready
			c.mu.Unlock()
			if busy {
				answer(map[string]any{"type": "LAUNCH_ERROR", "reason": "NOT_ALLOWED"})
				continue
			}
			if !c.Late {
				time.Sleep(time.Until(starts))
			}
			c.mu.Lock()
			status := c.programs()
			c.mu.Unlock()
			answer(map[string]any{"type": "RECEIVER_STATUS", "status": status})
			if kind != "GET_STATUS" {
				c.tell()
			}
			continue
		case about != video || to != program:
			c.mu.Unlock()
			answer(map[string]any{"type": "INVALID_REQUEST", "reason": "INVALID_COMMAND"})
			continue
		case kind == "LOAD":
			c.load = in
			c.mu.Unlock()
			if !c.open(in) {
				answer(map[string]any{"type": "LOAD_FAILED", "detailedErrorCode": 905})
				continue
			}
			c.mu.Lock()
		case kind == "PAUSE":
			c.set("PAUSED")
		case kind == "PLAY":
			c.set("PLAYING")
		case kind == "SEEK":
			c.at, _ = in["currentTime"].(float64)
			c.since = time.Now()
		}
		if n, ok := in["mediaSessionId"].(float64); ok && int(n) != c.number {
			c.mu.Unlock()
			answer(map[string]any{"type": "INVALID_REQUEST", "reason": "INVALID_MEDIA_SESSION_ID"})
			continue
		}
		status := c.videos()
		c.mu.Unlock()
		answer(map[string]any{"type": "MEDIA_STATUS", "status": status})
	}
}

// device follows a request about the device itself.
func (c *Chromecast) device(kind string, in map[string]any) {
	switch kind {
	case "LAUNCH":
		if c.session == "" && !c.Busy {
			c.session, c.ready = "session-1", time.Now().Add(50*time.Millisecond) // it takes its time
		}
	case "STOP":
		if in["sessionId"] == c.session {
			c.session, c.number, c.state, c.at = "", 0, "IDLE", 0
		}
	case "SET_VOLUME":
		v, _ := in["volume"].(map[string]any)
		c.volume, _ = v["level"].(float64)
	}
}

// open reads the video and its subtitle as the page of the player does.
func (c *Chromecast) open(in map[string]any) bool {
	c.mu.Lock()
	deaf, unable := c.Deaf, c.Unable
	c.mu.Unlock()
	media, _ := in["media"].(map[string]any)
	get := func(at any) ([]byte, bool) {
		r, err := http.NewRequest(http.MethodGet, at.(string), nil)
		if err != nil {
			return nil, false
		}
		r.Header.Set("Origin", "https://www.gstatic.com")
		r.Header.Set("Range", "bytes=0-")
		resp, err := client.Do(r)
		if err != nil {
			return nil, false
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return b, resp.Header.Get("Access-Control-Allow-Origin") == "*" && resp.StatusCode < 300
	}
	if deaf {
		return false
	}
	b, ok := get(media["contentId"])
	if !ok || unable {
		return false
	}
	var subtitle []byte
	if tracks, _ := media["tracks"].([]any); len(tracks) > 0 {
		if subtitle, ok = get(tracks[0].(map[string]any)["trackContentId"]); !ok {
			return false
		}
	}
	c.Do(func() {
		c.read, c.subtitle, c.at, c.state, c.reason = b, string(subtitle), 0, "BUFFERING", ""
		c.number++
	})
	time.AfterFunc(30*time.Millisecond, func() {
		c.Do(func() {
			if c.state == "BUFFERING" {
				c.set("PLAYING")
			}
		})
		c.tell()
	})
	return true
}

// say writes a CastMessage: the numbers and the texts of a protocol buffer.
func say(w io.Writer, from, to, about string, what map[string]any) error {
	payload, err := json.Marshal(what)
	if err != nil {
		return err
	}
	b := []byte{8, 0}
	for _, f := range []struct {
		field byte
		text  string
	}{{2, from}, {3, to}, {4, about}} {
		b = append(binary.AppendUvarint(append(b, f.field<<3|2), uint64(len(f.text))), f.text...)
	}
	b = append(binary.AppendUvarint(append(b, 5<<3, 0, 6<<3|2), uint64(len(payload))), payload...)
	_, err = w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
	return err
}

func listen(r io.Reader) (from, to, about, payload string, err error) {
	var size uint32
	if err = binary.Read(r, binary.BigEndian, &size); err != nil {
		return
	}
	b := make([]byte, size)
	if _, err = io.ReadFull(r, b); err != nil {
		return
	}
	for len(b) > 1 {
		field, kind := b[0]>>3, b[0]&7
		n, k := binary.Uvarint(b[1:])
		b = b[1+k:]
		if kind == 0 {
			continue
		}
		if kind != 2 || uint64(len(b)) < n {
			return from, to, about, payload, errors.New("not a message")
		}
		s := string(b[:n])
		b = b[n:]
		switch field {
		case 2:
			from = s
		case 3:
			to = s
		case 4:
			about = s
		case 6:
			payload = s
		}
	}
	return
}
