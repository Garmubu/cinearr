package app

import (
	"bytes"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cinearr/internal/model"
)

// refusedAccess checks that the import of r fails with a message that ends with want, that
// nothing is lost, and that the log has what the system said.
func (d *checkedDownload) refusedAccess(t *testing.T, r Ref, want string) {
	t.Helper()
	var said bytes.Buffer
	old := d.Log
	d.Log = log.New(&said, "", 0)
	_, status, message := d.importNow(r)
	d.Log = old
	if status != model.StatusFailed || message != "Import failed: "+want {
		t.Errorf("status %q, message %q, want %q", status, message, want)
	}
	_, system, _ := strings.Cut(said.String(), "[import] ")
	if system == "" || strings.Contains(system[:max(0, strings.Index(system, "\n"))], "Cinearr") {
		t.Errorf("log: %q", said.String())
	}
	d.kept(t, r)
}

// TestDeniedReplace: the message names the old file, that the new one cannot replace.
func TestDeniedReplace(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "Film.mkv")
	err := &os.LinkError{Op: "rename", Old: dst + partialExt, New: dst, Err: fs.ErrPermission}
	if got, want := deniedReplace(dst, dst+partialExt, err).Error(), "Cinearr cannot write in the folder "+dir+". Check your rights on this folder."; got != want {
		t.Errorf("without an old file: %q", got)
	}
	touch(t, dst)
	if got, want := deniedReplace(dst, dst+partialExt, err).Error(), "Cinearr cannot replace the file "+dst+". Check your rights on this file."; got != want {
		t.Errorf("with one: %q", got)
	}
	other := &os.LinkError{Op: "rename", Old: dst + partialExt, New: dst, Err: fs.ErrInvalid}
	if got := deniedReplace(dst, dst+partialExt, other); errors.As(got, new(*denied)) {
		t.Errorf("another reason: %v", got)
	}
}

// TestOtherErrors: the other errors of an import keep their message.
func TestOtherErrors(t *testing.T) {
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		src := filepath.Join(d.dir, "Serie.S01E01.mkv")
		touchSize(t, src, 1<<20)
		s := d.Store.Settings()
		s.ImportMode, s.MinFreeSpaceMB = "copy", 1<<40
		if err := d.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		if _, status, message := d.importNow(r); status != model.StatusFailed || !strings.HasPrefix(message, "Import failed: not enough free space in ") {
			t.Errorf("full disk: %q, %q", status, message)
		}
		if err := os.RemoveAll(d.dir); err != nil {
			t.Fatal(err)
		}
		if _, _, message := d.importNow(r); !strings.HasPrefix(message, "Import failed: files not found ("+d.dir) {
			t.Errorf("no download: %q", message)
		}
		d.kept(t, r)
	})
}
