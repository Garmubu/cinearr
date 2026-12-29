package mediainfo

import (
	"encoding/binary"
	"os"
	"strings"
)

// Format is what a television must be able to read to play a video.
type Format struct {
	// Container is the format of the file: Matroska, MP4, AVI, MPEG, MPEG-TS…
	Container string
	// Video and Audio are the codecs of the image and of the sound played by default:
	// H.264, HEVC, DTS… "" when they are not known, as in any other file than a
	// Matroska or MP4 one.
	Video, Audio string
	Duration     float64 // seconds, 0 when it is not known
}

// ReadFormat reads the format of a video.
func ReadFormat(path string) (Format, error) {
	f, err := os.Open(path)
	if err != nil {
		return Format{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Format{}, err
	}
	b := make([]byte, headSize)
	n, _ := f.ReadAt(b, 0)
	out := Format{Container: videoFormat(b[:n], st.Size())}
	if out.Container == "" {
		return out, ErrNotVideo
	}
	var tracks []Track
	tracks, out.Duration, _ = readTracks(f, st.Size())
	out.Video, out.Audio = codecOf(tracks, videoTrack), codecOf(tracks, audioTrack)
	return out, nil
}

// codecOf names the codec of the track of a kind that a player takes by default: the
// first one said to be so, or the first one.
func codecOf(tracks []Track, kind uint64) string {
	var first *Track
	for i := range tracks {
		if t := &tracks[i]; t.kind == kind && (first == nil || t.Default && !first.Default) {
			first = t
		}
	}
	if first == nil {
		return ""
	}
	id := first.Codec
	switch {
	case id == "V_MS/VFW/FOURCC" && len(first.private) >= 20: // as in an AVI
		id = strings.ToUpper(string(first.private[16:20]))
	case id == "A_MS/ACM" && len(first.private) >= 2:
		return waveCodecs[binary.LittleEndian.Uint16(first.private)]
	}
	for _, c := range codecs {
		if strings.HasPrefix(id, c.id) {
			return c.name
		}
	}
	return ""
}

// codecs are named by the start of their id: those of Matroska, then those of MP4 and
// of the older AVI.
var codecs = []struct{ id, name string }{
	{"V_MPEG4/ISO/AVC", "H.264"}, {"V_MPEGH/ISO/HEVC", "HEVC"}, {"V_AV1", "AV1"}, {"V_VP9", "VP9"}, {"V_VP8", "VP8"},
	{"V_MPEG4", "MPEG-4"}, {"V_MPEG2", "MPEG-2"}, {"V_MPEG1", "MPEG-1"}, {"V_THEORA", "Theora"},
	{"A_AAC", "AAC"}, {"A_AC3", "AC-3"}, {"A_EAC3", "E-AC-3"}, {"A_TRUEHD", "TrueHD"}, {"A_MLP", "TrueHD"}, {"A_DTS", "DTS"},
	{"A_FLAC", "FLAC"}, {"A_OPUS", "Opus"}, {"A_VORBIS", "Vorbis"}, {"A_MPEG/L3", "MP3"}, {"A_MPEG", "MP2"}, {"A_PCM", "PCM"},
	{"avc", "H.264"}, {"hvc", "HEVC"}, {"hev", "HEVC"}, {"dvh", "HEVC"}, {"av01", "AV1"}, {"vp09", "VP9"}, {"vp08", "VP8"}, {"mp4v", "MPEG-4"},
	{"mp4a", "AAC"}, {"ac-3", "AC-3"}, {"ec-3", "E-AC-3"}, {"dts", "DTS"}, {"mlpa", "TrueHD"}, {"Opus", "Opus"}, {"fLaC", "FLAC"}, {".mp3", "MP3"},
	{"H264", "H.264"}, {"X264", "H.264"}, {"XVID", "MPEG-4"}, {"DIVX", "MPEG-4"}, {"DX50", "MPEG-4"}, {"WVC1", "VC-1"}, {"WMV3", "VC-1"},
}

// waveCodecs are the numbers of the sounds of Windows.
var waveCodecs = map[uint16]string{0x55: "MP3", 0xFF: "AAC", 0x2000: "AC-3", 0x2001: "DTS", 1: "PCM"}
