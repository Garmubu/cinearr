package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cinearr/internal/i18n"
	"cinearr/internal/update"
)

const at = "https://github.com/Garmubu/cinearr/releases/download/"

func release(version string, files ...string) update.Release {
	r := update.Release{Tag: "v" + version, Prerelease: update.IsBeta(version)}
	for _, f := range files {
		f = strings.ReplaceAll(f, "VERSION", version)
		r.Assets = append(r.Assets, update.Asset{Name: f, URL: at + r.Tag + "/" + f, Size: 8467357})
	}
	return r
}

var (
	setup   = "Cinearr-Setup-VERSION.exe"
	mac     = "Cinearr-VERSION-macos-apple-silicon.dmg"
	linux   = "Cinearr-VERSION-linux-x64.tar.gz"
	missing = `<a href="https://github.com/Garmubu/cinearr/releases/tag/v1.0.0">Intel</a> <span>on the release page</span>`
)

// render builds the site and returns its pages by path.
func render(t *testing.T, list ...update.Release) map[string]string {
	t.Helper()
	out := t.TempDir()
	if err := build(filepath.Join("..", ".."), out, "https://example.org/cinearr", list); err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, l := range i18n.Languages {
		path := l.Code + "/"
		if l.Code == "en" {
			path = ""
		}
		data, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(path), "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		pages[path] = string(data)
		// every file the page loads or links to exists
		for _, m := range regexp.MustCompile(`(?:src|href)="(\.[^"#]*)"`).FindAllStringSubmatch(string(data), -1) {
			file := filepath.Join(out, filepath.FromSlash(path), filepath.FromSlash(m[1]))
			if strings.HasSuffix(m[1], "/") {
				file = filepath.Join(file, "index.html")
			}
			if _, err := os.Stat(file); err != nil {
				t.Errorf("%sindex.html: %v", path, err)
			}
		}
	}
	return pages
}

func has(t *testing.T, page string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("missing: %s", w)
		}
	}
}

// The download links are those of the latest stable version, whatever the
// order of the list; a file that is not there yet leads to the release.
func TestDownloads(t *testing.T) {
	pages := render(t, release("0.9.0", setup), release("1.0.0_2", setup), release("1.1.0_1", setup), release("1.0.0", setup, mac, linux))
	has(t, pages[""], at+"v1.0.0/Cinearr-Setup-1.0.0.exe", at+"v1.0.0/Cinearr-1.0.0-macos-apple-silicon.dmg", missing,
		"Download Cinearr 1.0.0", "8.1\u00a0MB", "Version 1.1.0_1", "/releases/tag/v1.1.0_1",
		`data-linux="`+at+`v1.0.0/Cinearr-1.0.0-linux-x64.tar.gz"`)
	has(t, pages["fr/"], `<html lang="fr">`, "8,1\u00a0Mo", "Télécharger pour Windows")
	has(t, pages["pt-br/"], `<html lang="pt-BR">`, `href="https://example.org/cinearr/pt-br/"`)
	for path, p := range pages {
		if strings.Contains(p, "1.0.0_2") || strings.Contains(p, "v0.9.0") || strings.Contains(p, at+"v1.1.0_1") {
			t.Errorf("%s: link to another version", path)
		}
	}
}

// Once the stable version is out, its betas are no longer offered; and the
// page can be built before the first release.
func TestNoBetaNoRelease(t *testing.T) {
	if p := render(t, release("1.0.0", setup), release("1.0.0_9", setup))[""]; strings.Contains(p, "In beta") {
		t.Error("a beta older than the stable version is offered")
	}
	p := render(t)[""]
	has(t, p, `href="https://github.com/Garmubu/cinearr/releases">Installer</a>`, "Free and open source.")
	if strings.Contains(p, "releases/tag/") || strings.Contains(p, "%!") {
		t.Error("link to a version that does not exist")
	}
}

// Every text is translated, no translation is left over, and the page loads
// nothing from another site.
func TestLanguages(t *testing.T) {
	pages := render(t, release("1.0.0", setup), release("1.1.0_1", setup))
	dir := filepath.Join("..", "..", "site")
	source, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	all, err := languages(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range all[1:] {
		for en, s := range l.dict {
			quoted, _ := json.Marshal(en)
			if !strings.Contains(string(source)+string(program), strings.ReplaceAll(string(quoted), `\u0026`, "&")) {
				t.Errorf("%s: %q is not used", l.code, en)
			}
			if strings.Count(en, "%s") != strings.Count(s, "%s") {
				t.Errorf("%s: %q: placeholders", l.code, s)
			}
		}
	}
	for path, p := range pages {
		if m := regexp.MustCompile(`(?:src="|<link rel="(?:stylesheet|icon|preload)" href=")(?:https?:)?//[^"]*`).FindString(p); m != "" {
			t.Errorf("%s loads %s", path, m)
		}
		has(t, p, "default-src 'none'")
	}
}

// The page shows a part of every screenshot, at the size it declares, and
// links to the whole.
func TestShots(t *testing.T) {
	out, root := t.TempDir(), filepath.Join("..", "..")
	if err := build(root, out, "https://example.org/", nil); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range shots(func(s string) string { return s }) {
		has(t, string(page), fmt.Sprintf(`<a href="./shots/%s.png"><img src="./shots/%[1]s.jpg" alt="%s" width="%d" height="%d"`, s.File, s.Alt, s.Width(), s.Height()))
		f, err := os.Open(filepath.Join(out, "shots", s.File+".jpg"))
		if err != nil {
			t.Fatal(err)
		}
		c, err := jpeg.DecodeConfig(f)
		f.Close()
		if err != nil || c.Width != s.Width() || c.Height != s.Height() {
			t.Errorf("%s.jpg: %d × %d, %v", s.File, c.Width, c.Height, err)
		}
	}

	small := shot{File: "downloads", View: image.Rect(0, 0, 9000, 10)}
	if err := writeShot(root, out, small); err == nil || !strings.Contains(err.Error(), "choose the part shown again") {
		t.Errorf("a part outside the screenshot: %v", err)
	}
}
