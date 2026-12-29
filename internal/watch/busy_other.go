//go:build !windows && !linux

package watch

// Busy reports whether a program is writing the file p. macOS does not tell.
func Busy(string) bool { return false }
