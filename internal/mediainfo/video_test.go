package mediainfo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// samples are the first bytes of short videos made with ffmpeg, one for each
// format: testdata/formats.
func samples(t testing.TB) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob("testdata/formats/film.*")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no sample: %v", err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Ext(p)] = b
	}
	return out
}

// TestCheckVideoFormats: a video of each format is recognised, whatever the
// extension of its name.
func TestCheckVideoFormats(t *testing.T) {
	want := map[string]string{".mkv": "Matroska", ".webm": "Matroska", ".mp4": "MP4", ".mov": "MP4", ".avi": "AVI",
		".ts": "MPEG-TS", ".m2ts": "MPEG-TS", ".mpg": "MPEG", ".vob": "MPEG", ".m2v": "MPEG", ".wmv": "ASF", ".flv": "FLV",
		".ogv": "Ogg", ".rm": "RealMedia"}
	all := samples(t)
	for ext, format := range want {
		b := all[ext]
		if got := videoFormat(b[:min(len(b), headSize)], int64(len(b))); got != format {
			t.Errorf("%s: %q, want %q", ext, got, format)
		}
		p := filepath.Join(t.TempDir(), "film.mkv")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := CheckVideo(p); err != nil {
			t.Errorf("%s named .mkv: %v", ext, err)
		}
	}
	if len(all) != len(want) {
		t.Errorf("%d samples, %d checked", len(all), len(want))
	}
}

// atom is a box of an MP4 with n bytes after its header.
func atom(kind string, n int) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(8+n)), append([]byte(kind), make([]byte, n)...)...)
}

// repeated is a stream of packets of n bytes that begin with head, without its
// first cut bytes.
func repeated(head string, n, cut int) []byte {
	one := append([]byte(head), bytes.Repeat([]byte{0xAB}, n-len(head))...)
	return bytes.Repeat(one, 40)[cut:]
}

// TestCheckVideoVariants: less common starts of the same formats, and the
// recordings of the old libraries.
func TestCheckVideoVariants(t *testing.T) {
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	large := binary.BigEndian.AppendUint64([]byte("\x00\x00\x00\x01mdat"), 1<<33)
	for name, b := range map[string][]byte{
		"MP4 whose fragments come later": join(atom("ftyp", 16), atom("free", 100)),
		"QuickTime without ftyp":         join(atom("wide", 0), atom("mdat", 500)),
		"QuickTime, its index first":     atom("moov", 500),
		"MP4 of more than 4 GB":          join(large, make([]byte, 100)),
		"MP4 up to its end":              join([]byte("\x00\x00\x00\x00mdat"), bytes.Repeat([]byte{1}, 100)),
		"QuickTime after a long box":     join(atom("free", 40000), atom("moov", 500)),
		"AVI of DivX":                    []byte("RIFF\x00\x10\x00\x00AVI\x19LIST...."),
		"video CD":                       []byte("RIFF\x00\x10\x00\x00CDXAfmt ...."),
		"broadcast of 204 bytes":         repeated("\x47", 204, 0),
		"broadcast cut anywhere":         repeated("\x47", 188, 77),
		"Blu-ray":                        repeated("\x00\x01\x02\x03\x47", 192, 0),
		"program stream after zeros":     join(make([]byte, 300), []byte("\x01\xBA\x44")),
		"program stream cut":             []byte("\x00\x00\x01\xE0\x07\xEC\x81"),
		"Windows Media Center":           join([]byte("\xB7\xD8\x00\x20\x37\x49\xDA\x11\xA6\x4E\x00\x07\xE9\x5E\xAD\x8D"), make([]byte, 40)),
	} {
		if err := checkStart(b[:min(len(b), headSize)], int64(len(b))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// notVideos are files of other kinds, whatever their name says.
func notVideos() map[string][]byte {
	fill := bytes.Repeat([]byte("0123456789abcdef"), 4096)
	with := func(start string) []byte { return append([]byte(start), fill...) }
	return map[string][]byte{
		"text":              []byte("Download the film at this address\r\n"),
		"long text":         bytes.Repeat([]byte("Download the film at this address\r\n"), 2000),
		"text of G":         bytes.Repeat([]byte("GGGG\n"), 5000),
		"web page":          []byte("<!DOCTYPE html><html><script>1</script></html>"),
		"playlist":          []byte("#EXTM3U\n#EXTINF:1,Film\nhttp://127.0.0.1/film.mkv\n"),
		"edit list":         []byte("# mpv EDL v0\nother.mkv,0,10\n"),
		"address":           []byte("http://127.0.0.1/film.mkv"),
		"shortcut (.url)":   []byte("[InternetShortcut]\r\nURL=http://127.0.0.1/\r\n"),
		"shortcut (.lnk)":   with("L\x00\x00\x00\x01\x14\x02\x00\x00\x00\x00\x00\xC0\x00\x00\x00\x00\x00\x00F"),
		"program (Windows)": with("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xFF\xFF\x00\x00"),
		"program (Linux)":   with("\x7FELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00"),
		"program (macOS)":   with("\xCF\xFA\xED\xFE\x07\x00\x00\x01"),
		"script":            []byte("#!/bin/sh\necho film\n"),
		"ZIP":               with("PK\x03\x04\x14\x00\x00\x00\x08\x00"),
		"RAR":               with("Rar!\x1A\x07\x01\x00"),
		"7z":                with("7z\xBC\xAF\x27\x1C\x00\x04"),
		"PDF":               with("%PDF-1.7\n"),
		"picture (JPEG)":    with("\xFF\xD8\xFF\xE0\x00\x10JFIF\x00"),
		"picture (PNG)":     with("\x89PNG\r\n\x1A\n\x00\x00\x00\x0DIHDR"),
		"picture (icon)":    with("\x00\x00\x01\x00\x01\x00\x20\x20"),
		"picture (WebP)":    with("RIFF\x00\x10\x00\x00WEBPVP8 "),
		"picture (HEIC)":    with("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00"),
		"sound (WAV)":       with("RIFF\x00\x10\x00\x00WAVEfmt "),
		"sound (MP3)":       with("ID3\x04\x00\x00\x00\x00\x00\x00"),
		"other EBML":        with("\x1A\x45\xDF\xA3\x87\x42\x82\x84text"),
		"cut EBML":          with("\x1A\x45\xDF\xA3"),
		"impossible box":    with("\x00\x00\x00\x02ftypisom"),
		"unknown box":       with("\x00\x00\x00\x18abcdisom"),
		"noise":             bytes.Repeat([]byte{0x9C, 0x17, 0xE4, 0x5B, 0x02, 0xD1, 0x70}, 5000),
	}
}

func TestCheckVideoOthers(t *testing.T) {
	dir := t.TempDir()
	for name, b := range notVideos() {
		p := filepath.Join(dir, "film.mkv")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := CheckVideo(p); !errors.Is(err, ErrNotVideo) || errors.Is(err, ErrNoStart) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := CheckVideo(dir); !errors.Is(err, ErrNotVideo) {
		t.Errorf("a folder: %v", err)
	}
}

// TestCheckVideoWhileDownloading: a video whose first bytes have not all
// arrived (zeros in their place) is never taken for something else.
func TestCheckVideoWhileDownloading(t *testing.T) {
	for _, b := range [][]byte{nil, make([]byte, 1), make([]byte, 100), make([]byte, headSize)} {
		if err := checkStart(b, 1<<30); !errors.Is(err, ErrNoStart) || !errors.Is(err, ErrNotVideo) {
			t.Errorf("%d zeros: %v", len(b), err)
		}
	}
	for ext, b := range samples(t) {
		for n := range min(len(b), 4096) {
			start := make([]byte, headSize)
			copy(start, b[:n])
			if err := checkStart(start, 1<<30); err != nil && !errors.Is(err, ErrNoStart) {
				t.Fatalf("%s, %d bytes arrived: %v", ext, n, err)
			}
		}
	}
}

// TestCheckVideoUnreadable: what prevents from reading a file says nothing of
// what it holds.
func TestCheckVideoUnreadable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "film.mkv")
	if err := CheckVideo(p); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotVideo) {
		t.Errorf("no file: %v", err)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the rights do not apply here")
	}
	if err := os.WriteFile(p, []byte("text"), 0); err != nil {
		t.Fatal(err)
	}
	if err := CheckVideo(p); !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrNotVideo) {
		t.Errorf("no right to read: %v", err)
	}
}

func TestIsDisc(t *testing.T) {
	dir := t.TempDir()
	image := func(id string) []byte { return append(make([]byte, 16*2048+1), id...) }
	for _, c := range []struct {
		name string
		body []byte
		want bool
	}{
		{"dvd.iso", image("CD001\x01"), true},
		{"bluray.ISO", image("BEA01\x01"), true},
		{"disc.img", image("CD001\x01"), true},
		{"VIDEO_TS.IFO", []byte("DVDVIDEO-VMG\x00"), true},
		{"text.iso", []byte("http://127.0.0.1/film.mkv"), false},
		{"text.ifo", []byte("http://127.0.0.1/film.mkv"), false},
		{"image.mkv", image("CD001\x01"), false},
	} {
		p := filepath.Join(dir, c.name)
		if err := os.WriteFile(p, c.body, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := IsDisc(p); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
		if err := CheckVideo(p); !errors.Is(err, ErrNotVideo) {
			t.Errorf("%s is a video: %v", c.name, err)
		}
	}
	if IsDisc(filepath.Join(dir, "missing.iso")) {
		t.Error("a missing file is a disc")
	}
}

// FuzzCheckVideo: no content makes the reading fail otherwise than by an answer.
func FuzzCheckVideo(f *testing.F) {
	for _, b := range samples(f) {
		f.Add(b[:min(len(b), 300)], int64(len(b)))
	}
	for name, b := range notVideos() {
		if !strings.Contains(name, "long") {
			f.Add(b[:min(len(b), 100)], int64(len(b)))
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, size int64) {
		if err := checkStart(b, size); err != nil && !errors.Is(err, ErrNotVideo) {
			t.Error(err)
		}
	})
}
