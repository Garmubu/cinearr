// Package portmap asks the router of the local network to open the ports of
// the integrated client, so that the peers of the Internet can call it: by
// UPnP (IGD 1 and 2), then by NAT-PMP and PCP when UPnP does not do it.
//
// The answers of the local network are not trusted: only those of the
// router are read, within limits of size and of time. An opening made by
// another program or for another device is never replaced nor removed.
package portmap

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// description names our openings in the list of the router.
	description = "Cinearr"
	// lease is how long an opening is asked for; it is renewed at half of
	// it, and ends by itself if Cinearr could not withdraw it.
	lease = time.Hour
	// closing is the longest time taken to withdraw the openings when
	// Cinearr closes.
	closing = 2 * time.Second
	// attemptLimit and withdrawLimit bound the exchanges with a router.
	attemptLimit  = 45 * time.Second
	withdrawLimit = 10 * time.Second
)

// Ports are the ports the client listens on (0: none in this protocol).
type Ports struct{ TCP, UDP int }

func (p Ports) none() bool { return p.TCP <= 0 && p.UDP <= 0 }

// Network is how the router is reached; the tests have one of their own.
type Network struct {
	// Route gives the router that leads to the Internet and our address on
	// its network; nil: no router is ever asked.
	Route func() (router, client netip.Addr, ok bool)
	// SSDP is where the UPnP devices listen.
	SSDP netip.AddrPort
	// PMP is the port of NAT-PMP and of PCP on the router.
	PMP uint16
}

// System is the network of this computer.
var System = Network{Route: route, SSDP: netip.MustParseAddrPort("239.255.255.250:1900"), PMP: 5351}

// link is where this computer stands: its router and its address there.
type link struct{ router, client netip.Addr }

// opening is a port of the router that leads to this computer.
type opening struct {
	Method    string     `json:"method"` // name of the method that made it
	Router    netip.Addr `json:"router"`
	Client    netip.Addr `json:"client"`
	Protocol  string     `json:"protocol"` // TCP or UDP
	Inside    int        `json:"inside"`
	Outside   int        `json:"outside"`
	Permanent bool       `json:"permanent,omitempty"` // the router gives no limited time
}

// granted is what a router accepted.
type granted struct {
	outside int
	lease   time.Duration
	// public tells that the router has an address of the Internet: behind
	// another router, or an address shared by the provider, the port may
	// not be reached.
	public bool
}

// method is a way to ask a router.
type method interface {
	name() string
	// open opens or renews the ports, at the first number it can among
	// those given.
	open(ctx context.Context, want Ports, numbers []int) (granted, error)
	// remove withdraws an opening if it is still ours.
	remove(ctx context.Context, o opening) error
}

var (
	errTaken  = errors.New("port taken")
	errAnswer = errors.New("invalid answer")
	errSilent = errors.New("no answer")
)

// Mapper keeps the ports open while the client runs.
type Mapper struct {
	file    string // remembers the openings, to withdraw at the next start those left
	logf    func(format string, args ...any)
	changed func()
	net     Network
	every   time.Duration // between two looks at the network

	mu      sync.Mutex
	want    Ports
	seen    granted // zero: not open
	running bool
	closed  bool
	cancel  context.CancelFunc // of the exchange in progress
	next    time.Time          // of the next request
	awake   time.Time          // last sign of life of the loop

	kick, quit, done chan struct{}

	// what follows belongs to the loop
	saved  saved
	upnp   *igd // the router found by UPnP, kept for the renewals
	method string
	said   string
}

// saved is the content of the file.
type saved struct {
	Nonce    []byte    `json:"nonce,omitempty"` // proves to a PCP router that an opening is ours
	Openings []opening `json:"openings,omitempty"`
}

// New prepares a mapper; nothing is sent before Set. changed is called when
// the port seen from the Internet changes.
func New(file string, logf func(format string, args ...any), changed func()) *Mapper {
	return &Mapper{file: file, logf: logf, changed: changed, net: System, every: 30 * time.Second,
		kick: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
}

// Set gives the ports to keep open. Those open for others are withdrawn;
// without any port, nothing more is sent after that.
func (m *Mapper) Set(p Ports) {
	m.mu.Lock()
	if m.closed || p == m.want || m.net.Route == nil {
		m.mu.Unlock()
		return
	}
	m.want = p
	was := m.seen.outside
	m.seen = granted{}
	if m.cancel != nil {
		m.cancel()
	}
	if !m.running {
		m.running = true
		go m.loop()
	}
	m.mu.Unlock()
	select {
	case m.kick <- struct{}{}:
	default:
	}
	if was != 0 {
		m.changed()
	}
}

// Outside is the port of the router that leads to us, 0 when there is none.
func (m *Mapper) Outside() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen.outside
}

// Open is the port open on the Internet, 0 when none is known to be: the
// router accepted, and has an address of the Internet.
func (m *Mapper) Open() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.seen.public {
		return 0
	}
	return m.seen.outside
}

// Close withdraws the openings, within two seconds.
func (m *Mapper) Close() {
	m.mu.Lock()
	running := m.running && !m.closed
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	if !running {
		return
	}
	close(m.quit)
	select {
	case <-m.done:
	case <-time.After(closing + 200*time.Millisecond):
	}
}

// begin starts an exchange, which Set and Close interrupt.
func (m *Mapper) begin() (context.Context, context.CancelFunc, Ports) {
	m.mu.Lock()
	defer m.mu.Unlock()
	limit := attemptLimit
	if m.want.none() {
		limit = withdrawLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	if m.closed {
		cancel()
	}
	m.cancel = cancel
	return ctx, cancel, m.want
}

func (m *Mapper) loop() {
	defer close(m.done)
	m.load()
	var (
		last    Ports // asked last
		at      link
		expires time.Time // of what the router granted
		fails   int
	)
	tick := time.NewTicker(m.every)
	defer tick.Stop()
	for {
		slept, due := m.wake()
		ctx, cancel, want := m.begin()
		switch here, ok := m.link(want); {
		case want.none():
			if last != want {
				m.withdraw(ctx, func(opening) bool { return true })
				m.say("port no longer asked for")
			}
			last = want
		case !ok:
			// no network, or no router: looked at again at each tick
			if at != here || last != want {
				m.see(want, granted{})
				m.say("port not opened: no router between this computer and the Internet")
			}
			at, last = here, want
		case want != last || here != at || slept || due:
			if want != last || here != at || slept {
				// the router may be another one, or have forgotten us
				fails, expires, m.upnp = 0, time.Time{}, nil
			}
			g, err := m.open(ctx, here, want)
			if ctx.Err() != nil && m.interrupted(want) {
				break // Set or Close: the loop goes on at once
			}
			at, last = here, want
			if err == nil {
				fails, expires = 0, now().Add(g.lease)
				m.later(g.lease / 2)
				m.see(want, g)
				break
			}
			m.later(min(time.Minute<<min(2*fails, 10), time.Hour))
			fails++
			if !now().Before(expires) { // else the last opening still stands
				m.see(want, granted{})
			}
			m.say("port not opened: " + err.Error())
		}
		cancel()
		m.rest()
		select {
		case <-m.quit:
			ctx, cancel := context.WithTimeout(context.Background(), closing)
			m.withdraw(ctx, func(opening) bool { return true })
			cancel()
			return
		case <-m.kick:
		case <-tick.C:
		}
	}
}

// later sets the time of the next request.
func (m *Mapper) later(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next = now().Add(d)
}

// rest and wake frame the time the loop spends waiting. Longer than it
// should, the computer slept: its openings may be over, and its network
// another one.
func (m *Mapper) rest() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.awake = now()
}

func (m *Mapper) wake() (slept, due bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.awake.IsZero() && now().Sub(m.awake) > m.every+time.Minute, !now().Before(m.next)
}

// now is the time of the clock, which goes on while the computer sleeps.
func now() time.Time { return time.Now().Round(0) }

// interrupted reports that what was asked is no longer wanted.
func (m *Mapper) interrupted(want Ports) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed || m.want != want
}

func (m *Mapper) link(want Ports) (link, bool) {
	if want.none() {
		return link{}, false
	}
	r, c, ok := m.net.Route()
	if !ok {
		return link{}, false
	}
	return link{r, c}, true
}

// see notes what the router granted for these ports.
func (m *Mapper) see(want Ports, g granted) {
	m.mu.Lock()
	if m.closed || m.want != want {
		m.mu.Unlock()
		return
	}
	was := m.seen.outside
	m.seen = g
	m.mu.Unlock()
	if was != g.outside {
		m.changed()
	}
}

// say logs a result, once as long as it stays the same.
func (m *Mapper) say(text string) {
	if text != m.said {
		m.said = text
		m.logf("[bt] router: %s", text)
	}
}

// methods are the ways to ask the router, the one that worked first.
func (m *Mapper) methods(at link) []method {
	all := []method{&upnp{m: m, at: at}, &natpmp{m: m, at: at}, &pcp{m: m, at: at}}
	slices.SortStableFunc(all, func(a, b method) int {
		rank := func(x method) int {
			if x.name() == m.method {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	return all
}

// open opens the ports, or renews them.
func (m *Mapper) open(ctx context.Context, at link, want Ports) (granted, error) {
	// what an earlier run or an earlier address left may hold our port
	m.withdraw(ctx, func(o opening) bool {
		return o.Router != at.router || o.Client != at.client || !o.leadsTo(want)
	})
	numbers := numbers(want)
	if n := m.Outside(); n != 0 && n != numbers[0] {
		numbers = slices.Insert(numbers, 0, n)
	}
	var failed []string
	for _, x := range m.methods(at) {
		g, err := x.open(ctx, want, numbers)
		if err != nil {
			if ctx.Err() != nil {
				return granted{}, errSilent
			}
			failed = append(failed, x.name()+": "+err.Error())
			continue
		}
		m.method = x.name()
		m.withdraw(ctx, func(o opening) bool { return o.Method != x.name() || o.Outside != g.outside })
		text := fmt.Sprintf("port %d open (%s)", g.outside, x.name())
		if inside := max(want.TCP, want.UDP); want.TCP > 0 && g.outside != want.TCP || want.TCP <= 0 && g.outside != want.UDP {
			text += fmt.Sprintf(", as %d was not available", inside)
		}
		if !g.public {
			text += "; the router has no public address: another router or the provider may keep it closed"
		}
		m.say(text)
		return g, nil
	}
	return granted{}, errors.New(strings.Join(failed, "; "))
}

func (o opening) leadsTo(p Ports) bool {
	return o.Protocol == "TCP" && o.Inside == p.TCP || o.Protocol == "UDP" && o.Inside == p.UDP
}

// numbers are the ports to ask for: our own, then one in each quarter of the
// numbers, as a provider that shares an address between four customers gives
// only one of them to each.
func numbers(p Ports) []int {
	own := p.TCP
	if own <= 0 {
		own = p.UDP
	}
	out := []int{own}
	for _, first := range []int{49152, 32768, 16384} {
		out = append(out, first+mrand.IntN(16384))
	}
	return append(out, 5000+mrand.IntN(11000))
}

// each calls f for the protocols wanted.
func (p Ports) each(f func(protocol string, inside int) error) error {
	if p.TCP > 0 {
		if err := f("TCP", p.TCP); err != nil {
			return err
		}
	}
	if p.UDP > 0 {
		return f("UDP", p.UDP)
	}
	return nil
}

// ---------------------------------------------------------------------------
// The openings made

func (m *Mapper) load() {
	b, err := os.ReadFile(m.file)
	if err == nil && json.Unmarshal(b, &m.saved) != nil {
		m.saved = saved{}
	}
	if len(m.saved.Nonce) != 12 {
		m.saved.Nonce = make([]byte, 12)
		_, _ = rand.Read(m.saved.Nonce)
	}
}

func (m *Mapper) save() {
	b, err := json.Marshal(m.saved)
	if err != nil {
		return
	}
	tmp := m.file + ".tmp"
	if err = os.WriteFile(tmp, b, 0o600); err == nil {
		err = os.Rename(tmp, m.file)
	}
	if err != nil {
		m.logf("[bt] router: openings not saved: %v", err)
	}
}

// note remembers an opening before it is asked for: the answer may be lost.
func (m *Mapper) note(o opening) {
	if slices.Contains(m.saved.Openings, o) {
		return
	}
	m.saved.Openings = slices.DeleteFunc(m.saved.Openings, func(x opening) bool { return x.same(o) })
	if len(m.saved.Openings) < 32 {
		m.saved.Openings = append(m.saved.Openings, o)
	}
	m.save()
}

func (m *Mapper) forget(o opening) {
	n := len(m.saved.Openings)
	m.saved.Openings = slices.DeleteFunc(m.saved.Openings, func(x opening) bool { return x.same(o) })
	if len(m.saved.Openings) != n {
		m.save()
	}
}

// same reports that two records are about one opening: UPnP has one for each
// port of the router, the others one for each port of ours.
func (o opening) same(x opening) bool {
	return o.Method == x.Method && o.Router == x.Router && o.Client == x.Client && o.Protocol == x.Protocol &&
		(o.Method == methodUPnP && o.Outside == x.Outside || o.Method != methodUPnP && o.Inside == x.Inside)
}

// withdraw removes the openings chosen, one after the other: the list of
// some routers moves when one leaves. One that could not be removed ends by
// itself, unless the router gave it without a limit of time: it is then kept
// for the next time.
func (m *Mapper) withdraw(ctx context.Context, which func(opening) bool) {
	var list []opening
	for _, o := range m.saved.Openings {
		if which(o) {
			list = append(list, o)
		}
	}
	if len(list) == 0 {
		return
	}
	router, client, ok := m.net.Route()
	at := link{router, client}
	methods := m.methods(at)
	for _, o := range list {
		err := errSilent // on another network
		if ok && o.Router == router {
			if o.Method == methodUPnP && m.upnp == nil {
				m.upnp, _ = discover(ctx, m.net, at)
			}
			for _, x := range methods {
				if x.name() == o.Method {
					err = x.remove(ctx, o)
				}
			}
		}
		if err == nil || !o.Permanent {
			m.forget(o)
		}
	}
}
