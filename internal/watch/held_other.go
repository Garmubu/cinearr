//go:build !windows

package watch

// InUse and Held are for Windows only: elsewhere, a file that a program has open can be
// read, renamed, replaced and deleted.

func InUse(error) bool { return false }

func Held(string) bool { return false }
