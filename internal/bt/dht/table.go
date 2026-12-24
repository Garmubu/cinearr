package dht

import (
	"net/netip"
	"slices"
	"sort"
	"time"
)

// Sizes and delays of the routing table (BEP 5).
const (
	bucketSize = 8
	goodFor    = 15 * time.Minute
	maxFails   = 2
)

// node is another node of the network. Only the nodes that answered one of
// our queries are in the table.
type node struct {
	id    ID
	addr  netip.AddrPort
	seen  time.Time // last answer, or last query once it has answered
	fails int       // queries without answer since
}

func (n *node) good(now time.Time) bool { return n.fails == 0 && now.Sub(n.seen) < goodFor }

// table is the routing table of one family of addresses: up to 8 nodes for
// each number of leading bits shared with our identifier, so that it knows
// the neighbourhood of the identifier well and the rest of the network
// roughly.
type table struct {
	self    ID
	buckets [161][]*node
}

func (t *table) bucket(id ID) *[]*node { return &t.buckets[prefix(t.self, id)] }

func (t *table) find(id ID) *node {
	for _, n := range *t.bucket(id) {
		if n.id == id {
			return n
		}
	}
	return nil
}

func (t *table) all() []*node {
	var out []*node
	for _, b := range t.buckets {
		out = append(out, b...)
	}
	return out
}

func (t *table) len() int {
	n := 0
	for _, b := range t.buckets {
		n += len(b)
	}
	return n
}

// answered records that a node answered one of our queries. A full bucket
// takes it in place of a node that no longer answers; otherwise it returns
// the node to question (the one not seen for the longest), whose silence
// leaves the place.
func (t *table) answered(id ID, addr netip.AddrPort, now time.Time) (doubt *node) {
	if id == t.self {
		return nil
	}
	b := t.bucket(id)
	for _, n := range *b {
		if n.id != id {
			continue
		}
		if n.addr == addr {
			n.seen, n.fails = now, 0
		} else if n.fails > 0 {
			n.addr, n.seen, n.fails = addr, now, 0 // the node moved
		}
		return nil
	}
	// one node per address: nobody fills the table from one machine
	if !local(addr.Addr()) {
		for _, n := range t.all() {
			if n.addr.Addr() == addr.Addr() {
				return nil
			}
		}
	}
	fresh := &node{id: id, addr: addr, seen: now}
	if len(*b) < bucketSize {
		*b = append(*b, fresh)
		return nil
	}
	oldest := (*b)[0]
	for i, n := range *b {
		if n.fails >= maxFails || !secure(n.id, n.addr.Addr()) && secure(id, addr.Addr()) {
			(*b)[i] = fresh
			return nil
		}
		if n.seen.Before(oldest.seen) {
			oldest = n
		}
	}
	if !oldest.good(now) {
		return oldest
	}
	return nil
}

// failed records a query left without answer.
func (t *table) failed(id ID, addr netip.AddrPort) {
	if n := t.find(id); n != nil && n.addr == addr {
		if n.fails++; n.fails > maxFails+2 {
			b := t.bucket(id)
			*b = slices.DeleteFunc(*b, func(x *node) bool { return x == n })
		}
	}
}

// closest returns the n nodes closest to target, the ones that no longer
// answer left out.
func (t *table) closest(target ID, n int) []*node {
	var out []*node
	for _, x := range t.all() {
		if x.fails < maxFails {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return closer(target, out[i].id, out[j].id) })
	return out[:min(n, len(out))]
}

// rename gives our node another identifier: the nodes known are put in
// their new places.
func (t *table) rename(id ID) {
	old := t.all()
	t.self, t.buckets = id, [161][]*node{}
	for _, n := range old {
		if b := t.bucket(n.id); n.id != id && len(*b) < bucketSize {
			*b = append(*b, n)
		}
	}
}
