package bt

import (
	"path/filepath"
	"time"

	"cinearr/internal/safefile"
	"cinearr/internal/torrent"
)

// The messages of the extension protocol (BEP 10), and the metadata of a
// magnet link, asked to the peers (BEP 9).

// extended reads a message of the extension protocol; false: it makes no
// sense. The numbers we did not propose are left aside.
func (r *runner) extended(p *peer, b []byte) bool {
	switch b[0] {
	case 0:
		return r.extHello(p, b[1:])
	case extPex:
		return r.readPex(p, b[1:])
	case extMetadata:
		v, n, err := torrent.DecodePrefix(b[1:])
		d, _ := v.(map[string]any)
		kind, typed := d["msg_type"].(int64)
		piece, numbered := d["piece"].(int64)
		if err != nil || !typed || !numbered || piece < 0 || piece > maxMetadata/blockSize {
			return false
		}
		switch kind {
		case 0:
			return r.sendMetadata(p, int(piece))
		case 1:
			p.metaAsked = time.Time{}
			return r.metadataPiece(p, int(piece), b[1+n:])
		case 2:
			p.metaAsked = time.Time{}
			p.utMetadata = 0
		}
	}
	return true
}

// extHello reads what a peer tells of the extensions it has.
func (r *runner) extHello(p *peer, b []byte) bool {
	v, err := torrent.Decode(b)
	d, ok := v.(map[string]any)
	if err != nil || !ok {
		return false
	}
	sound := true
	// number reads a value from 0 to limit, kept when it is another one
	number := func(from map[string]any, key string, limit int64, to *int) {
		if n, ok := from[key].(int64); ok && n >= 0 && n <= limit {
			*to = int(n)
		} else if ok {
			sound = false
		}
	}
	if m, ok := d["m"].(map[string]any); ok {
		number(m, "ut_metadata", 255, &p.utMetadata)
		number(m, "ut_pex", 255, &p.pex.id)
	}
	number(d, "p", 65535, &p.pex.listen)
	if size, ok := d["metadata_size"].(int64); ok && size <= maxMetadata { // more: not for us
		number(d, "metadata_size", maxMetadata, &p.metaSize)
	}
	if sound {
		r.askMetadata()
	}
	return sound
}

func (r *runner) sendMetadata(p *peer, piece int) bool {
	if p.utMetadata == 0 {
		return true
	}
	id := byte(p.utMetadata)
	if r.meta == nil {
		p.write(frame(msgExtended, []byte{id}, torrent.Encode(map[string]any{"msg_type": 2, "piece": piece})))
		return true
	}
	info := r.meta.Info
	if piece >= metadataParts(len(info)) {
		return false
	}
	data := info[piece*blockSize : min(len(info), (piece+1)*blockSize)]
	p.write(frame(msgExtended, []byte{id}, torrent.Encode(map[string]any{"msg_type": 1, "piece": piece, "total_size": len(info)}), data))
	return true
}

// metadataParts is the number of parts of metadata of this size.
func metadataParts(size int) int { return (size + blockSize - 1) / blockSize }

// askMetadata asks the peers that have it for the missing parts of the
// metadata, one part per peer at a time.
func (r *runner) askMetadata() {
	if r.meta != nil {
		return
	}
	if r.metaSize == 0 {
		// the size most peers give (a wrong one has been dropped)
		votes := map[int]int{}
		for p := range r.peers {
			if p.utMetadata != 0 && p.metaSize > 0 && !r.badSizes[p.metaSize] {
				votes[p.metaSize]++
			}
		}
		for size, n := range votes {
			if n > votes[r.metaSize] {
				r.metaSize = size
			}
		}
		if r.metaSize == 0 {
			return
		}
		r.metaParts = make([][]byte, metadataParts(r.metaSize))
		r.metaGot = 0
	}
	next := 0
	for p := range r.peers {
		if p.utMetadata == 0 || p.metaSize != r.metaSize || time.Since(p.metaAsked) < 30*time.Second {
			continue
		}
		for next < len(r.metaParts) && r.metaParts[next] != nil {
			next++
		}
		if next >= len(r.metaParts) {
			return
		}
		p.metaAsked = time.Now()
		p.write(frame(msgExtended, []byte{byte(p.utMetadata)}, torrent.Encode(map[string]any{"msg_type": 0, "piece": next})))
		next++
	}
}

// metadataPiece takes a part of the metadata; false: it is none of those the
// peer says it has. One that comes late is left aside.
func (r *runner) metadataPiece(p *peer, i int, data []byte) bool {
	if p.metaSize > 0 && (i >= metadataParts(p.metaSize) || len(data) != min(blockSize, p.metaSize-i*blockSize)) {
		return false
	}
	if r.meta != nil || i >= len(r.metaParts) || r.metaParts[i] != nil || p.metaSize != r.metaSize {
		return true
	}
	r.metaParts[i] = append([]byte(nil), data...)
	r.metaGot++
	if r.metaGot < len(r.metaParts) {
		r.askMetadata()
		return true
	}
	var info []byte
	for _, part := range r.metaParts {
		info = append(info, part...)
	}
	m, err := ParseInfo(info, r.t.hash)
	if err != nil {
		// a peer sent wrong data, or gave a wrong size: ask everything again
		// (another size, if the peers disagree)
		if r.badSizes == nil {
			r.badSizes = map[int]bool{}
		}
		if r.metaFails++; r.metaFails%2 == 0 {
			r.badSizes[r.metaSize] = true
		}
		r.metaSize, r.metaParts, r.metaGot = 0, nil, 0
		r.s.logf("[bt] %s: metadata refused: %v", r.name(), err)
		return true
	}
	r.s.mu.Lock()
	m.Trackers = mergeTrackers(m.Trackers, r.t.trackers)
	r.t.meta, r.t.name = m, m.Name
	r.s.dirty = true
	r.s.mu.Unlock()
	if err := safefile.Write(filepath.Join(r.s.dir, m.HexHash()+".torrent"), m.TorrentFile()); err != nil {
		r.s.logf("[bt] metadata not saved: %v", err)
	}
	r.s.logf("[bt] %s: metadata received", m.Name)
	if m.Private {
		r.closeToOthers()
	}
	if err := r.init(m); err != nil {
		r.fail(err)
		return true
	}
	for p := range r.peers {
		p.f.allowed = r.realPieces(p.f.allowed)
		p.f.suggested = r.realPieces(p.f.suggested)
		if p.f.all {
			r.hasAllOrNone(p)
		} else if p.rawBitfield != nil {
			raw := p.rawBitfield
			if want := (m.NumPieces() + 7) / 8; len(raw) < want {
				raw = append(raw, make([]byte, want-len(raw))...)
			} else {
				raw = raw[:want]
			}
			r.setBitfield(p, raw)
		} else {
			p.have = newBitfield(m.NumPieces())
		}
		if r.peers[p] {
			r.tellLate(p)
		}
	}
	r.publish()
	return true
}
