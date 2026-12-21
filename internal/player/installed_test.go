package player

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/player/mpvipc"
)

// TestInstalledPlayer starts the player really installed
// (CINEARR_TEST_PLAYER, set by tools/release/test-setup.ps1) with the
// command line of Cinearr, and works its menus as a click would.
func TestInstalledPlayer(t *testing.T) {
	exe := os.Getenv("CINEARR_TEST_PLAYER")
	if exe == "" {
		t.Skip("CINEARR_TEST_PLAYER not set")
	}
	i18n.SetLanguage("fr")
	defer i18n.SetLanguage("en")
	dir := filepath.Join(t.TempDir(), "Vidéos d’été")
	_ = os.MkdirAll(dir, 0o755)
	srt := filepath.Join(dir, "Film.fr.srt")
	_ = os.WriteFile(srt, []byte("1\n00:00:00,100 --> 00:01:00,000\nLe sous-titre de test, en français\n"), 0o644)
	o := Options{Title: "Film d’essai (2010)", AudioLang: "fre,fr", SubLang: "fr,en", Resume: true, DataDir: filepath.Join(dir, "données"),
		Subtitles: []string{srt}, ChooseSubtitle: true, Subtitle: srt, IPC: mpvipc.RandomAddress()}
	// a picture made by mpv itself: no video file is needed
	cmd := exec.Command(exe, Args(exe, "av://lavfi:gradients=size=1280x720:rate=25:c0=0x203040:c1=0x806040:speed=0.01", o)...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, err := mpvipc.Dial(ctx, o.IPC)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	until := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 200; i++ {
			if ok() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", what)
	}
	number := func(name string) float64 {
		v := -99.0
		_ = c.Get(ctx, name, &v)
		return v
	}
	text := func(name string) string {
		v := ""
		_ = c.Get(ctx, name, &v)
		return v
	}
	menu := func() string { return text("user-data/uosc/menu/type") }
	send := func(args ...any) {
		t.Helper()
		if _, err := c.Command(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	shot := func(name string) {
		if d := os.Getenv("CINEARR_TEST_SHOTS"); d != "" {
			time.Sleep(700 * time.Millisecond)
			_, err := c.Command(ctx, "screenshot-to-file", filepath.Join(d, name+".png"), "window")
			t.Logf("%s: %v", name, err)
		}
	}
	until("playing", func() bool { return number("time-pos") > 0.5 })
	t.Log(text("mpv-version"), text("current-vo"), text("osd-dimensions"))
	if text("sid") != "1" && number("sid") != 1 {
		t.Errorf("subtitle not selected: %v", number("sid"))
	}
	send("script-message-to", "uosc", "set-min-visibility", "1")
	shot("1-controls")
	send("script-message-to", "uosc", "set-min-visibility", "0")
	send("script-binding", "cinearr_ui/subtitles")
	until("subtitle menu", func() bool { return menu() == "cinearr-subtitles" })
	shot("2-subtitles")
	event := func(value string) {
		send("script-message-to", "cinearr_ui", "menu-event", `{"type":"activate","value":"`+value+`"}`)
	}
	near := func(name string, want float64) func() bool {
		return func() bool { d := number(name) - want; return d < 0.0001 && d > -0.0001 }
	}
	for i := 0; i < 3; i++ {
		event("delay 0.1")
	}
	until("+0.3 s", near("sub-delay", 0.3))
	event("delay -1")
	until("-0.7 s", near("sub-delay", -0.7))
	event("delay reset")
	until("reset", near("sub-delay", 0))
	event("size 0.1")
	until("size", near("sub-scale", 1.1))
	event("position -5")
	until("position", near("sub-pos", 95))
	event("track no")
	until("no subtitle", func() bool { var on any; return c.Get(ctx, "sid", &on) == nil && on == false })
	if menu() != "cinearr-subtitles" {
		t.Error("the menu closed")
	}
	var paused bool
	if c.Get(ctx, "pause", &paused) != nil || paused {
		t.Error("the film stopped")
	}
	send("script-binding", "cinearr_ui/audio")
	until("audio menu", func() bool { return menu() == "cinearr-audio" })
	shot("3-audio")
	// the shortcuts of mpv are kept: "z" advances the subtitles, space pauses
	send("script-message-to", "uosc", "close-menu", "cinearr-audio")
	send("keypress", "z")
	until("z", near("sub-delay", -0.1))
	send("keypress", "SPACE")
	until("space", func() bool { return c.Get(ctx, "pause", &paused) == nil && paused })
	if runtime.GOOS == "windows" {
		// nothing in the installation folder, the cache in the data folder
		if m, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "config", "cache*")); len(m) > 0 {
			t.Errorf("written in the installation folder: %v", m)
		}
	}
	send("quit")
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Error("did not quit")
	}
}
