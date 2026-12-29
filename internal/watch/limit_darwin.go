package watch

import (
	"os"

	"golang.org/x/sys/unix"
)

// maxFiles is how many files may be watched. macOS keeps them open, those of each
// folder included: half of what the application may open is left to the rest of it.
var maxFiles = func() int {
	var l unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NOFILE, &l) != nil {
		return 1000
	}
	return int(min(l.Cur, 1<<20) / 2)
}()

// filesOf is what watching a folder takes of them.
func filesOf(dir string) int {
	entries, _ := os.ReadDir(dir)
	return 1 + len(entries)
}
