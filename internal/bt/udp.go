package bt

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"cinearr/internal/bt/dht"
	"cinearr/internal/bt/utp"
)

// The UDP port of the client: the DHT and the connections in µTP. It has the
// number of the TCP port, and is closed while the downloads go through the
// proxy: a packet sent beside the proxy would show the real address.

// udpPort is the open port.
type udpPort struct {
	s    *Session
	conn *net.UDPConn
	dht  *dht.Server // nil when it is turned off
	utp  *utp.Socket // same
}

// openUDP opens the port when the settings need it.
func (s *Session) openUDP(cfg Config) *udpPort {
	if cfg.Proxy.URL() != nil || !cfg.DHT && !cfg.UTP {
		return nil
	}
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: max(cfg.Port, 0)})
	if err != nil {
		// taken by another program: the DHT and our calls work from any port
		s.logf("[bt] UDP port %d not available: %v", cfg.Port, err)
		if conn, err = net.ListenUDP("udp", nil); err != nil {
			s.logf("[bt] no UDP port: %v", err)
			return nil
		}
	}
	u := &udpPort{s: s, conn: conn}
	if cfg.DHT {
		state, _ := os.ReadFile(s.dhtFile())
		u.dht = dht.New(dht.Options{State: state, Bootstrap: dht.Bootstrap, IPv6: hasIPv6(), Send: u.send, Logf: s.logf})
	}
	if cfg.UTP {
		u.tune()
		u.utp = utp.New(u.send)
		go s.take(u.utp.Accept)
	}
	go u.read()
	return u
}

// tune asks for room for the packets that arrive while those before are
// read; the system may give less.
func (u *udpPort) tune() {
	_ = u.conn.SetReadBuffer(4 << 20)
	_ = u.conn.SetWriteBuffer(1 << 20)
}

func (s *Session) dhtFile() string { return filepath.Join(s.dir, "dht.json") }

// send writes a packet.
func (u *udpPort) send(b []byte, to netip.AddrPort) error {
	_, err := u.conn.WriteToUDPAddrPort(b, to)
	return err
}

func (u *udpPort) read() {
	buf := make([]byte, 4096)
	for fails := 0; fails < 100; {
		n, from, err := u.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			// Windows reports here that an earlier packet reached nobody
			if isClosed(err) {
				return
			}
			fails++
			continue
		}
		fails = 0
		u.take(buf[:n], from)
	}
}

// take gives a packet to the one it is for. As a last resort, an unexpected
// error costs this packet, not the application.
func (u *udpPort) take(b []byte, from netip.AddrPort) {
	defer func() {
		if e := recover(); e != nil {
			u.s.oddity("packet left out, unexpected error: %v (%s)", e, origin())
		}
	}()
	switch {
	case len(b) == 0:
	case b[0] == 'd': // a dictionary; µTP starts with its version and type
		if u.dht != nil {
			u.dht.Handle(b, from)
		}
	case u.utp != nil:
		u.utp.Handle(b, from)
	}
}

// closeUDP closes the port at once, then ends what used it; the nodes known
// are kept for the next time.
func (s *Session) closeUDP(u *udpPort) {
	if u == nil {
		return
	}
	u.conn.Close()
	if u.utp != nil {
		u.utp.Close()
	}
	if u.dht != nil {
		u.dht.Close()
		s.saveDHT(u)
	}
}

func (s *Session) saveDHT(u *udpPort) {
	if u.dht == nil {
		return
	}
	tmp := s.dhtFile() + ".tmp"
	if os.WriteFile(tmp, u.dht.State(), 0o644) == nil {
		_ = os.Rename(tmp, s.dhtFile())
	}
}

// port is the number of the open port.
func (u *udpPort) port() int { return u.conn.LocalAddr().(*net.UDPAddr).Port }

// hasIPv6 reports whether this computer has an IPv6 address of the
// Internet.
func hasIPv6() bool {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() == nil && n.IP.IsGlobalUnicast() && !n.IP.IsPrivate() {
			return true
		}
	}
	return false
}

// utpSocket gives the connections in µTP, nil when it is turned off.
func (s *Session) utpSocket() *utp.Socket {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.udp == nil {
		return nil
	}
	return s.udp.utp
}

// dhtNode is our node of the DHT, nil when there is none.
func (s *Session) dhtNode() *dht.Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.udp == nil {
		return nil
	}
	return s.udp.dht
}

// States of the DHT, for the client or for a torrent.
const (
	DHTOn      = "on"      // the client: running
	DHTOff     = "off"     // turned off in the settings
	DHTProxy   = "proxy"   // off: the downloads go through the proxy
	DHTPrivate = "private" // a torrent: private, only told to its trackers
	DHTWaiting = "waiting" // a torrent: not searched yet
	DHTWorking = "working" // a torrent: searched
)

// DHT is the state of the DHT and the number of nodes known.
func (s *Session) DHT() (state string, nodes int) {
	s.mu.Lock()
	state = s.dhtStateLocked()
	u := s.udp
	s.mu.Unlock()
	if state == DHTOn && u != nil && u.dht != nil {
		nodes = u.dht.Nodes()
	}
	return state, nodes
}

func (s *Session) dhtStateLocked() string {
	switch {
	case !s.cfg.DHT:
		return DHTOff
	case s.cfg.Proxy.URL() != nil:
		return DHTProxy
	}
	return DHTOn
}

// TorrentDHT is the state of the DHT for a torrent, and the number of peers
// it gave.
func (s *Session) TorrentDHT(hash string) (state string, peers int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.find(hash)
	if err != nil {
		return "", 0, err
	}
	switch state = s.dhtStateLocked(); {
	case !t.open():
		return DHTPrivate, 0, nil
	case state != DHTOn:
		return state, 0, nil
	case t.run == nil || !t.stats.DHTAsked:
		return DHTWaiting, 0, nil
	}
	return DHTWorking, t.stats.DHTPeers, nil
}

// ---------------------------------------------------------------------------
// The search of a torrent

// source tells where the address of a peer comes from.
type source uint8

const (
	fromTracker source = 1 << iota
	fromDHT
	fromPex
)

// foundPeers is what a search gives to the loop of a torrent.
type foundPeers struct {
	peers []netip.AddrPort
	done  bool
	nodes int // that answered
}

// open reports whether the torrent may be told to others than its trackers:
// never a private one (BEP 27), nor one of a private site, even before its
// metadata tell it. A magnet link of a version that did not note where it
// came from waits for its metadata. A cross-seed only goes through its
// tracker.
func (t *Torrent) open() bool {
	switch {
	case t.private || t.seedOnly:
		return false
	case t.meta != nil:
		return !t.meta.Private
	}
	return t.public
}

func (r *runner) open() bool {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.t.open()
}

// searchDHT looks for peers in the DHT from time to time: often while the
// torrent has none, then only to stay known.
func (r *runner) searchDHT(now time.Time) {
	if r.searching || now.Before(r.nextSearch) {
		return
	}
	node := r.s.dhtNode()
	if node == nil || !r.open() {
		r.nextSearch = now.Add(2 * time.Second)
		return
	}
	if node.Nodes() == 0 {
		r.nextSearch = now.Add(time.Second)
		return
	}
	r.searching = true
	port := r.s.Port()
	if port > 0 {
		port = r.s.announced()
	}
	go func() {
		tell := func(f foundPeers) {
			select {
			case r.found <- f:
			case <-r.ctx.Done():
			}
		}
		n := node.Search(r.dhtCtx, r.t.hash, port, func(a []netip.AddrPort) { tell(foundPeers{peers: a}) })
		tell(foundPeers{done: true, nodes: n})
	}()
}

func (r *runner) dhtFound(f foundPeers) {
	if f.done {
		r.searching = false
		if f.nodes > 0 {
			r.dhtAsked = true
		}
		r.searches++
		wait := 15 * time.Minute
		if !r.seed && len(r.peers) < 10 {
			wait = min(10*time.Second<<min(r.searches-1, 6), 5*time.Minute)
		}
		r.nextSearch = time.Now().Add(wait)
		return
	}
	if !r.open() || r.dhtCtx.Err() != nil {
		return // private, as its metadata told since
	}
	for _, a := range f.peers {
		if r.addPeer(a.String(), fromDHT) {
			r.dhtPeers++
		}
	}
	r.connect()
}

// addPeer notes the address of a peer; it reports whether it is new.
func (r *runner) addPeer(addr string, from source) bool {
	if c := r.known[addr]; c != nil {
		if c.from == fromPex && from != fromPex {
			r.pexKnown--
		}
		c.from |= from
		return false
	}
	if len(r.known) >= maxKnown {
		return false
	}
	r.known[addr] = &candidate{from: from}
	return true
}

// closeToOthers is called when the metadata of a magnet link tell that the
// torrent is private: only the peers of its trackers are kept.
func (r *runner) closeToOthers() {
	r.stopDHT()
	r.dhtAsked, r.dhtPeers = false, 0
	for p := range r.peers {
		if c := r.known[p.addr]; c == nil || c.from&fromTracker == 0 {
			r.drop(p)
		}
	}
	for a, c := range r.known {
		if c.from&fromTracker == 0 {
			delete(r.known, a)
		}
	}
	r.pexKnown = 0
}

// peerPort is the message "port": the node of the DHT of a peer.
func (r *runner) peerPort(p *peer, port uint16) {
	a, err := netip.ParseAddrPort(p.conn.RemoteAddr().String())
	if node := r.s.dhtNode(); err == nil && node != nil && r.open() {
		node.AddNode(netip.AddrPortFrom(a.Addr(), port))
	}
}

// dhtNumber is the UDP port of our node of the DHT, 0 when there is none.
func (s *Session) dhtNumber() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.udp == nil || s.udp.dht == nil {
		return 0
	}
	return s.udp.port()
}

func isClosed(err error) bool { return errors.Is(err, net.ErrClosed) }
