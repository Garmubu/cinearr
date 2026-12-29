//go:build !windows && !darwin

package watch

// maxFiles is 0: the system has its own limit, on the folders.
var maxFiles = 0

func filesOf(string) int { return 1 }
