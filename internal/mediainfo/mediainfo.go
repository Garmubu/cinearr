// Package mediainfo reads video files with the standard library only: whether
// a file is one (video.go), its format (format.go), whether its image is in HDR
// (hdr.go), and the subtitle tracks stored inside it (Matroska/WebM and MP4/MOV), with their language, name and
// flags, as the players list them.
package mediainfo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strings"
)

// Track is a subtitle track of a video.
type Track struct {
	Index    int    // order among the subtitle tracks of the file, from 0
	Language string // as written in the file: ISO 639-2 ("fre") or BCP 47 ("fr-FR"); "" if unknown
	Name     string // title of the track ("Français (forcés)", "SDH")
	Codec    string // S_TEXT/UTF8, S_HDMV/PGS, tx3g…
	Default  bool
	Forced   bool
	HI       bool // for the deaf and hard of hearing

	kind     uint64 // as Matroska numbers them, 0 for another
	private  []byte // Matroska: what the codec needs besides
	transfer uint64 // of a video: see hdr.go
	dolby    []byte // configuration of Dolby Vision
}

// The kinds of tracks.
const (
	videoTrack    = 1
	audioTrack    = 2
	subtitleTrack = 17
)

// ErrFormat is returned for a file that is neither Matroska nor MP4.
var ErrFormat = errors.New("not a Matroska or MP4 file")

// SubtitleTracks lists the subtitle tracks of a video file.
func SubtitleTracks(path string) ([]Track, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	tracks, _, err := readTracks(f, st.Size())
	tracks = slices.DeleteFunc(tracks, func(t Track) bool { return t.kind != subtitleTrack })
	for i := range tracks {
		tracks[i].Index = i
		name := strings.ToLower(tracks[i].Name)
		if strings.Contains(name, "forced") || strings.Contains(name, "forcé") || strings.Contains(name, "forzad") {
			tracks[i].Forced = true
		}
		if containsWord(name, "sdh", "hi", "cc", "malentendants", "sourds", "deaf", "hearing") {
			tracks[i].HI = true
		}
	}
	return tracks, err
}

// readTracks lists the tracks of a Matroska or MP4 file, and gives its duration in
// seconds (0 when it does not say).
func readTracks(r io.ReaderAt, size int64) (tracks []Track, duration float64, err error) {
	var head [12]byte
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return nil, 0, ErrFormat
	}
	if bytes.Equal(head[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return matroska(r, size)
	}
	switch string(head[4:8]) {
	case "ftyp", "moov", "mdat", "free", "wide":
		return mp4(r, size)
	}
	return nil, 0, ErrFormat
}

func containsWord(s string, words ...string) bool {
	f := strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
	})
	for _, w := range f {
		for _, x := range words {
			if w == x {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- Matroska

// Element ids of Matroska (https://www.matroska.org/technical/elements.html).
const (
	mkvDocType       = 0x4282
	mkvSegment       = 0x18538067
	mkvSeekHead      = 0x114D9B74
	mkvSeek          = 0x4DBB
	mkvSeekID        = 0x53AB
	mkvSeekPosition  = 0x53AC
	mkvInfo          = 0x1549A966
	mkvTimestamp     = 0x2AD7B1 // the unit of the duration, in nanoseconds
	mkvDuration      = 0x4489
	mkvTracks        = 0x1654AE6B
	mkvTrackEntry    = 0xAE
	mkvTrackType     = 0x83
	mkvCodecID       = 0x86
	mkvCodecPrivate  = 0x63A2
	mkvName          = 0x536E
	mkvLanguage      = 0x22B59C
	mkvLanguageBCP47 = 0x22B59D
	mkvFlagDefault   = 0x88
	mkvFlagForced    = 0x55AA
	mkvFlagHI        = 0x55AB
	mkvVideo         = 0xE0
	mkvColour        = 0x55B0
	mkvTransfer      = 0x55BA
	mkvAddition      = 0x41E4 // BlockAdditionMapping
	mkvAdditionType  = 0x41E7
	mkvAdditionData  = 0x41ED
	mkvCluster       = 0x1F43B675
)

// ebmlReader reads EBML elements at given offsets of the file.
type ebmlReader struct {
	r    io.ReaderAt
	size int64
}

// vint reads a variable-size integer at off; id keeps the length marker
// (element ids), else it is removed (sizes). unknown is set for a size of
// all ones (unknown length).
func (e ebmlReader) vint(off int64, id bool) (v uint64, n int, unknown bool, err error) {
	var b [8]byte
	if _, err = e.r.ReadAt(b[:1], off); err != nil {
		return
	}
	n = 1
	for mask := byte(0x80); n <= 8 && b[0]&mask == 0; mask >>= 1 {
		n++
	}
	if n > 8 || (id && n > 4) {
		return 0, 0, false, ErrFormat
	}
	if n > 1 {
		if _, err = e.r.ReadAt(b[1:n], off+1); err != nil {
			return
		}
	}
	v = uint64(b[0])
	if !id {
		v &= uint64(0xFF >> n)
	}
	allOnes := v == uint64(0xFF>>n)
	for i := 1; i < n; i++ {
		v = v<<8 | uint64(b[i])
		allOnes = allOnes && b[i] == 0xFF
	}
	return v, n, !id && allOnes, nil
}

// element reads the header of the element at off: its id, the offset of
// its data and its size (-1 when unknown).
func (e ebmlReader) element(off int64) (id uint64, data, size int64, err error) {
	id, n, _, err := e.vint(off, true)
	if err != nil {
		return
	}
	s, m, unknown, err := e.vint(off+int64(n), false)
	if err != nil {
		return
	}
	data = off + int64(n+m)
	size = int64(s)
	if unknown {
		size = -1
	} else if size < 0 || data+size > e.size {
		size = e.size - data // a truncated file: read what is there
	}
	return
}

// children calls fn for each element in [start, end).
func (e ebmlReader) children(start, end int64, fn func(id uint64, data, size int64) bool) error {
	for off, n := start, 0; off < end && n < 100000; n++ {
		id, data, size, err := e.element(off)
		if err != nil {
			return err
		}
		if !fn(id, data, size) || size < 0 {
			return nil
		}
		off = data + size
	}
	return nil
}

func (e ebmlReader) bytes(data, size int64) []byte {
	if size <= 0 || size > 1<<16 {
		return nil
	}
	b := make([]byte, size)
	if _, err := e.r.ReadAt(b, data); err != nil {
		return nil
	}
	return b
}

func (e ebmlReader) uint(data, size int64) uint64 {
	var v uint64
	for _, c := range e.bytes(data, size) {
		v = v<<8 | uint64(c)
	}
	return v
}

func (e ebmlReader) str(data, size int64) string {
	return strings.TrimRight(string(e.bytes(data, size)), "\x00")
}

func matroska(r io.ReaderAt, fileSize int64) (tracks []Track, duration float64, err error) {
	e := ebmlReader{r, fileSize}
	_, data, size, err := e.element(0) // EBML header
	if err != nil || size < 0 {
		return nil, 0, ErrFormat
	}
	id, segData, segSize, err := e.element(data + size)
	if err != nil || id != mkvSegment {
		return nil, 0, ErrFormat
	}
	segEnd := fileSize
	if segSize >= 0 {
		segEnd = segData + segSize
	}
	tracksAt := int64(-1)
	found := false
	err = e.children(segData, segEnd, func(id uint64, data, size int64) bool {
		switch id {
		case mkvInfo: // before the tracks
			duration = e.duration(data, size)
		case mkvTracks:
			tracks, found = e.tracks(data, size), true
			return false
		case mkvSeekHead:
			e.children(data, data+size, func(id uint64, d, s int64) bool {
				if id != mkvSeek {
					return true
				}
				var target []byte
				pos := int64(-1)
				e.children(d, d+s, func(id uint64, d2, s2 int64) bool {
					switch id {
					case mkvSeekID:
						target = e.bytes(d2, s2)
					case mkvSeekPosition:
						pos = int64(e.uint(d2, s2))
					}
					return true
				})
				if bytes.Equal(target, []byte{0x16, 0x54, 0xAE, 0x6B}) && pos >= 0 {
					tracksAt = segData + pos
				}
				return true
			})
		case mkvCluster:
			return false // the media: the tracks come before, or through the seek head
		}
		return true
	})
	if !found && tracksAt >= 0 {
		if id, data, size, err2 := e.element(tracksAt); err2 == nil && id == mkvTracks {
			tracks, found = e.tracks(data, size), true
		}
	}
	if !found {
		return nil, duration, err
	}
	return tracks, duration, nil
}

// duration reads the information on a Matroska file.
func (e ebmlReader) duration(data, size int64) float64 {
	unit, length := 1e6, 0.0
	e.children(data, data+size, func(id uint64, d, s int64) bool {
		switch id {
		case mkvTimestamp:
			unit = float64(e.uint(d, s))
		case mkvDuration:
			switch v := e.uint(d, s); s {
			case 4:
				length = float64(math.Float32frombits(uint32(v)))
			case 8:
				length = math.Float64frombits(v)
			}
		}
		return true
	})
	if v := length * unit / 1e9; v > 0 && v < maxDuration {
		return v
	}
	return 0
}

// maxDuration, in seconds: above, a file does not make sense.
const maxDuration = 100 * 60 * 60

func (e ebmlReader) tracks(data, size int64) []Track {
	var out []Track
	e.children(data, data+size, func(id uint64, d, s int64) bool {
		if id != mkvTrackEntry {
			return true
		}
		t := Track{Default: true} // the default of the format
		lang, bcp47 := "eng", ""  // Language defaults to English in Matroska
		e.children(d, d+s, func(id uint64, d2, s2 int64) bool {
			switch id {
			case mkvTrackType:
				t.kind = e.uint(d2, s2)
			case mkvCodecID:
				t.Codec = e.str(d2, s2)
			case mkvCodecPrivate:
				t.private = e.bytes(d2, min(s2, 64))
			case mkvName:
				t.Name = e.str(d2, s2)
			case mkvLanguage:
				lang = e.str(d2, s2)
			case mkvLanguageBCP47:
				bcp47 = e.str(d2, s2) // more precise than Language, when present
			case mkvFlagDefault:
				t.Default = e.uint(d2, s2) == 1
			case mkvFlagForced:
				t.Forced = e.uint(d2, s2) == 1
			case mkvFlagHI:
				t.HI = e.uint(d2, s2) == 1
			case mkvVideo:
				e.mkvColours(d2, s2, &t)
			case mkvAddition:
				e.mkvAddition(d2, s2, &t)
			}
			return true
		})
		t.Language = lang
		if bcp47 != "" {
			t.Language = bcp47
		}
		if t.Language == "und" {
			t.Language = ""
		}
		out = append(out, t)
		return true
	})
	return out
}

// ---------------------------------------------------------------- MP4

type box struct {
	kind       string
	data, size int64 // after the header
}

// boxes lists the boxes in [start, end).
func boxes(r io.ReaderAt, start, end int64) []box {
	var out []box
	for off := start; off+8 <= end && len(out) < 10000; {
		var h [16]byte
		if _, err := r.ReadAt(h[:8], off); err != nil {
			break
		}
		size := int64(binary.BigEndian.Uint32(h[:4]))
		hdr := int64(8)
		switch size {
		case 1:
			if _, err := r.ReadAt(h[8:16], off+8); err != nil {
				return out
			}
			size, hdr = int64(binary.BigEndian.Uint64(h[8:16])), 16
		case 0:
			size = end - off
		}
		if size < hdr || off+size > end {
			size = end - off // a truncated file
			if size < hdr {
				break
			}
		}
		out = append(out, box{string(h[4:8]), off + hdr, size - hdr})
		off += size
	}
	return out
}

func find(list []box, kind string) (box, bool) {
	for _, b := range list {
		if b.kind == kind {
			return b, true
		}
	}
	return box{}, false
}

func read(r io.ReaderAt, b box, max int64) []byte {
	n := b.size
	if n > max {
		n = max
	}
	if n <= 0 {
		return nil
	}
	buf := make([]byte, n)
	if _, err := r.ReadAt(buf, b.data); err != nil {
		return nil
	}
	return buf
}

// mp4Kinds are the kinds of the tracks of an MP4. "text" is left out: QuickTime keeps
// the chapters in such tracks.
var mp4Kinds = map[string]uint64{"vide": videoTrack, "soun": audioTrack, "sbtl": subtitleTrack, "subt": subtitleTrack}

func mp4(r io.ReaderAt, fileSize int64) (out []Track, duration float64, err error) {
	moov, ok := find(boxes(r, 0, fileSize), "moov")
	if !ok {
		return nil, 0, ErrFormat
	}
	for _, trak := range boxes(r, moov.data, moov.data+moov.size) {
		if trak.kind == "mvhd" {
			duration = mp4Duration(read(r, trak, 64))
		}
		if trak.kind != "trak" {
			continue
		}
		parts := boxes(r, trak.data, trak.data+trak.size)
		mdia, ok := find(parts, "mdia")
		if !ok {
			continue
		}
		in := boxes(r, mdia.data, mdia.data+mdia.size)
		hdlr, ok := find(in, "hdlr")
		h := read(r, hdlr, 256)
		if !ok || len(h) < 12 {
			continue
		}
		t := Track{kind: mp4Kinds[string(h[8:12])]}
		if t.kind == 0 {
			continue
		}
		if len(h) > 24 {
			t.Name = strings.TrimRight(string(h[24:]), "\x00")
		}
		if mdhd, ok := find(in, "mdhd"); ok {
			m := read(r, mdhd, 64)
			at := 20 // version 0
			if len(m) > 0 && m[0] == 1 {
				at = 32
			}
			if len(m) >= at+2 {
				if l := binary.BigEndian.Uint16(m[at:]); l != 0 && l != 0x55C4 { // 0x55C4 = "und"
					t.Language = string([]byte{byte(l>>10&0x1F) + 0x60, byte(l>>5&0x1F) + 0x60, byte(l&0x1F) + 0x60})
				}
			}
		}
		if elng, ok := find(in, "elng"); ok {
			if b := read(r, elng, 64); len(b) > 4 {
				t.Language = strings.TrimRight(string(b[4:]), "\x00")
			}
		}
		if tkhd, ok := find(parts, "tkhd"); ok {
			if b := read(r, tkhd, 4); len(b) == 4 {
				t.Default = b[3]&0x01 != 0 // enabled
			}
		}
		if udta, ok := find(parts, "udta"); ok {
			if name, ok := find(boxes(r, udta.data, udta.data+udta.size), "name"); ok {
				t.Name = strings.TrimRight(string(read(r, name, 512)), "\x00")
			}
		}
		// the codec, and the "all samples are forced" flag of tx3g
		if minf, ok := find(in, "minf"); ok {
			if stbl, ok := find(boxes(r, minf.data, minf.data+minf.size), "stbl"); ok {
				if stsd, ok := find(boxes(r, stbl.data, stbl.data+stbl.size), "stsd"); ok {
					if entries := boxes(r, stsd.data+8, stsd.data+stsd.size); len(entries) > 0 {
						t.Codec = entries[0].kind
						if b := read(r, entries[0], 12); t.Codec == "tx3g" && len(b) >= 12 && binary.BigEndian.Uint32(b[8:12])&0x40000000 != 0 {
							t.Forced = true
						}
						if t.kind == videoTrack {
							mp4Colours(r, entries[0], &t)
						}
					}
				}
			}
		}
		out = append(out, t)
	}
	return out, duration, nil
}

// mp4Duration reads the header of a film.
func mp4Duration(b []byte) float64 {
	var unit, length uint64
	switch {
	case len(b) >= 32 && b[0] == 1:
		unit, length = uint64(binary.BigEndian.Uint32(b[20:])), binary.BigEndian.Uint64(b[24:])
	case len(b) >= 20:
		unit, length = uint64(binary.BigEndian.Uint32(b[12:])), uint64(binary.BigEndian.Uint32(b[16:]))
	}
	if unit == 0 {
		return 0
	}
	if v := float64(length) / float64(unit); v < maxDuration {
		return v
	}
	return 0
}
