package quality

import (
	"strings"
	"testing"
)

// TestExtension: the extension is that of the name on the disk.
func TestExtension(t *testing.T) {
	for name, want := range map[string]string{
		"Film.mkv":                   ".mkv",
		"Film.MKV":                   ".mkv",
		"Release/Subs/fr.SRT":        ".srt",
		"setup.exe.":                 ".exe",
		"setup.exe . .":              ".exe",
		"setup.EXE ":                 ".exe",
		"setup.exe\u200e":            ".exe",
		"setup.ex\u202ee":            ".exe",
		"setup.exe\x00\x1f":          ".exe",
		"setup.ex\\e":                ".exe",
		"setup.exe:":                 ".exe",
		"Film.2020":                  ".2020",
		"README":                     "",
		".mkv":                       ".mkv",
		"":                           "",
		"Film (www.site.example).é1": ".é1",
	} {
		if got := Extension(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestFileRisk(t *testing.T) {
	rejected := []string{".iso", ".exe"}
	for _, c := range []struct{ risk, names string }{
		{"dangerous", "x.lnk x.scr x.vbs x.js x.msi x.msix x.appx x.vbe x.wsc x.chm x.msc x.jnlp x.pkg x.command x.appimage x.deb x.desktop x.apk x.py x.docm x.settingcontent-ms x.PS1. film.mkv.scr"},
		{"executable", "x.exe x.bat x.cmd x.sh film.mkv.EXE"},
		{"rejected", "x.iso x.ISO"},
		{"archive", "x.zip x.rar x.r00 x.r57 x.s03 x.z01 x.7z x.7z.001 x.tar.xz x.zst x.cab x.ace x.lz4 x.tgz"},
		{"", "x.mkv x.srt x.url x.html x.jpg x.txt x.nfo x.m3u x.img x.xyz x.inf x.crt x.264 x.265 x.101 README Downloaded.from.site.pl"},
	} {
		for _, n := range strings.Fields(c.names) {
			if risk, name := FileRisk("Release/"+n, rejected); risk != c.risk || name != n {
				t.Errorf("%s: %q %q, want %q", n, risk, name, c.risk)
			}
		}
	}
	// a program of macOS is a folder
	for _, p := range []string{"Release/Setup.app/Contents/MacOS/Setup", "Setup.PKG/Contents/x.txt"} {
		if risk, name := FileRisk(p, nil); risk != "dangerous" || !strings.HasPrefix(name, "Setup.") {
			t.Errorf("%s: %q %q", p, risk, name)
		}
	}
	if risk, _ := FileRisk("/downloads.app.d/Release/film.mkv", nil); risk != "" {
		t.Errorf("an ordinary folder: %q", risk)
	}
}

// TestDownloadVideos: every video taken from a download is one of those the
// library knows, which knows more.
func TestDownloadVideos(t *testing.T) {
	for ext := range downloadVideos {
		if !IsMediaExtension(ext) || !IsDownloadVideo("Film"+strings.ToUpper(ext)) {
			t.Errorf("%s would not be seen in the library", ext)
		}
		if risk, _ := FileRisk("Film"+ext, nil); risk != "" {
			t.Errorf("%s is refused: %s", ext, risk)
		}
	}
	for _, name := range []string{"Film.iso", "Film.img", "Film.m3u", "Film.strm", "Film.asx", "Film.wpl", "VIDEO_TS.IFO", "Film.bin", "Film.srt", "Film", "._Film.mkv"} {
		if IsDownloadVideo(name) {
			t.Errorf("%s taken for a video", name)
		}
	}
	for ext := range mediaExtensions { // the lists have nothing in common
		if risk, _ := FileRisk("Film"+ext, nil); risk != "" {
			t.Errorf("%s of a library is a risk: %s", ext, risk)
		}
	}
}

func TestRARVolume(t *testing.T) {
	for name, want := range map[string]string{
		"film.rar": "first", "Film.2020.RAR": "first", "film.part1.rar": "first", "film.part01.rar": "first", "film.PART001.rar. ": "first",
		"film.part2.rar": "next", "film.part10.rar": "next", "film.r00": "next", "film.R99": "next", "film.s00": "next",
		"film.part1.exe": "", "film.zip": "", "film.z01": "", "film.001": "", "film.mkv": "", "film.r0": "", "rar": "",
	} {
		volume, first := RARVolume(name)
		if volume != (want != "") || first != (want == "first") {
			t.Errorf("%s: volume %v, first %v", name, volume, first)
		}
	}
}

func TestIsSample(t *testing.T) {
	for p, want := range map[string]bool{
		"Release/film-sample.mkv": true, "Release/Sample/film.mkv": true, "sample/film.mkv": true, "SAMPLE.mkv": true,
		"Release/film.mkv": false, "Release.Sampled/film.mkv": false, "Release/Samples of life/film.mkv": false,
	} {
		if IsSample(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}
