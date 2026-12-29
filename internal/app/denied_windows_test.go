package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"cinearr/internal/model"
)

// hold opens the file p as another program does, which shares it for what share says,
// until the function returned is called or the test ends.
func hold(t *testing.T, p string, share uint32) (release func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	open := true
	release = func() {
		if open {
			open = false
			_ = windows.CloseHandle(handle)
		}
	}
	t.Cleanup(release)
	return release
}

func usedElsewhere(p string) string {
	return "the file " + p + " is used by another program. Close it: the import starts again by itself within five minutes."
}

// TestImportInUse: the message names the file that another program has open, and the
// import is done once it is closed.
func TestImportInUse(t *testing.T) {
	withBin(t, func(t *testing.T, d *checkedDownload, r Ref, _ string, _ bool) {
		old := append([]byte{}, videoStart...)
		src, dest := d.replacing(t, r, old)

		release := hold(t, src, 0)
		d.refusedAccess(t, r, usedElsewhere(src))
		release()

		// a player that has the old film open
		release = hold(t, dest, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
		d.refusedAccess(t, r, usedElsewhere(dest))
		if sizeOf(dest) != int64(len(old)) || sizeOf(src) != 1<<20 {
			t.Errorf("%d bytes in the library, %d in the download", sizeOf(dest), sizeOf(src))
		}
		release()

		if file, status, message := d.importNow(r); file == nil || file.Size != 1<<20 || status != model.StatusAvailable || message != "" {
			t.Errorf("once they are closed: %+v, %q, %q", file, status, message)
		}
	})
}

// TestImportDenied: the library folder where the user has no right to write.
func TestImportDenied(t *testing.T) {
	rights := func(t *testing.T, args ...string) {
		t.Helper()
		if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	both(t, func(t *testing.T, d *checkedDownload, r Ref) {
		touchSize(t, filepath.Join(d.dir, "Serie.S01E01.mkv"), 1<<20)
		s := d.Store.Settings()
		root := s.LibraryPath
		if r.isSeries() {
			root = s.SeriesPath
		}
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		const everyone = "*S-1-1-0"
		rights(t, root, "/deny", everyone+":(AD,WD)") // no new folder nor file
		t.Cleanup(func() { _ = exec.Command("icacls", root, "/remove:d", everyone).Run() })
		d.refusedAccess(t, r, "Cinearr cannot write in the folder "+root+". Check your rights on this folder.")
		rights(t, root, "/remove:d", everyone)
		if file, status, message := d.importNow(r); file == nil || status != model.StatusAvailable {
			t.Errorf("once the right is given: %+v, %q, %q", file, status, message)
		}
	})
}
