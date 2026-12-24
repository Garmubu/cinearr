package dht

import (
	"context"
	"net/netip"
	"slices"
	"sort"
	"sync"
)

// Limits of a search.
const (
	parallel   = 6   // queries at the same time
	maxQueries = 100 // per search
)

// found is a node met during a search.
type found struct {
	node
	asked, answered, silent bool
	token                   []byte
}

// lookup asks the nodes closest to target for closer ones, until the
// closest have all answered; it returns them. peers receives the peers of
// the torrent target (with "get_peers").
func (s *Server) lookup(ctx context.Context, f *family, target ID, name string, seeds []node, peers ...func([]netip.AddrPort)) []*found {
	key := "target"
	if name == "get_peers" {
		key = "info_hash"
	}
	var list []*found // by distance
	seen := map[netip.AddrPort]bool{}
	add := func(n node) {
		if seen[n.addr] || len(seen) >= 1000 {
			return
		}
		seen[n.addr] = true
		x := &found{node: n}
		i := sort.Search(len(list), func(i int) bool { return closer(target, n.id, list[i].id) })
		list = slices.Insert(list, i, x)
	}
	s.mu.Lock()
	for _, n := range f.table.closest(target, 2*bucketSize) {
		add(*n)
	}
	s.mu.Unlock()
	for _, n := range seeds {
		add(n)
	}
	type result struct {
		x  *found
		m  message
		ok bool
	}
	results := make(chan result, parallel)
	running, queries := 0, 0
	// next is the closest node not asked yet among the 8 closest that can
	// still answer
	next := func() *found {
		n := 0
		for _, x := range list {
			if x.silent {
				continue
			}
			if n++; n > bucketSize {
				return nil
			}
			if !x.asked {
				return x
			}
		}
		return nil
	}
	for {
		for running < parallel && queries < maxQueries && ctx.Err() == nil {
			x := next()
			if x == nil {
				break
			}
			x.asked = true
			running++
			queries++
			go func() {
				args := map[string]any{key: target[:]}
				m, ok := s.askNode(ctx, x.node, name, args)
				results <- result{x, m, ok}
			}()
		}
		if running == 0 {
			break
		}
		r := <-results
		running--
		if !r.ok {
			r.x.silent = true
			continue
		}
		r.x.answered, r.x.token = true, r.m.bytes("token")
		nodes := "nodes"
		if f.v6 {
			nodes = "nodes6"
		}
		// a node of the Internet has nothing to say of our local network
		foreign := func(a netip.AddrPort) bool { return local(a.Addr()) && !local(r.x.addr.Addr()) }
		for _, n := range readNodes(r.m.bytes(nodes), f.v6) {
			if !foreign(n.addr) {
				add(n)
			}
		}
		if values := slices.DeleteFunc(readPeers(r.m.body["values"]), foreign); len(values) > 0 && len(peers) > 0 {
			peers[0](values)
		}
	}
	var out []*found
	for _, x := range list {
		if x.answered && len(out) < bucketSize {
			out = append(out, x)
		}
	}
	return out
}

// Search looks for the peers of a torrent, given to peers as they come, and
// announces that we have it on port (0: nothing is announced). It returns
// the number of nodes that answered.
func (s *Server) Search(ctx context.Context, hash ID, port int, peers func([]netip.AddrPort)) int {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	var wg sync.WaitGroup
	var mu sync.Mutex
	answered := 0
	for _, f := range s.families {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tell := func(a []netip.AddrPort) {
				mu.Lock()
				defer mu.Unlock()
				peers(a)
			}
			// those announced to our own node first
			s.mu.Lock()
			ours := readPeers(s.peersLocked(hash, f.v6, maxValues))
			s.mu.Unlock()
			if len(ours) > 0 {
				tell(ours)
			}
			nodes := s.lookup(ctx, f, hash, "get_peers", nil, tell)
			mu.Lock()
			answered += len(nodes)
			mu.Unlock()
			if port <= 0 {
				return
			}
			var told sync.WaitGroup
			for _, n := range nodes {
				if len(n.token) == 0 || len(n.token) > 128 || ctx.Err() != nil {
					continue
				}
				told.Add(1)
				go func() {
					defer told.Done()
					s.ask(ctx, n.addr, "announce_peer", map[string]any{"info_hash": hash[:], "port": port, "token": n.token})
				}()
			}
			told.Wait()
		}()
	}
	wg.Wait()
	return answered
}
