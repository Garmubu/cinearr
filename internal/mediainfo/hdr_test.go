package mediainfo

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cinearr/internal/quality"
)

// The fixtures of an image were made with ffmpeg and x265; their names say
// nothing to Cinearr.
func TestHDR(t *testing.T) {
	for name, want := range map[string][]string{"hdr10": {quality.HDR10}, "hlg": {quality.HLG}, "sdr": nil} {
		for _, ext := range []string{".mkv", ".mp4"} {
			got, known, err := HDR(filepath.Join("testdata", "hdr", name+ext))
			if err != nil || !known || !slices.Equal(got, want) {
				t.Errorf("%s%s: %v %v %v", name, ext, got, known, err)
			}
		}
	}
	for _, name := range []string{"hevc-dts.mkv", "h264-ac3.mp4"} { // nothing about their colours
		if got, known, err := HDR(filepath.Join("testdata", name)); err != nil || known || got != nil {
			t.Errorf("%s: %v %v %v", name, got, known, err)
		}
	}
	if _, known, err := HDR(filepath.Join("testdata", "formats", "film.avi")); !errors.Is(err, ErrFormat) || known {
		t.Errorf("another format: %v %v", known, err)
	}
	if _, _, err := HDR("missing.mkv"); !os.IsNotExist(err) {
		t.Errorf("a missing file: %v", err)
	}
}

// Dolby Vision with, below it, what the other screens show.
func TestDolbyVision(t *testing.T) {
	for _, c := range []struct {
		what          string
		profile, base byte
		transfer      uint16
		want          []string
	}{
		{"alone", 5, 0, 2, []string{quality.DolbyVision}},
		{"alone, announced with the colours of HDR10", 5, 0, 16, []string{quality.DolbyVision}},
		{"over HDR10", 8, 1, 16, []string{quality.DolbyVision, quality.HDR10}},
		{"over HDR10, colours not specified", 8, 1, 2, []string{quality.DolbyVision, quality.HDR10}},
		{"of a UHD Blu-ray", 7, 6, 16, []string{quality.DolbyVision, quality.HDR10}},
		{"of a UHD Blu-ray, base not told", 7, 0, 16, []string{quality.DolbyVision, quality.HDR10}},
		{"over HLG", 8, 4, 18, []string{quality.DolbyVision, quality.HLG}},
		{"over SDR", 8, 2, 1, []string{quality.DolbyVision}},
	} {
		config := make([]byte, 24)
		config[0], config[2], config[3], config[4] = 1, c.profile<<1, 6<<3|5, c.base<<4
		for name, video := range map[string][]byte{"film.mkv": dolbyMKV(config, c.transfer), "film.mp4": dolbyMP4(config, c.transfer)} {
			p := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(p, video, 0o644); err != nil {
				t.Fatal(err)
			}
			if got, known, err := HDR(p); err != nil || !known || !slices.Equal(got, c.want) {
				t.Errorf("%s, %s: %v %v %v instead of %v", c.what, name, got, known, err, c.want)
			}
		}
	}
}

func joined(parts ...[]byte) []byte { return slices.Concat(parts...) }

func dolbyMKV(config []byte, transfer uint16) []byte {
	element := func(id uint32, content ...[]byte) []byte {
		b := joined(content...)
		head := binary.BigEndian.AppendUint32(nil, id)
		for head[0] == 0 {
			head = head[1:]
		}
		return joined(head, binary.BigEndian.AppendUint64(nil, 1<<56|uint64(len(b))), b)
	}
	return joined(element(0x1A45DFA3), element(mkvSegment, element(mkvTracks, element(mkvTrackEntry,
		element(mkvTrackType, []byte{videoTrack}),
		element(mkvCodecID, []byte("V_MPEGH/ISO/HEVC")),
		element(mkvVideo, element(mkvColour, element(mkvTransfer, []byte{byte(transfer)}))),
		element(mkvAddition, element(mkvAdditionType, []byte("dvcC")), element(mkvAdditionData, config)),
	))))
}

func dolbyMP4(config []byte, transfer uint16) []byte {
	atom := func(kind string, content ...[]byte) []byte {
		b := joined(content...)
		return joined(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), []byte(kind), b)
	}
	colours := binary.BigEndian.AppendUint16([]byte("nclx\x00\x09"), transfer)
	return joined(atom("ftyp", []byte("isom\x00\x00\x00\x00")), atom("moov", atom("trak", atom("mdia",
		atom("hdlr", make([]byte, 8), []byte("vide"), make([]byte, 13)),
		atom("minf", atom("stbl", atom("stsd", []byte{0, 0, 0, 0, 0, 0, 0, 1},
			atom("dvh1", make([]byte, 78), atom("colr", colours, []byte{0, 9, 0}), atom("dvcC", config)))))))))
}
