package mediainfo

import (
	"encoding/binary"
	"io"
	"os"
	"slices"

	"cinearr/internal/quality"
)

// Transfer functions of the colours, by their number in every format (ITU-T
// H.273): 2 stands for not specified.
const (
	transferUnknown = 2
	transferPQ      = 16 // SMPTE ST 2084, that of HDR10
	transferHLG     = 18
)

// HDR reads the formats of HDR that a Matroska or MP4 video announces. known
// tells that it says something of its colours: a video of which nothing is
// known may be in HDR. HDR10+ is not announced: it looks like HDR10.
func HDR(path string) (formats []string, known bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	tracks, _, err := readTracks(f, st.Size())
	i := slices.IndexFunc(tracks, func(t Track) bool { return t.kind == videoTrack })
	if err != nil || i < 0 {
		return nil, false, err
	}
	formats, known = tracks[i].hdr()
	return formats, known, nil
}

func (t Track) hdr() (formats []string, known bool) {
	transfer := t.transfer
	if len(t.dolby) >= 5 {
		// the configuration of Dolby Vision tells what a screen without it
		// sees, whatever the colours announced
		formats = append(formats, quality.DolbyVision)
		profile, base := t.dolby[2]>>1, t.dolby[4]>>4
		switch {
		case base == 1 || base == 6:
			transfer = transferPQ
		case base == 4:
			transfer = transferHLG
		case base != 0 || profile == 5 || profile == 10: // SDR, or nothing but Dolby Vision
			return formats, true
		}
	}
	switch transfer {
	case 0, transferUnknown:
		return formats, len(formats) > 0
	case transferPQ:
		formats = append(formats, quality.HDR10)
	case transferHLG:
		formats = append(formats, quality.HLG)
	}
	return formats, true
}

// mp4Colours reads what the description of a video track says of its colours,
// after its 78 bytes common to every codec.
func mp4Colours(r io.ReaderAt, entry box, t *Track) {
	for _, b := range boxes(r, entry.data+78, entry.data+entry.size) {
		switch b.kind {
		case "colr":
			if c := read(r, b, 8); len(c) == 8 && (string(c[:4]) == "nclx" || string(c[:4]) == "nclc") {
				t.transfer = uint64(binary.BigEndian.Uint16(c[6:]))
			}
		case "dvcC", "dvvC", "dvwC":
			t.dolby = read(r, b, 24)
		}
	}
}

// mkvColours reads the video part of a Matroska track.
func (e ebmlReader) mkvColours(data, size int64, t *Track) {
	e.children(data, data+size, func(id uint64, d, s int64) bool {
		if id == mkvColour {
			e.children(d, d+s, func(id uint64, d, s int64) bool {
				if id == mkvTransfer {
					t.transfer = e.uint(d, s)
				}
				return true
			})
		}
		return true
	})
}

// mkvAddition reads what the blocks of a Matroska track hold besides, for the
// configuration of Dolby Vision: its kind is the name of the box of an MP4.
func (e ebmlReader) mkvAddition(data, size int64, t *Track) {
	var kind uint64
	var config []byte
	e.children(data, data+size, func(id uint64, d, s int64) bool {
		switch id {
		case mkvAdditionType:
			kind = e.uint(d, s)
		case mkvAdditionData:
			config = e.bytes(d, min(s, 24))
		}
		return true
	})
	switch kind {
	case 0x64766343, 0x64767643, 0x64767743: // dvcC, dvvC, dvwC
		t.dolby = config
	}
}
