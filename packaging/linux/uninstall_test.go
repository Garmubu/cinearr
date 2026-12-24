// Package linux holds the tests of the Linux install scripts.
package linux

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// uninstall.sh deletes the program and, when asked, the data folder of
// Cinearr (with the players it installed), and nothing else: films,
// series, downloads and other programs stay.
func TestUninstallScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	script, err := os.ReadFile("uninstall.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		choice   string
		dataGone bool
	}{{"1", false}, {"2", true}, {"3", false}} {
		home := t.TempDir()
		app := filepath.Join(home, "Applications", "cinearr")
		data := filepath.Join(home, ".config", "cinearr")
		kept := []string{
			filepath.Join(home, "Films", "Inception (2010)", "Inception (2010).mkv"),
			filepath.Join(home, "Downloads", "Twin.Peaks.S02E01.mkv"),
			filepath.Join(home, ".config", "vlc", "vlcrc"),
			filepath.Join(home, ".local", "bin", "mpv"),
			filepath.Join(home, ".config", "mpv", "mpv.conf"),
			filepath.Join(app, "player", "config", "of-the-user.conf"),
		}
		files := append([]string{
			filepath.Join(app, "cinearr"),
			filepath.Join(app, "uninstall.sh"),
			filepath.Join(app, "player", "cinearr-player"),
			filepath.Join(app, "player", "config", "mpv.conf"),
			filepath.Join(app, "player", "config", "scripts", "uosc", "main.lua"),
			filepath.Join(app, "player", "files.txt"),
			filepath.Join(data, "settings.json"),
			filepath.Join(data, "players", "vlc", "vlc"),
		}, kept...)
		for _, f := range files {
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				t.Fatal(err)
			}
			content := "x"
			if filepath.Base(f) == "settings.json" {
				content = `{"port": 1}` // no running Cinearr to stop
			}
			if filepath.Base(f) == "files.txt" { // a damaged list never leads outside
				content = "cinearr-player\nconfig/mpv.conf\nconfig/scripts/uosc/main.lua\n../../../Films/Inception (2010)/Inception (2010).mkv\n" + kept[0] + "\n\n"
			}
			if err := os.WriteFile(f, []byte(content), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(app, "uninstall.sh"), script, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", filepath.Join(app, "uninstall.sh"))
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		cmd.Stdin = strings.NewReader(c.choice + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("choice %s: %v\n%s", c.choice, err, out)
		}
		if strings.Contains(string(out), "players") {
			t.Errorf("choice %s: the players are still offered:\n%s", c.choice, out)
		}
		_, appErr := os.Stat(filepath.Join(app, "cinearr"))
		_, dataErr := os.Stat(data)
		if c.choice == "3" {
			if appErr != nil || dataErr != nil {
				t.Errorf("cancel changed something:\n%s", out)
			}
			continue
		}
		if left, _ := filepath.Glob(filepath.Join(app, "player", "*")); len(left) != 1 || filepath.Base(left[0]) != "config" {
			t.Errorf("choice %s: left in the folder of the player: %v", c.choice, left)
		}
		if appErr == nil {
			t.Errorf("choice %s: program kept", c.choice)
		}
		if gone := os.IsNotExist(dataErr); gone != c.dataGone {
			t.Errorf("choice %s: data folder deleted = %v, want %v", c.choice, gone, c.dataGone)
		}
		for _, f := range kept {
			if _, err := os.Stat(f); err != nil {
				t.Errorf("choice %s: %s was touched", c.choice, f)
			}
		}
	}
}

// install.sh then update.sh put the Cinearr player beside the program;
// update.sh takes away the files of the older one, and brings the player to
// an installation updated by the script of a version that had none.
func TestInstallAndUpdateScripts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("scripts of Linux")
	}
	home := t.TempDir()
	put := func(p, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// archive makes the folder of a version
	archive := func(dir, version string, player map[string]string) {
		put(filepath.Join(dir, "cinearr"), "#!/bin/sh\necho "+version+"\n")
		put(filepath.Join(dir, "cinearr.png"), "x")
		for _, f := range []string{"install.sh", "update.sh", "uninstall.sh"} {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			put(filepath.Join(dir, f), strings.Replace(string(b), "@REPO@", "o/r", 1))
		}
		var list []string
		for f, content := range player {
			put(filepath.Join(dir, "player", f), content)
			list = append(list, f)
		}
		if player != nil {
			put(filepath.Join(dir, "player", "files.txt"), strings.Join(list, "\n")+"\n")
		}
	}
	// a release on a fake GitHub
	web := t.TempDir()
	publish := func(version string, player map[string]string) {
		t.Helper()
		arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
		name := "Cinearr-" + version + "-linux-" + arch
		archive(filepath.Join(web, name), version, player)
		file := name + ".tar.gz"
		if out, err := exec.Command("sh", "-c", `cd "$1" && tar -czf "$2" "$3" && sha256sum "$2" > checksums.txt`, "sh", web, file, name).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		put(filepath.Join(web, "repos/o/r/releases/latest"), `{"tag_name": "v`+version+`", "assets": [{"browser_download_url": "`+"file://"+web+"/"+file+`"}, {"browser_download_url": "file://`+web+`/checksums.txt"}]}`)
	}
	run := func(script, input string, args ...string) string {
		t.Helper()
		cmd := exec.Command("sh", append([]string{script}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CINEARR_API=file://" + web}
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", filepath.Base(script), err, out)
		}
		return string(out)
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is missing")
	}
	source, dir := filepath.Join(t.TempDir(), "archive"), filepath.Join(home, "My programs", "cinearr")
	archive(source, "1.0.0", map[string]string{"cinearr-player": "1", "config/mpv.conf": "1", "config/old/old.lua": "1"})
	run(filepath.Join(source, "install.sh"), "", dir)
	exists := func(f string) bool { _, err := os.Stat(filepath.Join(dir, "player", f)); return err == nil }
	if !exists("cinearr-player") || !exists("config/old/old.lua") {
		t.Fatal("the player was not installed")
	}
	put(filepath.Join(dir, "player", "config", "mine.conf"), "mine")
	publish("1.1.0", map[string]string{"cinearr-player": "2", "config/mpv.conf": "2", "config/new.lua": "2"})
	run(filepath.Join(dir, "update.sh"), "y\n")
	b, _ := os.ReadFile(filepath.Join(dir, "player", "config", "mpv.conf"))
	if string(b) != "2" || exists("config/old") || !exists("config/new.lua") || !exists("config/mine.conf") {
		t.Errorf("after the update: %q, old %v, new %v, file of the user %v", b, exists("config/old"), exists("config/new.lua"), exists("config/mine.conf"))
	}
	if out := run(filepath.Join(dir, "update.sh"), ""); !strings.Contains(out, "is up to date") {
		t.Error(out)
	}
	// updated by an older update.sh: the program only
	_ = os.RemoveAll(filepath.Join(dir, "player"))
	if out := run(filepath.Join(dir, "update.sh"), "y\n"); !strings.Contains(out, "are missing") || !exists("config/new.lua") {
		t.Error("the player was not brought:", out)
	}
}
