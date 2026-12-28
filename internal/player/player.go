// Package player finds and launches the native video player chosen by the
// user: the Cinearr player (see cinearr.go), VLC, MPC-HC
// (Windows) or mpv. Playback does not go through the web
// interface: these players decode every modern codec (HEVC, AV1, VP9,
// HDR10, Dolby Vision, TrueHD/Atmos) with hardware acceleration, which a
// browser cannot do without transcoding. When none is installed, Cinearr
// can download VLC or MPC-HC into its data folder (see install.go).
package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"cinearr/internal/desktop"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/player/mpvipc"
)

// Kinds of player.
const (
	Cinearr = "cinearr"
	VLC     = "vlc"
	MPCHC   = "mpc-hc"
	MPV     = "mpv"
	Custom  = "custom"
)

// Info describes a player for the interface.
type Info struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Desc string `json:"desc"`
}

var all = []Info{
	{ID: Cinearr, Name: "Cinearr player", Desc: "Installed with Cinearr. Audio tracks, subtitles and their synchronization with the mouse. Plays every format, with the mpv engine."},
	{ID: VLC, Name: "VLC", Desc: "Full interface: volume bar, choice of audio tracks and subtitles with the mouse. Plays every format."},
	{ID: MPCHC, Name: "MPC-HC", Desc: "Light and fast, classic Windows interface with a volume bar. Plays every format (built-in LAV filters)."},
	{ID: MPV, Name: "mpv", Desc: "Minimalist, driven mostly by the keyboard (volume: mouse wheel or keys 9 and 0). Excellent HDR rendering."},
}

// Players lists the players available on this system, in order of
// preference for the automatic choice.
func Players() []Info {
	var out []Info
	for _, p := range all {
		if p.ID == MPCHC && runtime.GOOS != "windows" || p.ID == Cinearr && bundled() == "" {
			continue
		}
		if p.ID == Cinearr {
			p.Name = i18n.T(p.Name)
		}
		out = append(out, p)
	}
	return out
}

// Name returns the display name of a player kind.
func Name(id string) string {
	for _, p := range all {
		if p.ID == id {
			return i18n.T(p.Name)
		}
	}
	return i18n.T("the player")
}

// Options for one playback.
type Options struct {
	Title     string
	Subtitles []string
	// ChooseSubtitle is set when the user chose the subtitle before the
	// launch: only Subtitle is given (none when it is empty) and the player
	// does not pick another file of the folder by itself. It applies to VLC,
	// mpv and MPC-HC; another player gets the film only.
	ChooseSubtitle bool
	Subtitle       string
	// Track is a subtitle track inside the video chosen before the launch
	// (from 1, among the subtitle tracks of the file; 0 when none is). It
	// applies to VLC and mpv; MPC-HC keeps its own choice.
	Track      int
	Fullscreen bool
	AudioLang  string
	SubLang    string
	Resume     bool
	DataDir    string
	ExtraArgs  string
	// Cinearr player only: the address of its JSON interface, what Cinearr
	// knows of the subtitles, and whether others can be searched ("yes",
	// "live" for a file being downloaded, "" to leave the search out).
	IPC    string
	Tracks []Track
	Search string
}

// Track is a subtitle as the Cinearr player and Cinearr name it to each
// other: a file, or a track inside the video.
type Track struct {
	ID     string  `json:"id"`
	Path   string  `json:"path,omitempty"`
	Number int     `json:"number,omitempty"` // among the subtitle tracks of the video, from 1
	Delay  float64 `json:"delay,omitempty"`  // seconds
}

// Playing is a playback just started.
type Playing struct {
	Pid int
	// Link gives the connection to the Cinearr player, then is closed; it
	// is closed without one when the player ends first. nil for the others.
	Link <-chan *mpvipc.Conn
}

// InstallDir is where Cinearr installs players.
func InstallDir(dataDir string) string { return filepath.Join(dataDir, "players") }

func exeDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return ""
}

// programDirs returns the Windows program folders.
func programDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	for _, env := range []string{"ProgramW6432", "ProgramFiles", "ProgramFiles(x86)"} {
		if d := os.Getenv(env); d != "" && !seen[strings.ToLower(d)] {
			seen[strings.ToLower(d)] = true
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		dirs = []string{`C:\Program Files`, `C:\Program Files (x86)`}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		dirs = append(dirs, filepath.Join(local, "Programs"))
	}
	return dirs
}

// candidates lists the usual locations of a player.
func candidates(id, dataDir string) []string {
	home, _ := os.UserHomeDir()
	own := InstallDir(dataDir)
	var c []string
	switch runtime.GOOS {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		switch id {
		case VLC:
			c = append(c, filepath.Join(own, "vlc", "vlc.exe"), filepath.Join(exeDir(), "vlc", "vlc.exe"))
			for _, d := range programDirs() {
				c = append(c, filepath.Join(d, "VideoLAN", "VLC", "vlc.exe"))
			}
			c = append(c, filepath.Join(home, "scoop", "apps", "vlc", "current", "vlc.exe"))
		case MPCHC:
			c = append(c, filepath.Join(own, "mpc-hc", "mpc-hc64.exe"), filepath.Join(own, "mpc-hc", "mpc-hc.exe"))
			for _, d := range programDirs() {
				c = append(c, filepath.Join(d, "MPC-HC", "mpc-hc64.exe"), filepath.Join(d, "MPC-HC", "mpc-hc.exe"),
					filepath.Join(d, "K-Lite Codec Pack", "MPC-HC64", "mpc-hc64.exe"), filepath.Join(d, "K-Lite Codec Pack", "MPC-HC", "mpc-hc.exe"),
					filepath.Join(d, "MPC-BE x64", "mpc-be64.exe"), filepath.Join(d, "MPC-BE", "mpc-be64.exe"), filepath.Join(d, "MPC-BE", "mpc-be.exe"))
			}
			c = append(c, filepath.Join(home, "scoop", "apps", "mpc-hc-fork", "current", "mpc-hc64.exe"))
		case MPV:
			c = append(c, filepath.Join(own, "mpv", "mpv.exe"), filepath.Join(exeDir(), "mpv.exe"), filepath.Join(exeDir(), "mpv", "mpv.exe"))
			for _, d := range programDirs() {
				c = append(c, filepath.Join(d, "mpv", "mpv.exe"))
			}
			c = append(c, filepath.Join(home, "scoop", "apps", "mpv", "current", "mpv.exe"),
				`C:\ProgramData\chocolatey\bin\mpv.exe`, filepath.Join(local, "Microsoft", "WinGet", "Links", "mpv.exe"))
		}
	case "darwin":
		switch id {
		case VLC:
			c = append(c, filepath.Join(own, "VLC.app", "Contents", "MacOS", "VLC"), "/Applications/VLC.app/Contents/MacOS/VLC",
				filepath.Join(home, "Applications", "VLC.app", "Contents", "MacOS", "VLC"))
		case MPV:
			c = append(c, filepath.Join(exeDir(), "mpv"), "/Applications/mpv.app/Contents/MacOS/mpv",
				filepath.Join(home, "Applications", "mpv.app", "Contents", "MacOS", "mpv"), "/opt/homebrew/bin/mpv", "/usr/local/bin/mpv")
		}
	default:
		switch id {
		case VLC:
			c = append(c, "/usr/bin/vlc", "/usr/local/bin/vlc", "/snap/bin/vlc", "/var/lib/flatpak/exports/bin/org.videolan.VLC",
				filepath.Join(home, ".local", "share", "flatpak", "exports", "bin", "org.videolan.VLC"))
		case MPV:
			c = append(c, filepath.Join(exeDir(), "mpv"), "/usr/bin/mpv", "/usr/local/bin/mpv", "/snap/bin/mpv",
				"/var/lib/flatpak/exports/bin/io.mpv.Mpv", filepath.Join(home, ".local", "share", "flatpak", "exports", "bin", "io.mpv.Mpv"))
		}
	}
	return c
}

// exeNames are the executable names looked up in PATH and, on Windows,
// in the sub-folders of the program folders (installers that use their
// own folder name, e.g. some winget packages).
func exeNames(id string) []string {
	win := runtime.GOOS == "windows"
	switch id {
	case VLC:
		if win {
			return []string{"vlc.exe"}
		}
		return []string{"vlc"}
	case MPCHC:
		return []string{"mpc-hc64.exe", "mpc-hc.exe", "mpc-be64.exe"}
	case MPV:
		if win {
			return []string{"mpv.exe"}
		}
		return []string{"mpv"}
	}
	return nil
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// OwnPath returns path if it is a player chosen by the user, or "" if it
// is one of the players of the list found on the computer or installed by
// Cinearr while such a player is selected: the field of "Other player" is
// only ever filled in by the user. A path chosen with "Other player"
// itself (kind custom or empty) is always kept.
func OwnPath(kind, path, dataDir string) string {
	if path == "" || kind == "" || kind == Custom {
		return path
	}
	clean := filepath.Clean(path)
	if rel, err := filepath.Rel(InstallDir(dataDir), clean); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	for _, p := range Players() {
		if d := Detect(p.ID, dataDir); d != "" && samePath(d, clean) {
			return ""
		}
	}
	return path
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Detect returns the path of an installed player, or "".
func Detect(id, dataDir string) string {
	if id == Cinearr {
		return bundled()
	}
	for _, p := range candidates(id, dataDir) {
		if p != "" && isFile(p) {
			return p
		}
	}
	for _, n := range exeNames(id) {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	if runtime.GOOS == "windows" {
		for _, d := range programDirs() {
			for _, n := range exeNames(id) {
				for _, pattern := range []string{filepath.Join(d, "*", n), filepath.Join(d, "*", "*", n)} {
					if m, _ := filepath.Glob(pattern); len(m) > 0 {
						return m[0]
					}
				}
			}
		}
	}
	return ""
}

// Installed is the automatic choice without the Cinearr player: that of the
// installations made before it came to macOS and Linux, which keep their
// player.
const Installed = "installed"

// Automatic is the kind of an automatic choice. bundled tells that the user
// has the Cinearr player since the installation, or chose it.
func Automatic(kind, path string, bundled bool) string {
	if kind == "" && path == "" && !bundled && runtime.GOOS != "windows" {
		return Installed
	}
	return kind
}

// Find returns the executable to use for the settings.
func Find(kind, path, dataDir string) (string, error) {
	if kind == Custom || (kind == "" && path != "") {
		if path == "" {
			return "", i18n.New("no player given: choose its file in Settings › Player")
		}
		if isFile(path) {
			return path, nil
		}
		return "", i18n.Errorf("the configured player cannot be found: %s", path)
	}
	if kind != "" && kind != Installed {
		if p := Detect(kind, dataDir); p != "" {
			return p, nil
		}
		return "", i18n.Errorf("%s is not installed: install it from Settings › Player or choose another player", Name(kind))
	}
	for _, p := range Players() {
		if p.ID == Cinearr && kind == Installed {
			continue
		}
		if exe := Detect(p.ID, dataDir); exe != "" {
			return exe, nil
		}
	}
	return "", i18n.New("no video player found: install VLC from Settings › Player")
}

// Family tells which command line an executable understands.
func Family(exe string) string {
	b := strings.ToLower(exe)
	if i := strings.LastIndexAny(b, `/\`); i >= 0 {
		b = b[i+1:]
	}
	switch {
	case strings.HasPrefix(b, bundledName):
		return Cinearr
	case strings.HasPrefix(b, "mpv") || strings.HasPrefix(b, "io.mpv"):
		return MPV
	case strings.Contains(b, "vlc"):
		return VLC
	case strings.HasPrefix(b, "mpc-hc") || strings.HasPrefix(b, "mpc-be"):
		return MPCHC
	}
	return Custom
}

// mpvArgs are the options of mpv, whether a personal one or the engine of
// the Cinearr player.
func mpvArgs(o Options) []string {
	args := []string{"--force-window=immediate", "--hwdec=auto-safe", "--keep-open=no", "--sub-auto=fuzzy", "--title=" + o.Title}
	if o.SubLang != "" && !o.ChooseSubtitle {
		args = append(args, "--slang="+o.SubLang)
	}
	if o.AudioLang != "" {
		args = append(args, "--alang="+o.AudioLang)
	}
	if o.Fullscreen {
		args = append(args, "--fs")
	}
	if o.Resume && o.DataDir != "" {
		wl := filepath.Join(o.DataDir, "watch_later")
		_ = os.MkdirAll(wl, 0o755)
		args = append(args, "--save-position-on-quit", "--watch-later-dir="+wl)
	}
	// every subtitle stays available in the player; the one chosen in
	// Cinearr (or none) is selected at the start by a small script, by
	// its file name: its track number depends on the subtitles inside
	// the video, which Cinearr does not know
	for _, s := range o.Subtitles {
		args = append(args, "--sub-file="+s)
	}
	if o.ChooseSubtitle {
		if o.Subtitle == "" && o.Track == 0 {
			args = append(args, "--sid=no")
		}
		if script := mpvScript(o.DataDir); script != "" {
			args = append(args, "--script="+script)
			switch {
			case o.Track > 0:
				args = append(args, "--script-opts-append=cinearr-track="+strconv.Itoa(o.Track))
			case o.Subtitle == "":
				args = append(args, "--script-opts-append=cinearr-nosub=yes")
			default:
				args = append(args, "--script-opts-append=cinearr-sub="+o.Subtitle)
			}
		}
	}
	return args
}

// Args builds the command line for a player.
func Args(exe, file string, o Options) []string {
	var args []string
	switch Family(exe) {
	case Cinearr:
		return append(cinearrArgs(exe, file, o), "--", file)
	case MPV:
		args = mpvArgs(o)
		args = append(args, strings.Fields(o.ExtraArgs)...)
		return append(args, "--", file)
	case VLC:
		args = append(args, "--no-one-instance", "--play-and-exit", "--meta-title="+o.Title)
		if o.SubLang != "" && !o.ChooseSubtitle {
			args = append(args, "--sub-language="+o.SubLang)
		}
		if o.AudioLang != "" {
			args = append(args, "--audio-language="+o.AudioLang)
		}
		if o.Fullscreen {
			args = append(args, "--fullscreen")
		}
		if o.Resume {
			args = append(args, "--qt-continue=2") // resume without asking
		} else {
			args = append(args, "--qt-continue=0")
		}
		// VLC loads the other subtitles of the folder by itself: they stay
		// in its Subtitle menu; --sub-file is the one shown at the start
		switch {
		case o.ChooseSubtitle && o.Track > 0:
			// a track inside the video, counted from 0 among its subtitles
			args = append(args, "--sub-track="+strconv.Itoa(o.Track-1))
		case o.ChooseSubtitle && o.Subtitle != "":
			args = append(args, "--sub-file="+o.Subtitle)
		case o.ChooseSubtitle:
			// "none" selects no subtitle track; the menu still lists them
			args = append(args, "--sub-language=none")
		case len(o.Subtitles) > 0:
			args = append(args, "--sub-file="+o.Subtitles[0])
		}
		args = append(args, strings.Fields(o.ExtraArgs)...)
		return append(args, file)
	case MPCHC:
		args = append(args, file, "/play", "/close")
		if o.Fullscreen {
			args = append(args, "/fullscreen")
		}
		subs := o.Subtitles
		if o.ChooseSubtitle && o.Track > 0 {
			subs = nil // a track inside the video: MPC-HC has no switch for it
		} else if o.ChooseSubtitle {
			// MPC-HC loads the subtitles named after the video by itself:
			// they stay in its menu. It has no switch to disable subtitles:
			// "none" passes none
			subs = nil
			if o.Subtitle != "" {
				subs = []string{o.Subtitle}
			}
		}
		for _, s := range subs {
			args = append(args, "/sub", s)
		}
		return append(args, strings.Fields(o.ExtraArgs)...)
	}
	return append(strings.Fields(o.ExtraArgs), file)
}

// mpvSelect is the mpv script that selects, when the file is loaded, the
// subtitle chosen in Cinearr (script option cinearr-sub, matched by path,
// then by file name) or none (cinearr-nosub=yes). It runs after mpv has
// restored a resumed position, whose saved track it overrides.
const mpvSelect = `-- Cinearr: selects at the start the subtitle chosen in Cinearr; every
-- other subtitle stays available in mpv.
local opts = { sub = "", nosub = "no", track = 0 }
require("mp.options").read_options(opts, "cinearr")
local function base(p) return ((p or ""):match("([^/\\]+)$") or ""):lower() end
mp.register_event("file-loaded", function()
  if opts.nosub == "yes" then mp.set_property("sid", "no") return end
  if opts.track > 0 then
    -- the n-th subtitle track inside the video
    local n = 0
    for _, t in ipairs(mp.get_property_native("track-list") or {}) do
      if t.type == "sub" and not t.external then
        n = n + 1
        if n == opts.track then mp.set_property_number("sid", t.id) return end
      end
    end
    return
  end
  if opts.sub == "" then return end
  local byname
  for _, t in ipairs(mp.get_property_native("track-list") or {}) do
    if t.type == "sub" and t.external then
      local f = t["external-filename"] or ""
      if f == opts.sub then mp.set_property_number("sid", t.id) return end
      if not byname and base(f) == base(opts.sub) then byname = t.id end
    end
  end
  if byname then mp.set_property_number("sid", byname) end
end)
`

// mpvScript writes the selection script into the data folder (or the
// temporary folder) and returns its path, or "" if it cannot be written.
func mpvScript(dataDir string) string {
	dir := dataDir
	if dir == "" {
		dir = os.TempDir()
	}
	p := filepath.Join(dir, "mpv", "cinearr-subtitle.lua")
	if b, err := os.ReadFile(p); err == nil && string(b) == mpvSelect {
		return p
	}
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, []byte(mpvSelect), 0o644) != nil {
		return ""
	}
	return p
}

// macBundle returns the application bundle of an executable inside one
// ("/Applications/VLC.app" for ".../VLC.app/Contents/MacOS/VLC"), or "".
func macBundle(exe string) string {
	if i := strings.Index(exe, ".app/Contents/MacOS/"); i > 0 {
		return exe[:i+len(".app")]
	}
	return ""
}

// command builds the launch of the player. On macOS an application is
// opened with "open", which brings it to the front (a program started by
// Cinearr in the background would open behind its window); -n starts a new
// instance, -W waits for it to close.
func command(exe, file string, o Options) *exec.Cmd {
	args := Args(exe, file, o)
	if runtime.GOOS == "darwin" {
		if b := macBundle(exe); b != "" {
			return exec.Command("open", append([]string{"-W", "-n", "-a", b, "--args"}, args...)...)
		}
	}
	return exec.Command(exe, args...)
}

// Play starts the player on file and returns immediately; the Cinearr player
// is waited for until it answers (ErrNotStarted when it ends before).
func Play(exe, file string, o Options) (*Playing, error) {
	if Family(exe) == Cinearr {
		p, version, err := playCinearr(exe, file, o)
		if err == nil {
			diag.Printf("[player] Cinearr player started (%s)", version)
		}
		return p, err
	}
	cmd := command(exe, file, o)
	cmd.Dir = filepath.Dir(file)
	desktop.HideConsole(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	return &Playing{Pid: cmd.Process.Pid}, nil
}

// Other returns another installed player to offer when the one of the
// settings does not start, or "".
func Other(dataDir string) string {
	for _, p := range Players() {
		if p.ID != Cinearr && Detect(p.ID, dataDir) != "" {
			return p.ID
		}
	}
	return ""
}
