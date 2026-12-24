//go:build !linux && !darwin

package player

// engineProblem: the engine comes with Cinearr.
var engineProblem = func() *problem { return nil }
