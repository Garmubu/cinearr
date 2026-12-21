//go:build windows

// Command cinearr-update is update.exe, installed next to cinearr.exe by
// the Windows installer: it looks for the latest release on GitHub and,
// when it is newer, downloads its installer, checks it and runs it in
// update mode (settings and library are kept).
//
// -channel stable|beta chooses the releases looked at (default: the channel
// of the installed version, see update.Channel); -allow-downgrade accepts a
// version older than the installed one (back from a beta to the stable).
// Cinearr backs the data up before starting it with either.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"cinearr/internal/desktop"
	"cinearr/internal/i18n"
	"cinearr/internal/update"
)

func main() {
	dir := flag.String("dir", "", "installation folder (set when run from a temporary copy)")
	channel := flag.String("channel", "", "update channel: stable or beta (default: the channel of the installed version)")
	downgrade := flag.Bool("allow-downgrade", false, "install the latest version of the channel even when it is older")
	flag.Parse()
	exe, err := os.Executable()
	if err != nil {
		desktop.Alert("Cinearr", err.Error())
		return
	}
	installDir := *dir
	if installDir == "" {
		installDir = filepath.Dir(exe)
		// the installer replaces update.exe: the work is done by a copy
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("cinearr-update-%d.exe", os.Getpid()))
		args := []string{"-dir", installDir}
		if *channel != "" {
			args = append(args, "-channel", *channel)
		}
		if *downgrade {
			args = append(args, "-allow-downgrade")
		}
		if copyFile(exe, tmp) == nil && exec.Command(tmp, args...).Start() == nil {
			return
		}
	}
	data := update.DataDir(installDir)
	i18n.SetLanguage(desktop.SystemLanguage())
	update.UseLanguage(data)
	title := i18n.T("Cinearr update")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	ch := update.Channel(*channel, update.Version)
	r, err := update.LatestFor(ctx, ch)
	if errors.Is(err, update.ErrNoBeta) {
		desktop.Info(title, i18n.T("No beta in progress. You will be told about the next one."))
		return
	}
	if err != nil {
		desktop.Alert(title, i18n.Tf("Could not check for updates: %v", err))
		return
	}
	older := *downgrade && update.Newer(update.Version, r.Version())
	if !older && !update.Newer(r.Version(), update.Version) {
		desktop.Info(title, i18n.Tf("Cinearr %s is up to date.", update.Version))
		return
	}
	q := i18n.Tf("Cinearr %s is available (installed: %s).\n\nUpdate now? Cinearr closes during the update and opens again afterwards. Your settings and your library are kept.\n\nWhat’s new: %s", r.Version(), update.Version, r.URL)
	if older {
		q = i18n.Tf("Cinearr %s will be installed in place of %s, which is more recent.\n\nInstall it now? Cinearr closes during the installation and opens again afterwards. A backup of your data was made before.", r.Version(), update.Version)
	}
	if desktop.Ask(title, q, false) != desktop.Yes {
		return
	}
	a := r.Asset(update.SetupName(r.Version()))
	if a == nil {
		desktop.Alert(title, i18n.Tf("The installer of version %s is not available yet: try again in a few minutes.", r.Version()))
		return
	}
	sha, err := update.Checksum(ctx, *r, a.Name)
	if err != nil {
		desktop.Alert(title, err.Error())
		return
	}
	setup := filepath.Join(os.TempDir(), a.Name)
	if err := update.Download(ctx, *a, sha, setup); err != nil {
		desktop.Alert(title, err.Error())
		return
	}
	// every Cinearr goes, with its window, so that only the new version is
	// open afterwards (the installer ends the ones that did not stop)
	update.QuitRunning(data)
	desktop.CloseProfileWindows(filepath.Join(data, "window"), 5*time.Second)
	// silent update: progress window only, Cinearr is started again at the end
	cmd := exec.Command(setup, "/SILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS", "/UPDATE", "/DIR="+installDir)
	if err := cmd.Start(); err != nil {
		desktop.Alert(title, i18n.Tf("The installer could not be started: %v", err))
		return
	}
	// its progress window (opened by the setup.tmp it extracts) in front
	desktop.WaitInFront(cmd.Process.Pid, 2*time.Minute)
	// back to a version older than the Cinearr player, whose installer does
	// not know its folder
	if cmd.Wait() == nil {
		update.RemovePlayer(installDir, r.Version())
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
