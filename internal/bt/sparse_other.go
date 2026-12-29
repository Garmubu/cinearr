//go:build !windows

package bt

import (
	"os"
	"syscall"
)

// openFile opens a file of a torrent, created when it is written.
func openFile(path string, write bool) (*os.File, error) {
	if write {
		return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	}
	return os.Open(path)
}

// hardLinked reports that a file has other names on the disk.
func hardLinked(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}

// sparse: the files of macOS and Linux are sparse when they are extended.
func sparse(f *os.File) {}
