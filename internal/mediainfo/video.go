package mediainfo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// What a file really is: the extension of a name proves nothing, the start
// of the content does.

// ErrNotVideo is returned by CheckVideo for a file whose content is that of
// no video format.
var ErrNotVideo = errors.New("not a video")

// ErrNoStart is the ErrNotVideo of a file that only holds zeros where a video
// starts, as while it downloads.
var ErrNoStart = fmt.Errorf("%w: its start is empty", ErrNotVideo)

const (
	// headSize is what CheckVideo reads, the size of a block of a torrent.
	headSize = 16 << 10
	// tsPackets is how many packets of a transport stream in a row are
	// looked at, tsLongest the size of the longest ones.
	tsPackets, tsLongest = 8, 204
)

// CheckVideo reads the start of a file and tells whether it is a video, in
// any format known whatever its extension: nil, ErrNotVideo, or what
// prevented from reading it (a disk unplugged, no right to read).
func CheckVideo(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return ErrNotVideo
	}
	return CheckStart(f, st.Size())
}

// CheckStart is CheckVideo for a content of size bytes, whose start it reads.
func CheckStart(r io.Reader, size int64) error {
	b := make([]byte, headSize)
	n, err := io.ReadFull(r, b)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	return checkStart(b[:n], size)
}

// checkStart judges a file of size bytes by its start b.
func checkStart(b []byte, size int64) error {
	if videoFormat(b, size) != "" {
		return nil
	}
	// too little to recognise any format, then nothing
	if n := len(bytes.TrimRight(b, "\x00")); n < len(b) && n < (tsPackets+1)*tsLongest || len(b) == 0 {
		return ErrNoStart
	}
	return ErrNotVideo
}

// signatures are the formats recognised by their first bytes. The last ones,
// recordings of a television, are only met in old libraries.
var signatures = []struct{ start, format string }{
	{"\x30\x26\xB2\x75\x8E\x66\xCF\x11\xA6\xD9\x00\xAA\x00\x62\xCE\x6C", "ASF"},
	{"FLV\x01", "FLV"},
	{"OggS\x00", "Ogg"},
	{".RMF", "RealMedia"},
	{"\xB7\xD8\x00\x20\x37\x49\xDA\x11\xA6\x4E\x00\x07\xE9\x5E\xAD\x8D", "WTV"},
	{"NuppelVideo\x00", "NuppelVideo"},
	{"MythTVVideo\x00", "NuppelVideo"},
	{"\xF5\x46\x7A\xBD", "TiVo"},
	{"NSVf", "NSV"},
	{"NSVs", "NSV"},
}

// videoFormat recognises the format of a video of size bytes by its start b,
// "" when it is none.
func videoFormat(b []byte, size int64) string {
	for _, s := range signatures {
		if bytes.HasPrefix(b, []byte(s.start)) {
			return s.format
		}
	}
	switch {
	case isMatroska(b):
		return "Matroska"
	case isMP4(b, size):
		return "MP4"
	case isAVI(b):
		return "AVI"
	case isMPEG(b):
		return "MPEG"
	case isTransportStream(b):
		return "MPEG-TS"
	}
	return ""
}

// isAVI reads the header of a RIFF file: a sound (WAV) and a picture (WebP)
// have one too. "AVI" may be followed by a control character (some DivX), and
// a video CD copied as it is holds its MPEG in a "CDXA".
func isAVI(b []byte) bool {
	if len(b) < 12 || string(b[:4]) != "RIFF" {
		return false
	}
	kind := string(b[8:12])
	return kind[:3] == "AVI" || kind == "CDXA"
}

// isMatroska reads the EBML header, whole: other formats have one too.
func isMatroska(b []byte) bool {
	if !bytes.HasPrefix(b, []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return false
	}
	e := ebmlReader{bytes.NewReader(b), 1 << 50} // so that a length is given as it is written
	_, data, size, err := e.element(0)
	if err != nil || size <= 0 || size > int64(len(b))-data {
		return false
	}
	kind := "matroska" // when it is not given
	err = e.children(data, data+size, func(id uint64, data, size int64) bool {
		if id == mkvDocType {
			kind = e.str(data, size)
			return false
		}
		return true
	})
	return err == nil && (kind == "matroska" || kind == "webm")
}

// imageBrands are the brands of the pictures that share the container of MP4
// (HEIC, AVIF, raw files of cameras).
var imageBrands = map[string]bool{"heic": true, "heix": true, "heim": true, "heis": true, "mif1": true, "avif": true, "crx ": true}

// isMP4 reads the first boxes of an MP4 or QuickTime file; older ones have no
// "ftyp".
func isMP4(b []byte, size int64) bool {
	off := int64(0)
	for off+16 <= int64(len(b)) {
		n, kind, head := int64(binary.BigEndian.Uint32(b[off:])), string(b[off+4:off+8]), int64(8)
		switch n {
		case 0: // up to the end of the file
			n = size - off
		case 1:
			n, head = int64(binary.BigEndian.Uint64(b[off+8:])), 16
		}
		if n < head || n > 1<<50 {
			return false
		}
		switch kind {
		case "ftyp":
			return head == 8 && n >= 16 && !imageBrands[string(b[off+8:off+12])]
		case "moov", "mdat":
			return true
		case "free", "skip", "wide", "pnot", "junk", "pict", "udta", "uuid": // something else follows
			off += n
		default:
			return false
		}
	}
	return off+16 > headSize && off < size // the first box is longer than what was read
}

// isMPEG recognises a program stream (VOB, MPG) or the picture alone (M2V) by
// their first start code, after any number of zeros: a pack, one of the
// packets of a recording cut anywhere, or the header of a sequence.
func isMPEG(b []byte) bool {
	rest := bytes.TrimLeft(b, "\x00")
	return len(b)-len(rest) >= 2 && len(rest) >= 2 && rest[0] == 1 && (rest[1] == 0xB3 || rest[1] >= 0xBA && rest[1] <= 0xEF)
}

// isTransportStream looks for the byte that begins each packet of a transport
// stream: every 188 bytes, 192 on a Blu-ray (M2TS), 204 in some broadcasts. A
// recording may start in the middle of a packet.
func isTransportStream(b []byte) bool {
	for _, n := range []int{188, 192, tsLongest} {
		for off := 0; off < n && off+(tsPackets-1)*n < len(b); off++ {
			k := 0
			for k < tsPackets && b[off+k*n] == 0x47 {
				k++
			}
			if k == tsPackets {
				return true
			}
		}
	}
	return false
}

// IsDisc tells the image of a disc (ISO 9660 or UDF) or the index of a DVD
// copied in a folder (IFO): not a video, but some players open the film of
// the disc from it.
func IsDisc(path string) bool {
	at, ids := int64(16*2048+1), []string{"CD001", "BEA01"} // the first descriptor, in the sector 16
	switch strings.ToLower(filepath.Ext(path)) {
	case ".iso", ".img":
	case ".ifo":
		at, ids = 0, []string{"DVDVI"} // "DVDVIDEO-VMG" or "DVDVIDEO-VTS"
	default:
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var id [5]byte
	_, err = f.ReadAt(id[:], at)
	return err == nil && slices.Contains(ids, string(id[:]))
}
