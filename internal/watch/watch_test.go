package watch

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func skip(name string) bool { return strings.HasPrefix(name, ".") }

func file(name string) bool { return filepath.Ext(name) != "" && filepath.Ext(name) != ".nfo" }

// watched starts a watch on a folder that holds the files.
func watched(t *testing.T, files ...string) (root string, w *Watcher) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "library")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		write(t, filepath.Join(root, f), "x")
	}
	w, err := New(root, skip, file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return root, w
}

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// told waits until all the paths were told.
func (w *Watcher) told(t *testing.T, paths ...string) {
	t.Helper()
	for deadline := time.After(10 * time.Second); len(paths) > 0; {
		got, err := w.Take()
		if err != nil {
			t.Fatal(err)
		}
		paths = slices.DeleteFunc(paths, func(p string) bool { return slices.Contains(got, p) })
		select {
		case <-w.Ready:
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("not told: %q", paths)
		}
	}
}

// quiet forgets what is on its way.
func (w *Watcher) quiet() {
	time.Sleep(200 * time.Millisecond)
	_, _ = w.Take()
}

func TestChanges(t *testing.T) {
	root, w := watched(t, "Film (2010)/Film.mkv", "Show/Season 01/S01E01.mkv")
	at := func(p string) string { return filepath.Join(root, filepath.FromSlash(p)) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write(t, at("New.mkv"), "x")
	w.told(t, at("New.mkv"))
	write(t, at("Film (2010)/Film.fr.srt"), "x")
	w.told(t, at("Film (2010)/Film.fr.srt"))
	w.quiet()
	write(t, at("Film (2010)/Film.mkv"), "more")
	w.told(t, at("Film (2010)/Film.mkv"))
	write(t, at("Film (2010)/Film.nfo"), "x")
	w.told(t, at("Film (2010)/Film.nfo"))
	w.quiet()
	write(t, at("Film (2010)/Film.nfo"), "more")
	time.Sleep(300 * time.Millisecond)
	if got, err := w.Take(); len(got) > 0 || err != nil {
		t.Errorf("the content of another file is told: %q, %v", got, err)
	}
	must(os.Rename(at("Show/Season 01/S01E01.mkv"), at("Show/Season 01/S01E02.mkv")))
	w.told(t, at("Show/Season 01/S01E01.mkv"), at("Show/Season 01/S01E02.mkv"))
	must(os.Remove(at("Show/Season 01/S01E02.mkv")))
	w.told(t, at("Show/Season 01/S01E02.mkv"))

	// folders that were not there, one in the other
	write(t, at("Other/Season 01/Subs/fr.srt"), "x")
	w.told(t, at("Other"))
	w.quiet()
	write(t, at("Other/Season 01/Subs/en.srt"), "x")
	w.told(t, at("Other/Season 01/Subs/en.srt"))

	// a folder of folders is renamed, and is known by its new name
	must(os.Rename(at("Show"), at("Show (1999)")))
	w.told(t, at("Show"), at("Show (1999)"))
	w.quiet()
	write(t, at("Show (1999)/Season 01/S01E03.mkv"), "x")
	w.told(t, at("Show (1999)/Season 01/S01E03.mkv"))
	must(os.Rename(at("Show (1999)"), at("Show")))
	w.told(t, at("Show (1999)"), at("Show"))
	w.quiet()
	write(t, at("Show/Season 01/S01E04.mkv"), "x")
	w.told(t, at("Show/Season 01/S01E04.mkv"))

	must(os.RemoveAll(at("Film (2010)")))
	w.told(t, at("Film (2010)"))
	write(t, at("Film (2010)/Film.mkv"), "x")
	w.told(t, at("Film (2010)"))
	w.quiet()
	write(t, at("Film (2010)/Film.mkv"), "more")
	w.told(t, at("Film (2010)/Film.mkv"))
}

// TestLeftOut: nothing is told of what the folders left out hold. Windows watches them
// too.
func TestLeftOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("everything is watched")
	}
	root, w := watched(t, ".bin/old.mkv", "Film/Film.mkv")
	write(t, filepath.Join(root, ".bin", "new.mkv"), "x")
	write(t, filepath.Join(root, ".other", "new.mkv"), "x")
	time.Sleep(300 * time.Millisecond)
	write(t, filepath.Join(root, ".other", "newer.mkv"), "x")
	time.Sleep(300 * time.Millisecond)
	if got, err := w.Take(); err != nil || len(got) > 1 || len(got) == 1 && got[0] != filepath.Join(root, ".other") {
		t.Errorf("told: %q, %v", got, err)
	}
}

func TestLinkedFolder(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "films")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err) // Windows without the right to
	}
	write(t, filepath.Join(target, "Film", "Film.mkv"), "x")
	w, err := New(link, skip, file)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	write(t, filepath.Join(target, "Film", "Film.fr.srt"), "x")
	w.told(t, filepath.Join(link, "Film", "Film.fr.srt"))
}

func TestEnded(t *testing.T) {
	root, w := watched(t, "Film/Film.mkv")
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := w.Take(); errors.Is(err, ErrEnded) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the end is not told")
		}
	}
	if _, err := New(root, skip, file); err == nil {
		t.Error("a folder that is not there is watched")
	}
}

func TestMissed(t *testing.T) {
	_, w := watched(t)
	for i := range maxPaths + 1 {
		w.changed(string(rune('a'+i%26)) + strings.Repeat("x", i/26))
	}
	if paths, err := w.Take(); len(paths) != maxPaths || !errors.Is(err, ErrMissed) {
		t.Errorf("%d paths, %v", len(paths), err)
	}
	if paths, err := w.Take(); len(paths) != 0 || err != nil {
		t.Errorf("%d paths, %v", len(paths), err)
	}
}

func TestBusy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "film.mkv")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := Busy(p); got != (runtime.GOOS != "darwin") {
		t.Errorf("being written: %v", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if Busy(p) || Busy(p+".missing") {
		t.Error("busy while it is only read, or missing")
	}
}
