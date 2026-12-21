package player

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateRefs = flag.Bool("update", false, "write the reference command lines again")

// Non-regression: the command lines of VLC, MPC-HC, a personal mpv and
// another player, recorded before the Cinearr player was added
// (testdata/commands.txt). go test -run TestCommandReferences -update writes
// them again, only for a change that is meant.
func TestCommandReferences(t *testing.T) {
	data := t.TempDir()
	subs := []string{"/m/Film.fr.srt", "/m/Film.en.srt"}
	full := Options{Title: "Film (2010)", Subtitles: subs, Fullscreen: true, AudioLang: "fre,fr", SubLang: "fr,en", Resume: true, DataDir: data, ExtraArgs: "--one --two=2"}
	file, none, track := full, full, full
	file.ChooseSubtitle, file.Subtitle = true, subs[1]
	none.ChooseSubtitle = true
	track.ChooseSubtitle, track.Track = true, 2
	var b strings.Builder
	for _, exe := range []string{"/usr/bin/vlc", `C:\MPC-HC\mpc-hc64.exe`, "/usr/bin/mpv", `C:\Program Files\mpv\mpv.exe`, "/var/lib/flatpak/exports/bin/io.mpv.Mpv", "/opt/other/player"} {
		for _, o := range []struct {
			name string
			o    Options
		}{{"bare", Options{Title: "Film"}}, {"full", full}, {"subtitle file", file}, {"no subtitle", none}, {"track inside", track}} {
			fmt.Fprintf(&b, "%s, %s\n", exe, o.name)
			for _, a := range Args(exe, "/m/Film.mkv", o.o) {
				a = strings.ReplaceAll(a, data, "<data>")
				if strings.Contains(a, "<data>") {
					a = filepath.ToSlash(a)
				}
				fmt.Fprintf(&b, "  %s\n", a)
			}
		}
	}
	p := filepath.Join("testdata", "commands.txt")
	if *updateRefs {
		_ = os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != b.String() {
		t.Errorf("command lines changed:\n%s", b.String())
	}
}
