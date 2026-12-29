package bt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// What the other clients send is never trusted: every number is checked before
// it is used. A peer whose message makes no sense is dropped, with a line in
// the log, and the torrent goes on with the others.

// errMessage is the reading error of a message too long to be one.
var errMessage = errors.New("malformed message")

// maxBlock is the longest block a peer may ask for or send.
const maxBlock = 128 << 10

// messages are the names of the messages, for the log, and their length when
// it never changes (-1: it does).
var messages = map[int]struct {
	name string
	size int
}{
	msgChoke: {"choke", 0}, msgUnchoke: {"unchoke", 0}, msgInterested: {"interested", 0}, msgNotInterested: {"not interested", 0},
	msgHave: {"have", 4}, msgBitfield: {"bitfield", -1}, msgRequest: {"request", 12}, msgPiece: {"piece", -1}, msgCancel: {"cancel", 12},
	msgPort: {"port", 2}, msgSuggest: {"suggest piece", 4}, msgHaveAll: {"have all", 0}, msgHaveNone: {"have none", 0},
	msgReject: {"reject request", 12}, msgAllowedFast: {"allowed fast", 4}, msgExtended: {"extended", -1},
}

// wellFormed checks the length of a message, and that the pieces and the blocks
// it names exist once the metadata are known. A message of an unknown kind is
// left aside, as the norm asks.
func (r *runner) wellFormed(m message) bool {
	b := m.payload
	if known, ok := messages[m.id]; ok && known.size >= 0 && len(b) != known.size {
		return false
	}
	switch m.id {
	case msgHave, msgSuggest, msgAllowedFast:
		return r.meta == nil || int64(binary.BigEndian.Uint32(b)) < int64(r.meta.NumPieces())
	case msgRequest, msgCancel, msgReject:
		return r.isBlock(binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:]), int64(binary.BigEndian.Uint32(b[8:])))
	case msgPiece:
		return len(b) > 8 && r.meta != nil && r.isBlock(binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:]), int64(len(b)-8))
	case msgBitfield:
		return r.meta == nil || len(b) == (r.meta.NumPieces()+7)/8
	case msgExtended:
		return len(b) > 0
	}
	return true
}

// isBlock reports that a block can exist in the torrent.
func (r *runner) isBlock(piece, begin uint32, length int64) bool {
	if length <= 0 || length > maxBlock {
		return false
	}
	return r.meta == nil || int64(piece) < int64(r.meta.NumPieces()) && int64(begin)+length <= r.meta.PieceSize(int(piece))
}

// faulty drops a peer that sends a message that makes no sense or breaks the
// rules; it is no longer called after a few times, like one that sends wrong
// data.
func (r *runner) faulty(p *peer, id int) {
	if c := r.known[p.addr]; c != nil {
		c.bad++
		c.banned = c.banned || c.bad >= 3
	}
	r.s.oddity("%s: peer dropped, malformed message (%s)", r.name(), messages[id].name)
	r.drop(p)
}

// guard handles an event. As a last resort, an unexpected error in what a peer
// sent costs this peer, not the application.
func (r *runner) guard(ev event) {
	defer func() {
		if e := recover(); e != nil {
			r.s.oddity("%s: peer dropped, unexpected error: %v (%s)", r.name(), e, origin())
			r.expel(ev)
		}
	}()
	r.handle(ev)
}

// expel drops the peer of an event.
func (r *runner) expel(ev event) {
	if ev.conn != nil {
		ev.conn.Close()
	}
	for p := range r.peers {
		if p == ev.p || ev.conn != nil && p.conn == ev.conn {
			r.drop(p)
		}
	}
}

// errUnexpected is the error of a torrent whose loop failed.
var errUnexpected error = userError("unexpected error: the log gives its origin")

// survive ends the loop of a torrent with an error instead of the application.
func (r *runner) survive() {
	if e := recover(); e != nil {
		r.s.logf("[bt] %s: unexpected error: %v (%s)", r.name(), e, origin())
		r.fail(errUnexpected)
	}
}

// oddity logs what a peer did, without its address: a few lines a minute,
// whatever the others send.
func (s *Session) oddity(format string, args ...any) {
	s.mu.Lock()
	if now := time.Now(); now.Sub(s.oddAt) > time.Minute {
		s.oddAt, s.odd = now, 0
	}
	s.odd++
	show := s.odd <= 20
	s.mu.Unlock()
	if show {
		s.logf("[bt] "+format, args...)
	}
}

// origin is where the error being recovered from comes from: a file and a line
// of Cinearr.
func origin() string {
	pcs := make([]uintptr, 40)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for thrown := false; ; {
		f, more := frames.Next()
		if thrown && strings.HasPrefix(f.Function, "cinearr/") {
			return filepath.Base(f.File) + ":" + strconv.Itoa(f.Line)
		}
		thrown = thrown || f.Function == "runtime.gopanic"
		if !more {
			return "?"
		}
	}
}

// recovered turns an error recovered from into an ordinary one.
func recovered(e any) error { return fmt.Errorf("unexpected error: %v (%s)", e, origin()) }
