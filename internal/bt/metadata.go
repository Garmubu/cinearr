package bt

import (
	"os"
	"path/filepath"
	"time"

	"cinearr/internal/torrent"
)

// The messages of the extension protocol (BEP 10), and the metadata of a
// magnet link, asked to the peers (BEP 9).

func (r *runner) extended(p *peer, b []byte) {
	if len(b) < 1 {
		return
	}
	switch b[0] {
	case 0:
		v, err := torrent.Decode(b[1:])
		d, ok := v.(map[string]any)
		if err != nil || !ok {
			return
		}
		if m, ok := d["m"].(map[string]any); ok {
			if id, ok := m["ut_metadata"].(int64); ok && id > 0 && id < 256 {
				p.utMetadata = int(id)
			}
			if id, ok := m["ut_pex"].(int64); ok && id >= 0 && id < 256 {
				p.pex.id = int(id)
			}
		}
		if port, ok := d["p"].(int64); ok && port > 0 && port < 65536 {
			p.pex.listen = int(port)
		}
		if size, ok := d["metadata_size"].(int64); ok && size > 0 && size <= maxMetadata {
			p.metaSize = int(size)
		}
		r.askMetadata()
	case extPex:
		r.readPex(p, b[1:])
	case extMetadata:
		v, n, err := torrent.DecodePrefix(b[1:])
		d, ok := v.(map[string]any)
		if err != nil || !ok {
			return
		}
		kind, _ := d["msg_type"].(int64)
		piece, _ := d["piece"].(int64)
		data := b[1+n:]
		switch kind {
		case 0:
			r.sendMetadata(p, int(piece))
		case 1:
			p.metaAsked = time.Time{}
			r.metadataPiece(int(piece), data)
		case 2:
			p.metaAsked = time.Time{}
			p.utMetadata = 0
		}
	}
}

func (r *runner) sendMetadata(p *peer, piece int) {
	if p.utMetadata == 0 {
		return
	}
	id := byte(p.utMetadata)
	if r.meta == nil || piece < 0 || piece*blockSize >= len(r.meta.Info) {
		p.write(frame(msgExtended, []byte{id}, torrent.Encode(map[string]any{"msg_type": 2, "piece": piece})))
		return
	}
	data := r.meta.Info[piece*blockSize : min(len(r.meta.Info), (piece+1)*blockSize)]
	p.write(frame(msgExtended, []byte{id}, torrent.Encode(map[string]any{"msg_type": 1, "piece": piece, "total_size": len(r.meta.Info)}), data))
}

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
		r.metaParts = make([][]byte, (r.metaSize+blockSize-1)/blockSize)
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

func (r *runner) metadataPiece(i int, data []byte) {
	if r.meta != nil || i < 0 || i >= len(r.metaParts) || r.metaParts[i] != nil {
		return
	}
	want := min(blockSize, r.metaSize-i*blockSize)
	if len(data) != want {
		return
	}
	r.metaParts[i] = append([]byte(nil), data...)
	r.metaGot++
	if r.metaGot < len(r.metaParts) {
		r.askMetadata()
		return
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
		return
	}
	r.s.mu.Lock()
	m.Trackers = mergeTrackers(m.Trackers, r.t.trackers)
	r.t.meta, r.t.name = m, m.Name
	r.s.dirty = true
	r.s.mu.Unlock()
	if err := os.WriteFile(filepath.Join(r.s.dir, m.HexHash()+".torrent"), m.TorrentFile(), 0o644); err != nil {
		r.s.logf("[bt] metadata not saved: %v", err)
	}
	r.s.logf("[bt] %s: metadata received", m.Name)
	if m.Private {
		r.closeToOthers()
	}
	if err := r.init(m); err != nil {
		r.fail(err)
		return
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
}
