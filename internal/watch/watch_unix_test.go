//go:build !windows

package watch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
)

// TestLimit: a system that does not watch more files leaves the watch of the others.
func TestLimit(t *testing.T) {
	old := maxFiles
	t.Cleanup(func() { maxFiles = old })
	dir := t.TempDir()
	for _, d := range []string{"a", "b", "c", "d"} {
		write(t, filepath.Join(dir, d, "film.mkv"), "x")
	}
	maxFiles = filesOf(dir) + filesOf(filepath.Join(dir, "a"))
	w, err := New(dir, skip, file)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.Take(); !errors.Is(err, ErrLimit) {
		t.Errorf("error %v", err)
	}
	write(t, filepath.Join(dir, "a", "film.fr.srt"), "x")
	w.told(t, filepath.Join(dir, "a", "film.fr.srt"))
	if err := os.Mkdir(filepath.Join(dir, "e"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.told(t, filepath.Join(dir, "e")) // and says it once
}

// TestTold: what is told of each event; macOS gives several at once.
func TestTold(t *testing.T) {
	_, w := watched(t)
	for _, x := range []struct {
		op   fsnotify.Op
		name string
		told bool
	}{
		{fsnotify.Chmod, "Film.mkv", false}, {fsnotify.Write, "Film.mkv", true}, {fsnotify.Write | fsnotify.Chmod, "Film.mkv", true},
		{fsnotify.Write, "Film.nfo", false}, {fsnotify.Write | fsnotify.Chmod, "Film.nfo", false},
		{fsnotify.Create, "Film.nfo", true}, {fsnotify.Create | fsnotify.Write, "Film.nfo", true}, {fsnotify.Remove | fsnotify.Write, "Film.nfo", true}, {fsnotify.Rename, "Film", true},
	} {
		w.event(fsnotify.Event{Name: filepath.Join(w.target, x.name), Op: x.op})
		if got, _ := w.Take(); len(got) == 1 != x.told {
			t.Errorf("%s of %s: %q", x.op, x.name, got)
		}
	}
}
