//go:build !windows

package bt

import "os"

// openFile opens a file of a torrent, created when it is written.
func openFile(path string, write bool) (*os.File, error) {
	if write {
		return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	}
	return os.Open(path)
}

// sparse: the files of macOS and Linux are sparse when they are extended.
func sparse(f *os.File) {}
