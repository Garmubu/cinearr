package player

// What the Cinearr player needs of the system: a recent macOS for the mpv it
// comes with (engine_darwin.go), a recent mpv on Linux (engine_linux.go).

// problem is why the Cinearr player cannot run here, and the command that
// solves it, if there is one.
type problem struct{ why, command string }

// BundledProblem tells why the Cinearr player is not offered although it is
// installed, and the command that solves it; "" when there is nothing to
// say.
func BundledProblem() (why, command string) {
	if !isFile(bundledFile()) {
		return "", ""
	}
	if p := engineProblem(); p != nil {
		return p.why, p.command
	}
	return "", ""
}
