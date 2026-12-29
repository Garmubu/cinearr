package mediainfo

import (
	"errors"
	"math"
	"path/filepath"
	"testing"
)

// The fixtures were made with ffmpeg; the first one is cut before its images.
func TestReadFormat(t *testing.T) {
	for name, want := range map[string]Format{
		"hevc-dts.mkv":     {Container: "Matroska", Video: "HEVC", Audio: "DTS", Duration: .3},
		"h264-ac3.mp4":     {Container: "MP4", Video: "H.264", Audio: "AC-3", Duration: .3},
		"formats/film.avi": {Container: "AVI"},
		"formats/film.ts":  {Container: "MPEG-TS"},
	} {
		got, err := ReadFormat(filepath.Join("testdata", filepath.FromSlash(name)))
		if math.Abs(got.Duration-want.Duration) < .05 {
			got.Duration = want.Duration
		}
		if err != nil || got != want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if _, err := ReadFormat("format_test.go"); !errors.Is(err, ErrNotVideo) {
		t.Errorf("a file that is not a video: %v", err)
	}
	if _, err := ReadFormat("missing.mkv"); err == nil {
		t.Error("a file that is missing has a format")
	}
}

// TestCodecOf: the track of a kind that is played by default, and the names of the
// codecs that a Matroska file gives as an AVI does.
func TestCodecOf(t *testing.T) {
	track := func(kind uint64, codec string, byDefault bool, private string) Track {
		return Track{kind: kind, Codec: codec, Default: byDefault, private: []byte(private)}
	}
	for _, c := range []struct {
		tracks []Track
		want   string
	}{
		{nil, ""},
		{[]Track{track(videoTrack, "V_AV1", true, "")}, ""},
		{[]Track{track(audioTrack, "A_DTS", false, ""), track(audioTrack, "A_AAC", true, "")}, "AAC"},
		{[]Track{track(audioTrack, "A_DTS/MA", false, ""), track(audioTrack, "A_AAC", false, "")}, "DTS"},
		{[]Track{track(audioTrack, "A_AC3", true, ""), track(audioTrack, "A_AAC", true, "")}, "AC-3"},
		{[]Track{track(audioTrack, "A_MS/ACM", true, "\x01\x20")}, "DTS"},
		{[]Track{track(audioTrack, "A_MS/ACM", true, "")}, ""},
		{[]Track{track(audioTrack, "A_SOMETHING", true, "")}, ""},
	} {
		if got := codecOf(c.tracks, audioTrack); got != c.want {
			t.Errorf("%+v: %q instead of %q", c.tracks, got, c.want)
		}
	}
	if got := codecOf([]Track{track(videoTrack, "V_MS/VFW/FOURCC", true, "0123456789abcdefXVID")}, videoTrack); got != "MPEG-4" {
		t.Errorf("an old codec: %q", got)
	}
}
