// Package bt is Cinearr's integrated BitTorrent client (beta): it downloads
// one torrent at a time from .torrent files and magnet links, seeds the
// finished ones, and can send all its traffic through the SOCKS5 proxy of a
// VPN. It implements the core of BitTorrent (BEP 3), the compact tracker
// answers (BEP 23), UDP trackers (BEP 15), the extension protocol (BEP 10),
// the transfer of the metadata of magnet links (BEP 9), the exchange of peers
// (BEP 11), the DHT (BEP 5, package dht), the encryption of the
// connections (package mse) and the transport over UDP (µTP, BEP 29, package
// utp).
//
// Privacy comes before speed: a private torrent is only told to its
// trackers (Torrent.open), and nothing goes beside the proxy (openUDP).
package bt

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"path"
	"slices"
	"strings"
	"unicode"

	"cinearr/internal/i18n"
	"cinearr/internal/torrent"
)

// Meta is what the integrated client knows of a torrent: its info
// dictionary, read and checked.
type Meta struct {
	Hash        [20]byte
	Name        string // sanitized
	PieceLength int64
	Pieces      [][20]byte
	Files       []FileEntry
	Length      int64
	Private     bool
	Trackers    []string
	Info        []byte // the bencoded info dictionary, as received
}

// FileEntry is a file of a torrent, at its place in the data of the
// torrent.
type FileEntry struct {
	// Path is relative to the download folder, with slashes: the name of
	// the torrent then, for several files, the folders and the file.
	Path   string
	Length int64
	Offset int64
	// Pad marks a padding file of a hybrid torrent: zeros in the data of
	// the pieces, never written on disk.
	Pad bool
}

// HexHash is the info-hash in upper-case hexadecimal, as Cinearr writes it.
func (m *Meta) HexHash() string { return strings.ToUpper(hex.EncodeToString(m.Hash[:])) }

// NumPieces is the number of pieces.
func (m *Meta) NumPieces() int { return len(m.Pieces) }

// PieceSize is the size of piece i (the last one is shorter).
func (m *Meta) PieceSize(i int) int64 {
	if i == len(m.Pieces)-1 {
		return m.Length - int64(i)*m.PieceLength
	}
	return m.PieceLength
}

// ParseTorrent reads a .torrent file.
func ParseTorrent(data []byte) (*Meta, error) {
	v, err := torrent.Decode(data)
	if err != nil {
		return nil, i18n.New("this is not a .torrent file")
	}
	root, ok := v.(map[string]any)
	raw, _ := root["\x00info-raw"].([]byte)
	if !ok || raw == nil {
		return nil, i18n.New("this is not a .torrent file")
	}
	m, err := ParseInfo(raw, sha1.Sum(raw))
	if err != nil {
		return nil, err
	}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u != "" && !slices.Contains(m.Trackers, u) {
			m.Trackers = append(m.Trackers, u)
		}
	}
	if b, ok := root["announce"].([]byte); ok {
		add(string(b))
	}
	if tiers, ok := root["announce-list"].([]any); ok {
		for _, tier := range tiers {
			if list, ok := tier.([]any); ok {
				for _, u := range list {
					if b, ok := u.([]byte); ok {
						add(string(b))
					}
				}
			}
		}
	}
	return m, nil
}

const (
	// maxPieceLength bounds the size of a piece kept in memory while it is
	// downloaded.
	maxPieceLength = 64 << 20
	// maxLength bounds the size of a torrent, more than any disk holds: the
	// sums of the lengths stay far from the limits of the numbers.
	maxLength = 1 << 50
)

// ParseInfo reads an info dictionary whose SHA-1 must be hash (the one of a
// magnet link, or the one computed from a .torrent).
func ParseInfo(raw []byte, hash [20]byte) (*Meta, error) {
	if sha1.Sum(raw) != hash {
		return nil, errors.New("metadata does not match the info-hash")
	}
	v, err := torrent.Decode(raw)
	if err != nil {
		return nil, i18n.New("invalid torrent metadata")
	}
	info, ok := v.(map[string]any)
	if !ok {
		return nil, i18n.New("invalid torrent metadata")
	}
	m := &Meta{Hash: hash, Info: raw}
	name := text(info, "name")
	if name == "" {
		name = m.HexHash()
	}
	m.Name = cleanSegment(name)
	if p, _ := info["private"].(int64); p == 1 {
		m.Private = true
	}
	m.PieceLength, _ = info["piece length"].(int64)
	pieces, _ := info["pieces"].([]byte)
	if len(pieces) == 0 {
		if _, v2 := info["file tree"]; v2 {
			return nil, i18n.New("BitTorrent v2 torrents are not supported by the integrated client")
		}
		return nil, i18n.New("invalid torrent metadata")
	}
	if m.PieceLength <= 0 || m.PieceLength > maxPieceLength || len(pieces)%20 != 0 {
		return nil, i18n.New("invalid torrent metadata")
	}
	m.Pieces = make([][20]byte, len(pieces)/20)
	for i := range m.Pieces {
		copy(m.Pieces[i][:], pieces[i*20:])
	}
	if files, ok := info["files"].([]any); ok {
		for _, f := range files {
			fm, ok := f.(map[string]any)
			if !ok {
				return nil, i18n.New("invalid torrent metadata")
			}
			parts, _ := fm["path.utf-8"].([]any)
			if len(parts) == 0 {
				parts, _ = fm["path"].([]any)
			}
			segs := []string{m.Name}
			for _, p := range parts {
				b, _ := p.([]byte)
				segs = append(segs, cleanSegment(string(b)))
			}
			length, _ := fm["length"].(int64)
			if len(segs) < 2 || length < 0 || length > maxLength-m.Length {
				return nil, i18n.New("invalid torrent metadata")
			}
			attr, _ := fm["attr"].([]byte)
			m.Files = append(m.Files, FileEntry{Path: path.Join(segs...), Length: length, Offset: m.Length, Pad: strings.Contains(string(attr), "p")})
			m.Length += length
		}
	} else {
		length, _ := info["length"].(int64)
		if length < 0 || length > maxLength {
			return nil, i18n.New("invalid torrent metadata")
		}
		m.Files = []FileEntry{{Path: m.Name, Length: length}}
		m.Length = length
	}
	if want := (m.Length + m.PieceLength - 1) / m.PieceLength; int64(len(m.Pieces)) != want || m.Length == 0 {
		return nil, i18n.New("invalid torrent metadata")
	}
	return m, nil
}

func text(d map[string]any, key string) string {
	if b, ok := d[key+".utf-8"].([]byte); ok && len(b) > 0 {
		return string(b)
	}
	b, _ := d[key].([]byte)
	return string(b)
}

// cleanSegment makes a name of a torrent a safe file or folder name on
// every system: no separator, no parent folder, no character or name that
// Windows refuses. A torrent can never write outside its download folder.
func cleanSegment(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			return '_'
		case unicode.IsControl(r) || r == unicode.ReplacementChar:
			return '_'
		}
		return r
	}, s)
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	base := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return "_" + s
	}
	if len(s) > 240 {
		s = strings.ToValidUTF8(s[:240], "")
	}
	return s
}

// TorrentFile writes the .torrent of the meta (kept in the data folder of
// the client, so that a magnet link is not fetched again).
func (m *Meta) TorrentFile() []byte {
	d := map[string]any{"info": torrent.RawValue(m.Info)}
	if len(m.Trackers) > 0 {
		d["announce"] = m.Trackers[0]
		var tiers []any
		for _, t := range m.Trackers {
			tiers = append(tiers, []any{t})
		}
		d["announce-list"] = tiers
	}
	return torrent.Encode(d)
}

// fileRange is the part of a file that covers a span of the torrent data.
type fileRange struct {
	file   int
	offset int64 // in the file
	length int64
}

// ranges splits the span [off, off+n) of the torrent data into file parts.
func (m *Meta) ranges(off, n int64) []fileRange {
	var out []fileRange
	for i, f := range m.Files {
		if n <= 0 {
			break
		}
		if off >= f.Offset+f.Length || f.Length == 0 {
			continue
		}
		in := off - f.Offset
		l := min(n, f.Length-in)
		out = append(out, fileRange{file: i, offset: in, length: l})
		off += l
		n -= l
	}
	return out
}
