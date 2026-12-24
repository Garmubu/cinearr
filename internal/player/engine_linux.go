package player

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/i18n"
)

// engineProblem: the engine is the mpv of the system.
var engineProblem = mpvProblem

// The oldest mpv on Linux, that of Ubuntu 24.04 and Debian 13: uosc needs
// 0.33 only, but --watch-later-dir came with 0.37.
const mpvMajor, mpvMinor = 0, 37

var mpvVersion = regexp.MustCompile(`(?m)^mpv v?(\d+)\.(\d+)`)

// systemMPV finds the mpv of a Linux system and its problem, if any. The
// version is asked once for each file: the interface asks for the player
// every few seconds.
var systemMPV = struct {
	sync.Mutex
	key  string
	last *problem
}{}

func mpvProblem() *problem {
	need := strconv.Itoa(mpvMajor) + "." + strconv.Itoa(mpvMinor)
	install := installCommand(osRelease())
	exe, err := exec.LookPath("mpv")
	if err != nil {
		return &problem{i18n.Tf("The Cinearr player needs mpv %s or later, which is not installed.", need), install}
	}
	if real, err := filepath.EvalSymlinks(exe); strings.HasPrefix(exe, "/snap/") || err == nil && filepath.Base(real) == "snap" {
		return &problem{i18n.T("The mpv installed as a snap cannot read the files of the Cinearr player: install the package of your distribution."), install}
	}
	st, err := os.Stat(exe)
	if err != nil {
		return &problem{i18n.Tf("The Cinearr player needs mpv %s or later, which is not installed.", need), install}
	}
	key := strings.Join([]string{exe, strconv.FormatInt(st.Size(), 10), st.ModTime().String(), i18n.Current()}, "|")
	systemMPV.Lock()
	defer systemMPV.Unlock()
	if systemMPV.key == key {
		return systemMPV.last
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "--no-config", "--version").Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil // a busy computer: asked again next time
	}
	var p *problem
	if m := mpvVersion.FindSubmatch(out); m != nil {
		major, _ := strconv.Atoi(string(m[1]))
		minor, _ := strconv.Atoi(string(m[2]))
		if major < mpvMajor || major == mpvMajor && minor < mpvMinor {
			p = &problem{i18n.Tf("The Cinearr player needs mpv %s or later; version %s is installed.", need, string(m[1])+"."+string(m[2])), install}
		}
	} else if err != nil {
		p = &problem{i18n.Tf("The mpv installed does not start (%s).", err), install}
	} // else a build named after its date or its commit: recent
	systemMPV.key, systemMPV.last = key, p
	return p
}

// osRelease are the names of the distribution ("ubuntu debian").
var osRelease = func() string {
	b, _ := os.ReadFile("/etc/os-release")
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, _ := strings.Cut(l, "="); k == "ID" || k == "ID_LIKE" {
			out = append(out, strings.Trim(v, `"'`))
		}
	}
	return strings.Join(out, " ")
}

// installCommand installs mpv on a distribution, "" when it is not known.
func installCommand(names string) string {
	for _, c := range []struct{ names, command string }{
		{"debian ubuntu", "sudo apt install mpv"},
		{"fedora", "sudo dnf install mpv"},
		{"arch", "sudo pacman -S mpv"},
		{"suse opensuse", "sudo zypper install mpv"},
		{"alpine", "sudo apk add mpv"},
		{"void", "sudo xbps-install mpv"},
		{"gentoo", "sudo emerge media-video/mpv"},
	} {
		for _, n := range strings.Fields(names) {
			for _, k := range strings.Fields(c.names) {
				if n == k {
					return c.command
				}
			}
		}
	}
	return ""
}
