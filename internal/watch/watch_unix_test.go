//go:build !windows

package watch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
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
