package player

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"cinearr/internal/desktop"
	"cinearr/internal/i18n"
	"cinearr/internal/player/mpvipc"
)

// The Cinearr player is a complete mpv with the uosc interface, installed by
// the Windows installer (x64) in the folder player\ beside cinearr.exe:
//
//	player\cinearr-player.exe   mpv, under a name of its own so that it is
//	                            never taken for a personal mpv
//	player\config\              its configuration (packaging/player/config)
//	                            with uosc and its fonts
//
// Everywhere else it does not exist, and is not offered.

// bundledName is the name of the engine, without ".exe".
const bundledName = "cinearr-player"

// bundledDir is the folder of the player; tests replace it.
var bundledDir = func() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	return filepath.Join(exeDir(), "player")
}

// bundled returns the engine of the Cinearr player, or "".
func bundled() string {
	dir := bundledDir()
	if dir == "" {
		return ""
	}
	exe := filepath.Join(dir, bundledName)
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if !isFile(exe) || !isFile(filepath.Join(dir, "config", "mpv.conf")) {
		return ""
	}
	return exe
}

//go:embed languages.json
var languagesJSON []byte

// LanguageName is the name of a language in the language of the interface, or
// "".
func LanguageName(code string) string { return languageNames(i18n.Current())[strings.ToLower(code)] }

// languageNames gives the names of the languages of the tracks, by their
// codes, in the language of the interface.
func languageNames(ui string) map[string]string {
	var list []struct {
		Codes []string          `json:"codes"`
		Names map[string]string `json:"names"`
	}
	_ = json.Unmarshal(languagesJSON, &list)
	out := map[string]string{}
	for _, l := range list {
		name := l.Names[ui]
		if name == "" {
			name = l.Names["en"]
		}
		for _, c := range l.Codes {
			out[c] = name
		}
	}
	return out
}

// allCodes adds to a list of languages their other codes ("fr" → "fr,fre,fra"):
// the tracks of the files use one or the other.
func allCodes(list string) string {
	var langs []struct {
		Codes []string `json:"codes"`
	}
	_ = json.Unmarshal(languagesJSON, &langs)
	var out []string
	add := func(c string) {
		if c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	for _, c := range strings.Split(list, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		add(c)
		for _, l := range langs {
			if slices.Contains(l.Codes, c) {
				for _, other := range l.Codes {
					add(other)
				}
			}
		}
	}
	return strings.Join(out, ",")
}

// labels are the texts of scripts/cinearr-ui.lua, translated.
func labels(ui string) map[string]any {
	decimal := ","
	if ui == "en" {
		decimal = "."
	}
	return map[string]any{
		"decimal": decimal, "languages": languageNames(ui),
		"audio": i18n.T("Audio"), "noaudio": i18n.T("No audio track"), "track": i18n.T("Track %d"),
		"subtitles": i18n.T("Subtitles"), "none": i18n.T("None"),
		"search": i18n.T("Search for other subtitles"), "searching": i18n.T("Searching subtitles…"), "nothing": i18n.T("No subtitles found"),
		"again": i18n.T("Search again"), "live": i18n.T("once the download is imported"), "gone": i18n.T("Cinearr does not answer."),
		"forced": i18n.T("forced"), "hi": i18n.T("HI"), "external": i18n.T("file"),
		"sync": i18n.T("Subtitle synchronization"), "s": i18n.T("s"),
		"earlier": i18n.T("earlier"), "later": i18n.T("later"), "zero": i18n.T("Reset to zero"), "default": i18n.T("Default"),
		"size": i18n.T("Size"), "larger": i18n.T("Larger"), "smaller": i18n.T("Smaller"),
		"position": i18n.T("Position"), "up": i18n.T("Higher"), "down": i18n.T("Lower"),
	}
}

// controls are the buttons under the picture, in the syntax of uosc
// (uosc.conf, "controls"), with their tooltips.
func controls() string {
	// a comma ends a control and a question mark begins its tooltip
	tip := func(s string) string { return "?" + strings.NewReplacer(",", " ", "?", "").Replace(s) }
	return strings.Join([]string{
		"cycle:pause:pause:no/yes=play_arrow" + tip(i18n.T("Play or pause")),
		"command:replay_10:seek -10 exact" + tip("−10 s"),
		"command:forward_10:seek 10 exact" + tip("+10 s"),
		"space",
		"cycle:volume_up:mute:no/yes=volume_off!" + tip(i18n.T("Mute")),
		"command:graphic_eq:script-binding cinearr_ui/audio" + tip(i18n.T("Audio")),
		"command:subtitles:script-binding cinearr_ui/subtitles" + tip(i18n.T("Subtitles")),
		"cycle:fullscreen:fullscreen:no/yes=fullscreen_exit!" + tip(i18n.T("Full screen")),
	}, ",")
}

// cinearrArgs is the command line of the Cinearr player, without the file.
// The extra options of the settings are left out: they belong to the player
// they were written for, and one that mpv does not know stops it.
func cinearrArgs(exe string, o Options) []string {
	ui := i18n.Current()
	o.AudioLang, o.SubLang = allCodes(o.AudioLang), allCodes(o.SubLang)
	texts, _ := json.Marshal(labels(ui))
	tracks, _ := json.Marshal(append([]Track{}, o.Tracks...))
	// the texts of uosc itself: "pt" for both kinds of Portuguese
	uosc, _, _ := strings.Cut(ui, "-")
	if uosc != "en" {
		uosc += ",en"
	}
	args := []string{"--config-dir=" + filepath.Join(filepath.Dir(exe), "config")}
	if o.IPC != "" {
		args = append(args, "--input-ipc-server="+o.IPC)
	}
	if o.DataDir != "" {
		// nothing is written in the installation folder
		cache := filepath.Join(o.DataDir, "player-cache")
		args = append(args, "--gpu-shader-cache-dir="+cache, "--icc-cache-dir="+cache)
	}
	args = append(args, mpvArgs(o)...)
	return append(args,
		// the delay belongs to a subtitle, not to the position in the film
		"--watch-later-options-remove=sub-delay",
		"--script-opts-append=cinearr_ui-tracks="+string(tracks),
		"--script-opts-append=cinearr_ui-search="+o.Search,
		"--script-opts-append=uosc-languages="+uosc,
		"--script-opts-append=uosc-controls="+controls(),
		"--script-opts-append=cinearr_ui-labels="+string(texts))
}

// ErrNotStarted is returned when the Cinearr player ended before it answered.
var ErrNotStarted = errors.New("the Cinearr player did not start") // translated by app.launch

// startLimit is how long the start of the player is waited for; a slower
// one (the first scan of an antivirus) is left to open.
var startLimit = 15 * time.Second

// playCinearr starts the Cinearr player and waits until it answers on its
// JSON interface, which proves that it runs.
func playCinearr(exe, file string, o Options) (*Playing, string, error) {
	o.IPC = mpvipc.RandomAddress()
	cmd := exec.Command(exe, Args(exe, file, o)...)
	cmd.Dir = filepath.Dir(file)
	desktop.HideConsole(cmd)
	if err := cmd.Start(); err != nil {
		return nil, "", errors.Join(ErrNotStarted, err)
	}
	running, ended := context.WithCancelCause(context.Background())
	go func() { ended(errors.Join(ErrNotStarted, cmd.Wait())) }()
	link := make(chan *mpvipc.Conn, 1)
	go func() {
		defer close(link)
		c, err := mpvipc.Dial(running, o.IPC)
		if runtime.GOOS != "windows" {
			_ = os.Remove(o.IPC) // nobody else connects to it
		}
		if err == nil {
			link <- c
		}
	}()
	p := &Playing{Pid: cmd.Process.Pid, Link: link}
	select {
	case c := <-link:
		version := ""
		if c != nil {
			ctx, cancel := context.WithTimeout(running, startLimit)
			defer cancel()
			_ = c.Get(ctx, "mpv-version", &version)
			answered := make(chan *mpvipc.Conn, 1)
			answered <- c
			close(answered)
			p.Link = answered
		}
		if version == "" {
			select {
			case <-running.Done():
				return nil, "", context.Cause(running)
			case <-time.After(time.Second):
			}
		}
		return p, version, nil
	case <-time.After(startLimit):
		return p, "", nil
	}
}
