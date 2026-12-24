package player

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The engine is the mpv found in PATH: missing, too old, recent, from a
// snap, or replaced while Cinearr runs.
func TestSystemMPV(t *testing.T) {
	old := osRelease
	osRelease = func() string { return "ubuntu debian" }
	t.Cleanup(func() { osRelease = old; systemMPV.key = "" })
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	mpv := filepath.Join(dir, "mpv")
	at := time.Now()
	put := func(script string) {
		t.Helper()
		if err := os.WriteFile(mpv, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Second)
		_ = os.Chtimes(mpv, at, at)
	}
	p := mpvProblem()
	if p == nil || !strings.Contains(p.why, "not installed") || p.command != "sudo apt install mpv" {
		t.Fatalf("no mpv: %+v", p)
	}
	for _, c := range []struct {
		version, why string
	}{
		{"mpv 0.32.0 Copyright © 2000-2020 mpv/MPlayer/mplayer2 projects", "version 0.32 is installed"},
		{"mpv 0.36.0 Copyright", "version 0.36 is installed"},
		{"mpv 0.37.0 Copyright", ""},
		{"mpv v0.40.0 Copyright © 2000-2025 mpv/MPlayer/mplayer2 projects", ""},
		{"mpv v0.41.0-512-gdeadbeef Copyright", ""},
		{"mpv 1.0.0 Copyright", ""},
		{"mpv git-2026-12-10-afd3864 Copyright", ""},
	} {
		put("echo '" + c.version + "'")
		p := mpvProblem()
		if (p == nil) != (c.why == "") || p != nil && !strings.Contains(p.why, c.why) {
			t.Errorf("%s: %+v", c.version, p)
		}
	}
	put("exit 127") // a library is missing
	if p := mpvProblem(); p == nil || !strings.Contains(p.why, "does not start") {
		t.Errorf("broken: %+v", p)
	}
	// asked once for each file
	calls := filepath.Join(dir, "calls")
	put("echo x >> " + calls + "; echo 'mpv 0.40.0'")
	for range 5 {
		if p := mpvProblem(); p != nil {
			t.Fatalf("%+v", p)
		}
	}
	if b, _ := os.ReadFile(calls); string(b) != "x\n" {
		t.Errorf("asked %d times", len(b)/2)
	}
	_ = os.Remove(mpv)
	put2 := filepath.Join(t.TempDir(), "snap")
	_ = os.WriteFile(put2, []byte("#!/bin/sh\necho 'mpv 0.40.0'\n"), 0o755)
	_ = os.Symlink(put2, mpv)
	if p := mpvProblem(); p == nil || !strings.Contains(p.why, "snap") {
		t.Errorf("snap: %+v", p)
	}
}

func TestInstallCommand(t *testing.T) {
	for names, want := range map[string]string{
		"debian": "sudo apt install mpv", "linuxmint ubuntu debian": "sudo apt install mpv", "fedora": "sudo dnf install mpv",
		"endeavouros arch": "sudo pacman -S mpv", "opensuse-tumbleweed opensuse suse": "sudo zypper install mpv", "nixos": "", "": "",
	} {
		if got := installCommand(names); got != want {
			t.Errorf("%q: %q", names, got)
		}
	}
}
