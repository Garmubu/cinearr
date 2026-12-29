// Package dht is a node of the BitTorrent DHT (BEP 5), the network in which
// the clients find the peers of a torrent without a tracker, over IPv4 and
// IPv6 (BEP 32), with an identifier bound to its address (BEP 42).
//
// Its owner holds the UDP port: it gives the packets received to Handle and
// sends those of Options.Send. Every packet received is hostile: sizes,
// answers and everything kept in memory are bounded.
package dht

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"cinearr/internal/torrent"
)

// Bootstrap are the nodes asked first, when none is known yet. The tests
// empty the list: they never use the network.
var Bootstrap = []string{
	"router.bittorrent.com:6881",
	"dht.transmissionbt.com:6881",
	"dht.libtorrent.org:25401",
	"router.utorrent.com:6881",
}

// Limits of what is kept and sent for the others.
const (
	maxValues    = 50  // peers in an answer
	maxShown     = 8   // the same, to an address that has not proved it is real
	maxHashes    = 500 // torrents whose peers are kept
	maxStored    = 100 // peers kept per torrent
	storedFor    = 45 * time.Minute
	tokenPeriod  = 5 * time.Minute
	answersLimit = 200 // answers per second
	answersEach  = 10  // answers per second and per address
	maxPending   = 512
	saved        = 100 // nodes saved per family
)

// queryTimeout is how long an answer is waited for.
var queryTimeout = 3 * time.Second

// Options of a node.
type Options struct {
	State     []byte // of the previous run (see State)
	Bootstrap []string
	Send      func(b []byte, to netip.AddrPort) error
	IPv6      bool // the port also has IPv6
	Logf      func(format string, args ...any)
}

type query struct {
	to     netip.AddrPort
	answer chan message
}

// family is what the node knows of the network of one kind of address.
type family struct {
	v6    bool
	table table
	seeds []node // nodes of the previous run, not seen yet in this one
	votes map[netip.Addr]netip.Addr
}

// Server is our node.
type Server struct {
	o    Options
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	families []*family
	pending  map[uint32]*query
	next     uint32
	secrets  [2][16]byte
	rotated  time.Time
	stored   map[ID]map[netip.Addr]storedPeer
	second   int64 // of the counts below
	answers  int
	each     map[netip.Addr]int
	checking int // nodes being questioned because they questioned us
}

type storedPeer struct {
	port uint16
	at   time.Time
}

type savedState struct {
	ID    string   `json:"id"`
	ID6   string   `json:"id6,omitempty"`
	Nodes []string `json:"nodes"` // identifier@address:port
}

// New starts a node.
func New(o Options) *Server {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	s := &Server{o: o, pending: map[uint32]*query{}, stored: map[ID]map[netip.Addr]storedPeer{}, each: map[netip.Addr]int{}, rotated: time.Now()}
	s.ctx, s.stop = context.WithCancel(context.Background())
	_, _ = rand.Read(s.secrets[0][:])
	_, _ = rand.Read(s.secrets[1][:])
	s.families = []*family{{table: table{self: randomID()}, votes: map[netip.Addr]netip.Addr{}}}
	if o.IPv6 {
		s.families = append(s.families, &family{v6: true, table: table{self: randomID()}, votes: map[netip.Addr]netip.Addr{}})
	}
	s.restore(o.State)
	s.wg.Add(1)
	go s.maintain()
	return s
}

func (s *Server) restore(b []byte) {
	var st savedState
	if json.Unmarshal(b, &st) != nil {
		return
	}
	for i, h := range []string{st.ID, st.ID6} {
		if id, err := hex.DecodeString(h); err == nil && len(id) == 20 && i < len(s.families) {
			s.families[i].table.self = ID(id)
		}
	}
	for _, v := range st.Nodes {
		if len(v) < 42 || v[40] != '@' {
			continue
		}
		id, err1 := hex.DecodeString(v[:40])
		addr, err2 := netip.ParseAddrPort(v[41:])
		if err1 != nil || err2 != nil || !usable(addr) {
			continue
		}
		if f := s.family(addr); f != nil && len(f.seeds) < saved {
			f.seeds = append(f.seeds, node{id: ID(id), addr: addr})
		}
	}
}

// State is what the next run needs to join the network at once.
func (s *Server) State() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := savedState{ID: hex.EncodeToString(s.families[0].table.self[:]), Nodes: []string{}}
	for _, f := range s.families {
		if f.v6 {
			st.ID6 = hex.EncodeToString(f.table.self[:])
		}
		nodes := f.table.closest(f.table.self, saved)
		if len(nodes) == 0 { // not joined yet: the nodes of the previous run stay
			for i := range f.seeds {
				nodes = append(nodes, &f.seeds[i])
			}
		}
		for _, n := range nodes {
			st.Nodes = append(st.Nodes, hex.EncodeToString(n.id[:])+"@"+n.addr.String())
		}
	}
	b, _ := json.Marshal(st)
	return b
}

// Close stops the node: nothing is sent any more.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.stop()
	s.wg.Wait()
}

// Nodes is the number of nodes known.
func (s *Server) Nodes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, f := range s.families {
		n += f.table.len()
	}
	return n
}

// AddNode tells the node of a peer (the message "port" of the peers): it is
// questioned, and known once it answers.
func (s *Server) AddNode(a netip.AddrPort) {
	a = netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
	if usable(a) {
		s.check(a)
	}
}

func (s *Server) family(a netip.AddrPort) *family {
	for _, f := range s.families {
		if f.v6 == a.Addr().Is6() {
			return f
		}
	}
	return nil
}

// send writes a packet, unless the node is closed.
func (s *Server) send(m map[string]any, to netip.AddrPort) error {
	m["v"] = "CI\x00\x09"
	b := torrent.Encode(m)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	return s.o.Send(b, to)
}

// ---------------------------------------------------------------------------
// Our queries

// ask sends a query and waits for its answer.
func (s *Server) ask(ctx context.Context, to netip.AddrPort, name string, args map[string]any) (message, bool) {
	s.mu.Lock()
	f := s.family(to)
	if f == nil || s.closed || len(s.pending) >= maxPending {
		s.mu.Unlock()
		return message{}, false
	}
	s.next++
	tid, q := s.next, &query{to: to, answer: make(chan message, 1)}
	s.pending[tid] = q
	args["id"] = bytes.Clone(f.table.self[:])
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, tid)
		s.mu.Unlock()
	}()
	if err := s.send(map[string]any{"t": binary.BigEndian.AppendUint32(nil, tid), "y": "q", "q": name, "a": args}, to); err != nil {
		return message{}, false
	}
	t := time.NewTimer(queryTimeout)
	defer t.Stop()
	select {
	case m := <-q.answer:
		return m, m.kind == 'r'
	case <-t.C:
	case <-ctx.Done():
	}
	return message{}, false
}

// askNode questions a node of the table, whose silence is noted.
func (s *Server) askNode(ctx context.Context, n node, name string, args map[string]any) (message, bool) {
	m, ok := s.ask(ctx, n.addr, name, args)
	if !ok && ctx.Err() == nil {
		s.mu.Lock()
		if f := s.family(n.addr); f != nil {
			f.table.failed(n.id, n.addr)
		}
		s.mu.Unlock()
	}
	return m, ok
}

// check questions an address given by another program, a few at a time.
func (s *Server) check(a netip.AddrPort) {
	s.mu.Lock()
	if s.closed || s.checking >= 16 {
		s.mu.Unlock()
		return
	}
	s.checking++
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		s.ask(s.ctx, a, "ping", map[string]any{})
		s.mu.Lock()
		s.checking--
		s.mu.Unlock()
	}()
}

// ---------------------------------------------------------------------------
// Packets received

// Handle reads a packet received on the UDP port; b can be used again once
// it returns.
func (s *Server) Handle(b []byte, from netip.AddrPort) {
	if len(b) > maxPacket {
		return
	}
	b = bytes.Clone(b) // the answers are read by the goroutine that waits for them
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
	m, ok := parse(b)
	if !ok || !usable(from) {
		return
	}
	if m.kind == 'q' {
		s.answer(m, from)
		return
	}
	q, doubt := s.answered(&m, from)
	if q != nil {
		q.answer <- m
	}
	if doubt != nil {
		s.check(doubt.addr)
	}
}

// answered finds the query that a packet answers, nil when there is none.
// doubt is a node to question again, whose place is asked for.
func (s *Server) answered(m *message, from netip.AddrPort) (q *query, doubt *node) {
	if len(m.tid) != 4 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tid := binary.BigEndian.Uint32(m.tid)
	if q = s.pending[tid]; q == nil || q.to != from {
		return nil, nil
	}
	delete(s.pending, tid)
	if id, ok := m.id("id"); ok && m.kind == 'r' {
		f := s.family(from)
		if !m.ro {
			doubt = f.table.answered(id, from, time.Now())
		}
		s.vote(f, from.Addr(), m.ip)
	} else if m.kind == 'r' {
		m.kind = 'e' // an answer without identifier is not one
	}
	return q, doubt
}

// vote counts the nodes that agree on our address, and takes an identifier
// bound to it (BEP 42).
func (s *Server) vote(f *family, voter, ip netip.Addr) {
	if !ip.IsValid() || ip.Is6() != f.v6 || local(ip) || local(voter) {
		return
	}
	if len(f.votes) >= 32 {
		clear(f.votes)
	}
	f.votes[voter] = ip
	n := 0
	for _, v := range f.votes {
		if v == ip {
			n++
		}
	}
	if n >= 6 && n*2 > len(f.votes) && !secure(f.table.self, ip) {
		f.table.rename(secureID(ip))
	}
}

// allowed limits our answers, in all and to each address.
func (s *Server) allowed(ip netip.Addr) bool {
	if now := time.Now().Unix(); now != s.second {
		s.second, s.answers = now, 0
		clear(s.each)
	}
	if s.answers >= answersLimit || s.each[ip] >= answersEach && !ip.IsLoopback() {
		return false
	}
	s.answers++
	s.each[ip]++
	return true
}

func (s *Server) token(ip netip.Addr, secret int) []byte {
	h := hmac.New(sha1.New, s.secrets[secret][:])
	h.Write(ip.AsSlice())
	return h.Sum(nil)[:8]
}

// answer answers a query.
func (s *Server) answer(m message, from netip.AddrPort) {
	a, stranger := s.reply(m, from)
	if a != nil {
		_ = s.send(a, from)
	}
	if stranger {
		s.check(from) // in the table once it answers
	}
}

// reply is the answer to a query, nil when it has none; stranger: it comes
// from a node to know. The answer to an address that never proved it is real
// (a packet can lie about its origin) stays small.
func (s *Server) reply(m message, from netip.AddrPort) (a map[string]any, stranger bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.family(from)
	if f == nil || s.closed || !s.allowed(from.Addr()) {
		return nil, false
	}
	fail := func(code int, text string) (map[string]any, bool) {
		return map[string]any{"t": m.tid, "y": "e", "e": []any{code, text}}, false
	}
	id, ok := ID{}, false
	if m.body != nil {
		id, ok = m.id("id")
	}
	if !ok {
		return fail(203, "Protocol Error")
	}
	known := f.table.find(id)
	real := known != nil && known.addr == from
	if real && known.fails == 0 {
		known.seen = time.Now()
	}
	r := map[string]any{"id": bytes.Clone(f.table.self[:])}
	nodes := func(target ID) {
		want := map[bool]bool{f.v6: true}
		if l, _ := m.body["want"].([]any); real {
			for _, w := range l {
				if b, _ := w.([]byte); string(b) == "n4" || string(b) == "n6" {
					want[string(b) == "n6"] = true
				}
			}
		}
		for _, x := range s.families {
			if want[x.v6] {
				key := "nodes"
				if x.v6 {
					key = "nodes6"
				}
				r[key] = compactNodes(x.table.closest(target, bucketSize))
			}
		}
	}
	switch m.name {
	case "ping":
	case "find_node":
		target, ok := m.id("target")
		if !ok {
			return fail(203, "Protocol Error")
		}
		nodes(target)
	case "get_peers":
		hash, ok := m.id("info_hash")
		if !ok {
			return fail(203, "Protocol Error")
		}
		r["token"] = s.token(from.Addr(), 0)
		limit := maxShown
		if real {
			limit = maxValues
		}
		values := s.peersLocked(hash, f.v6, limit)
		if len(values) > 0 {
			r["values"] = values
		}
		if len(values) == 0 || real {
			nodes(hash)
		}
	case "announce_peer":
		hash, ok := m.id("info_hash")
		if !ok {
			return fail(203, "Protocol Error")
		}
		if t := m.bytes("token"); !hmac.Equal(t, s.token(from.Addr(), 0)) && !hmac.Equal(t, s.token(from.Addr(), 1)) {
			return fail(203, "Bad Token")
		}
		port, _ := m.body["port"].(int64)
		if implied, _ := m.body["implied_port"].(int64); implied == 1 {
			port = int64(from.Port())
		}
		if port <= 0 || port > 65535 {
			return fail(203, "Protocol Error")
		}
		s.storeLocked(hash, from.Addr(), uint16(port))
	default:
		return fail(204, "Method Unknown")
	}
	return map[string]any{"t": m.tid, "y": "r", "r": r, "ip": compactAddr(from)}, known == nil && !m.ro
}

// peersLocked are the peers announced to us for a torrent.
func (s *Server) peersLocked(hash ID, v6 bool, limit int) []any {
	var out []any
	for ip, p := range s.stored[hash] {
		if len(out) < limit && ip.Is6() == v6 && time.Since(p.at) < storedFor {
			out = append(out, compactAddr(netip.AddrPortFrom(ip, p.port)))
		}
	}
	return out
}

func (s *Server) storeLocked(hash ID, ip netip.Addr, port uint16) {
	peers := s.stored[hash]
	if peers == nil {
		if len(s.stored) >= maxHashes {
			return
		}
		peers = map[netip.Addr]storedPeer{}
		s.stored[hash] = peers
	}
	if _, ok := peers[ip]; ok || len(peers) < maxStored {
		peers[ip] = storedPeer{port, time.Now()}
	}
}

// ---------------------------------------------------------------------------
// Upkeep

// maintain joins the network, then keeps the table and the peers announced
// to us fresh.
func (s *Server) maintain() {
	defer s.wg.Done()
	joined, wait := s.join(), 10*time.Second
	last := time.Now()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(wait):
		}
		s.expire()
		if !joined || s.Nodes() == 0 {
			joined = s.join()
			wait = min(wait*2, 5*time.Minute)
			continue
		}
		wait = time.Minute
		s.refresh()
		if time.Since(last) > 10*time.Minute || s.Nodes() < 4*bucketSize {
			last = time.Now()
			for _, f := range s.families {
				s.lookup(s.ctx, f, s.self(f), "find_node", nil)
				s.lookup(s.ctx, f, randomID(), "find_node", nil)
			}
		}
	}
}

func (s *Server) self(f *family) ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return f.table.self
}

func (s *Server) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.rotated) >= tokenPeriod {
		s.rotateLocked()
	}
	for h, peers := range s.stored {
		for ip, p := range peers {
			if time.Since(p.at) >= storedFor {
				delete(peers, ip)
			}
		}
		if len(peers) == 0 {
			delete(s.stored, h)
		}
	}
}

// rotateLocked changes the secret of the tokens: those of the previous one
// are still taken.
func (s *Server) rotateLocked() {
	s.secrets[1] = s.secrets[0]
	_, _ = rand.Read(s.secrets[0][:])
	s.rotated = time.Now()
}

// refresh questions the nodes not seen for a while, a few at a time.
func (s *Server) refresh() {
	now := time.Now()
	var old []node
	s.mu.Lock()
	for _, f := range s.families {
		for _, n := range f.table.all() {
			if !n.good(now) && len(old) < 32 {
				old = append(old, *n)
			}
		}
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, n := range old {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.askNode(s.ctx, n, "ping", map[string]any{})
		}()
	}
	wg.Wait()
}

// join finds the nodes around our identifier, starting from those of the
// previous run or from the bootstrap nodes. It reports whether a node
// answered.
func (s *Server) join() bool {
	for _, f := range s.families {
		s.mu.Lock()
		seeds := f.seeds
		s.mu.Unlock()
		s.lookup(s.ctx, f, s.self(f), "find_node", seeds)
	}
	if s.Nodes() < bucketSize {
		seeds := map[*family][]node{}
		for _, h := range s.o.Bootstrap {
			for _, a := range resolve(s.ctx, h) {
				if f := s.family(a); f != nil {
					seeds[f] = append(seeds[f], node{id: randomID(), addr: a})
				}
			}
		}
		for f, nodes := range seeds {
			s.lookup(s.ctx, f, s.self(f), "find_node", nodes)
		}
	}
	n := s.Nodes()
	if n > 0 {
		s.o.Logf("[dht] %d nodes known", n)
	}
	return n > 0
}

func resolve(ctx context.Context, hostPort string) []netip.AddrPort {
	host, p, err := net.SplitHostPort(hostPort)
	port, err2 := strconv.ParseUint(p, 10, 16)
	if err != nil || err2 != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	var out []netip.AddrPort
	for _, ip := range ips {
		out = append(out, netip.AddrPortFrom(ip.Unmap(), uint16(port)))
	}
	return out
}
