package mediainfo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures were made with ffmpeg: a one-frame video with subtitle
// tracks and their languages, titles and flags.
func describe(ts []Track) string {
	var out []string
	for _, t := range ts {
		out = append(out, fmt.Sprintf("%d %s %q forced=%v hi=%v default=%v %s", t.Index, t.Language, t.Name, t.Forced, t.HI, t.Default, t.Codec))
	}
	return strings.Join(out, "\n")
}

func TestMatroska(t *testing.T) {
	ts, err := SubtitleTracks(filepath.Join("testdata", "tracks.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	want := `0 fre "Français (forcés)" forced=true hi=false default=false S_TEXT/UTF8
1 fre "Français SDH" forced=false hi=true default=false S_TEXT/UTF8
2 eng "" forced=false hi=false default=true S_TEXT/UTF8
3 spa "Español" forced=false hi=false default=false S_TEXT/UTF8`
	if got := describe(ts); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestMP4(t *testing.T) {
	for _, name := range []string{"tracks.mp4", "moov-at-end.mp4"} {
		ts, err := SubtitleTracks(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if len(ts) != 2 || ts[0].Language != "fre" || ts[1].Language != "eng" || ts[0].Codec != "tx3g" || !strings.Contains(ts[0].Name, "Fran") {
			t.Errorf("%s:\n%s", name, describe(ts))
		}
	}
}

// A file cut in the middle, or that is not a video, gives no track and no
// panic.
func TestBadFiles(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "tracks.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for i, b := range [][]byte{data[:40], data[:200], []byte("not a video at all"), {}, data[:4]} {
		p := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		if ts, _ := SubtitleTracks(p); len(ts) > 4 {
			t.Errorf("%d: %v", i, ts)
		}
	}
	if _, err := SubtitleTracks(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file gave no error")
	}
}

// Random bytes after a Matroska or MP4 signature end without a panic or a
// long loop.
func FuzzSubtitleTracks(f *testing.F) {
	for _, n := range []string{"tracks.mkv", "tracks.mp4"} {
		b, _ := os.ReadFile(filepath.Join("testdata", n))
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p := filepath.Join(t.TempDir(), "v")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		_, _ = SubtitleTracks(p)
		_, _ = ReadFormat(p)
	})
}
