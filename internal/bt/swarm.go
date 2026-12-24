package bt

import (
	"context"
	"math/rand/v2"
	"net"
	"sort"
	"time"

	"cinearr/internal/bt/mse"
	"cinearr/internal/proxy"
)

// The peers of a torrent: who to connect to, and who to send data to.

// candidate is an address of a peer of the swarm.
type candidate struct {
	lastTry   time.Time
	fails     int
	connected bool
	dialing   bool // a call is in progress
	clear     bool // the last connection was not encrypted: tried first
	banned    bool
	bad       int
	from      source
}

// connect calls new peers, a few at a time.
func (r *runner) connect() {
	limit := r.maxPeers()
	if len(r.peers)+r.dialing >= limit {
		return
	}
	r.s.mu.Lock()
	px, policy := r.s.cfg.Proxy, r.s.cfg.Encryption
	r.s.mu.Unlock()
	now := time.Now()
	for addr, c := range r.known {
		if r.dialing >= maxDialing || len(r.peers)+r.dialing >= limit {
			return
		}
		if c.connected || c.dialing || c.banned || now.Sub(c.lastTry) < backoff(c.fails) {
			continue
		}
		c.lastTry, c.dialing = now, true
		r.dialing++
		// the mode of the setting first, then the other one on a new
		// connection
		modes := []bool{true, false}
		switch {
		case policy == mse.Required:
			modes = []bool{true}
		case policy == mse.Disabled:
			modes = []bool{false}
		case c.clear:
			modes = []bool{false, true}
		}
		go r.dial(px, addr, modes)
	}
}

func backoff(fails int) time.Duration {
	if fails == 0 {
		return 0
	}
	return min(time.Duration(1<<min(fails, 5))*time.Minute, 30*time.Minute)
}

// dial calls a peer, encrypted or in clear, in the order of modes.
func (r *runner) dial(px proxy.Settings, addr string, modes []bool) {
	ev := event{addr: addr, dialed: true}
	for _, encrypted := range modes {
		c, hi, reached := r.call(px, addr, encrypted)
		if c != nil {
			ev.conn, ev.hello = c, hi
			break
		}
		if !reached || r.ctx.Err() != nil {
			break // nobody there: the other mode would not help
		}
	}
	select {
	case r.events <- ev:
	case <-r.ctx.Done():
		if ev.conn != nil {
			ev.conn.Close()
		}
	}
}

// call opens a connection up to the BitTorrent handshake. reached tells that
// something answered at this address.
func (r *runner) call(px proxy.Settings, addr string, encrypted bool) (c net.Conn, hi hello, reached bool) {
	ctx, cancel := context.WithTimeout(r.ctx, 15*time.Second)
	defer cancel()
	raw, err := proxy.Dial(ctx, px, addr)
	if err != nil {
		return nil, hi, false
	}
	defer context.AfterFunc(r.ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })()
	c, hash := raw, r.t.hash
	if encrypted {
		if c, err = mse.Client(raw, hash); err != nil {
			raw.Close()
			return nil, hi, true
		}
	}
	if hi, err = handshake(c, &hash, r.s.peerID, r.s.udpNumber() > 0 && r.open(), nil); err != nil {
		raw.Close()
		return nil, hi, true
	}
	return c, hi, true
}

func (r *runner) maxPeers() int {
	r.s.mu.Lock()
	n := r.s.cfg.MaxPeers
	r.s.mu.Unlock()
	if n <= 0 {
		n = 50
	}
	if r.seed {
		n = min(n, 20)
	}
	return n
}

func (r *runner) unchoked() int {
	n := 0
	for p := range r.peers {
		if !p.choking.Load() {
			n++
		}
	}
	return n
}

func (r *runner) unchoke(p *peer) {
	if p.choking.Swap(false) {
		p.write(frame(msgUnchoke))
	}
}

func (r *runner) choke(p *peer) {
	if !p.choking.Swap(true) {
		p.write(frame(msgChoke))
	}
}

// rechoke lets the 3 best interested peers download from us (those that
// give us the most, or that take the most when seeding), plus one chosen
// at random every 30 seconds.
func (r *runner) rechoke() {
	r.lastChoke = time.Now()
	var list []*peer
	for p := range r.peers {
		if p.peerInterested {
			list = append(list, p)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if r.seed {
			return list[i].up.perSec > list[j].up.perSec
		}
		return list[i].down.perSec > list[j].down.perSec
	})
	keep := map[*peer]bool{}
	for i, p := range list {
		if i < 3 {
			keep[p] = true
		}
	}
	if time.Since(r.lastOpt) >= 30*time.Second && len(list) > 3 {
		r.lastOpt = time.Now()
		for p := range r.peers {
			p.optimistic = false
		}
		list[3+rand.IntN(len(list)-3)].optimistic = true
	}
	for p := range r.peers {
		if keep[p] || p.optimistic && p.peerInterested {
			r.unchoke(p)
		} else {
			r.choke(p)
		}
	}
}
