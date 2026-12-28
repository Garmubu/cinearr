package player

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/i18n"
)

// TestMain also plays the part of the engine: the test program started again
// as cinearr-player ends at once, or answers like mpv for a while.
func TestMain(m *testing.M) {
	switch os.Getenv("CINEARR_FAKE_PLAYER") {
	case "broken":
		os.Exit(3)
	case "mpv":
		fakeEngine()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeEngine() {
	for _, a := range os.Args {
		if addr, ok := strings.CutPrefix(a, "--input-ipc-server="); ok {
			l, err := net.Listen("unix", addr)
			if err != nil {
				return
			}
			c, err := l.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(c)
			for {
				line, err := r.ReadBytes('\n')
				if err != nil {
					return
				}
				var q struct {
					ID      int64    `json:"request_id"`
					Command []string `json:"command"`
				}
				_ = json.Unmarshal(line, &q)
				data := "mpv fake"
				if slices.Contains(q.Command, "working-directory") {
					data, _ = os.Getwd()
				}
				b, _ := json.Marshal(map[string]any{"request_id": q.ID, "error": "success", "data": data})
				_, _ = c.Write(append(b, '\n'))
			}
		}
	}
}

func noProblem() *problem { return nil }

// bundle makes a player folder whose engine is this test program.
func bundle(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "config", "mpv.conf"), nil, 0o644)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, bundledName)
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(exe, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	out.Close()
	file, problem := bundledFile, engineProblem
	bundledFile, engineProblem = func() string { return exe }, noProblem
	t.Cleanup(func() { bundledFile, engineProblem = file, problem })
	return exe
}

// Installed with Cinearr, the player is the automatic choice; a player
// chosen by the user is kept; elsewhere it is not offered.
func TestCinearrPlayerChoice(t *testing.T) {
	data := t.TempDir()
	if len(Players()) > 0 && Players()[0].ID == Cinearr {
		t.Fatal("offered without its files")
	}
	exe := bundle(t)
	if p := Players(); p[0].ID != Cinearr {
		t.Fatalf("%+v", p)
	}
	if got, err := Find("", "", data); err != nil || got != exe {
		t.Fatal(got, err)
	}
	own := filepath.Join(data, "my-player")
	_ = os.WriteFile(own, nil, 0o755)
	if got, _ := Find("", own, data); got != own {
		t.Fatal("own player lost:", got)
	}
	vlc := filepath.Join(InstallDir(data), "vlc", "vlc.exe")
	if runtime.GOOS == "windows" {
		_ = os.MkdirAll(filepath.Dir(vlc), 0o755)
		_ = os.WriteFile(vlc, nil, 0o755)
		if got, _ := Find(VLC, "", data); got != vlc {
			t.Fatal("VLC lost:", got)
		}
	}
	if Family(exe) != Cinearr || Family(`C:\Cinearr\player\cinearr-player.exe`) != Cinearr {
		t.Fatal(Family(exe))
	}
	// it is never taken for a personal mpv
	if got := Detect(MPV, data); got == exe {
		t.Fatal("taken for mpv")
	}
	// an installation made before the player came to macOS and Linux keeps
	// its automatic choice, until the user chooses it
	kind := Automatic("", "", false)
	if (kind == Installed) != (runtime.GOOS != "windows") || Automatic("", "", true) != "" || Automatic(VLC, "", false) != VLC || Automatic("", own, false) != "" {
		t.Error("automatic choice of an older installation:", kind)
	}
	if got, _ := Find(Installed, "", data); got == exe {
		t.Error("the player of an older installation changed")
	}
	// a system that cannot run it
	engineProblem = func() *problem { return &problem{"too old", "update it"} }
	if why, command := BundledProblem(); bundled() != "" || why != "too old" || command != "update it" {
		t.Error("offered on a system that cannot run it", why, command)
	}
	engineProblem = noProblem
	if why, _ := BundledProblem(); why != "" {
		t.Error(why)
	}
	_ = os.Remove(filepath.Join(filepath.Dir(exe), "config", "mpv.conf"))
	if bundled() != "" {
		t.Fatal("offered without its configuration")
	}
}

// The configuration is found in each kind of installation.
func TestBundledConfig(t *testing.T) {
	for exe, want := range map[string]string{
		"/opt/cinearr/player/cinearr-player": "/opt/cinearr/player/config",
		"/Applications/Cinearr.app/Contents/Helpers/Cinearr Player.app/Contents/MacOS/cinearr-player": "/Applications/Cinearr.app/Contents/Helpers/Cinearr Player.app/Contents/Resources/config",
	} {
		if got := filepath.ToSlash(bundledConfig(filepath.FromSlash(exe))); got != want {
			t.Errorf("%s: %s", exe, got)
		}
	}
}

func TestCinearrArgs(t *testing.T) {
	i18n.SetLanguage("fr")
	defer i18n.SetLanguage("en")
	exe := filepath.Join("app", "player", "cinearr-player.exe")
	args := Args(exe, "/m/Film.mkv", Options{Title: "Film (2010)", AudioLang: "eng,en", SubLang: "fr", DataDir: t.TempDir(),
		IPC: "pipe", ExtraArgs: "--qt-minimal-view", Subtitles: []string{"/m/Film.fr.srt"}, ChooseSubtitle: true, Subtitle: "/m/Film.fr.srt"})
	for _, want := range []string{"--config-dir=" + filepath.Join("app", "player", "config"), "--input-ipc-server=pipe", "--title=Film (2010)",
		"--alang=eng,en", "--hwdec=auto-safe", "--sub-file=/m/Film.fr.srt", "--script-opts-append=cinearr-sub=/m/Film.fr.srt",
		"--script-opts-append=uosc-languages=fr,en", "--access-references=no", "--ytdl=no", "--screenshot-directory=" + filepath.FromSlash("/m")} {
		if !slices.Contains(args, want) {
			t.Errorf("%q lack %q", args, want)
		}
	}
	for _, resume := range []bool{true, false} {
		a := Args(exe, "/m/Film.mkv", Options{Resume: resume, DataDir: "data"})
		if !slices.Contains(a, "--watch-later-dir="+filepath.Join("data", "watch_later")) || slices.Contains(a, "--no-resume-playback") == resume {
			t.Errorf("resume %v: %q", resume, a)
		}
	}
	if args[len(args)-2] != "--" || args[len(args)-1] != "/m/Film.mkv" {
		t.Errorf("file not last: %q", args)
	}
	for _, a := range args {
		if strings.Contains(a, "qt-minimal-view") {
			t.Error("extra options of another player given")
		}
		if b, ok := strings.CutPrefix(a, "--script-opts-append=cinearr_ui-labels="); ok {
			var l struct {
				Decimal, Sync string
				Languages     map[string]string
			}
			if err := json.Unmarshal([]byte(b), &l); err != nil || l.Decimal != "," || l.Sync != "Synchronisation des sous-titres" ||
				l.Languages["fre"] != "Français" || l.Languages["ja"] != "Japonais" {
				t.Errorf("labels %+v %v", l, err)
			}
		}
	}
	if got := allCodes("fr, en"); got != "fr,fre,fra,en,eng" {
		t.Error(got)
	}
}

// Every control has its parts in every language: a translation with the
// separators of uosc would break the bar.
func TestControls(t *testing.T) {
	defer i18n.SetLanguage("en")
	for _, l := range i18n.Languages {
		i18n.SetLanguage(l.Code)
		c := strings.Split(controls(), ",")
		if len(c) != 8 {
			t.Fatalf("%s: %d controls: %q", l.Code, len(c), c)
		}
		for _, x := range c {
			if x != "space" && strings.Count(x, "?") != 1 {
				t.Errorf("%s: %q", l.Code, x)
			}
		}
	}
}

func TestCinearrPlayerStart(t *testing.T) {
	exe := bundle(t)
	file := filepath.Join(t.TempDir(), "Film.mkv")
	_ = os.WriteFile(file, nil, 0o644)
	t.Setenv("CINEARR_FAKE_PLAYER", "broken")
	start := time.Now()
	if _, err := Play(exe, file, Options{Title: "Film"}); !errors.Is(err, ErrNotStarted) {
		t.Fatalf("broken player: %v", err)
	}
	if time.Since(start) > startLimit/2 {
		t.Fatal("its end was not seen")
	}
	if runtime.GOOS == "windows" {
		return // the fake engine listens on a Unix socket; TestLive covers the pipe
	}
	t.Setenv("CINEARR_FAKE_PLAYER", "mpv")
	// it starts from a folder that holds nothing downloaded
	data := t.TempDir()
	for folder, o := range map[string]Options{data: {Title: "Film", DataDir: data}, filepath.Dir(exe): {Title: "Film"}} {
		p, version, err := playCinearr(exe, file, o)
		if err != nil || version != "mpv fake" || p.Pid == 0 {
			t.Fatal(version, err)
		}
		link := <-p.Link
		if link == nil {
			t.Fatal("no link")
		}
		got := ""
		if err := link.Get(context.Background(), "working-directory", &got); err != nil {
			t.Fatal(err)
		}
		if a, _ := os.Stat(got); a == nil || !os.SameFile(a, stat(t, folder)) {
			t.Errorf("started from %s, not %s", got, folder)
		}
		link.Close()
	}
}

func stat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st
}
