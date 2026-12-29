package app

// A trial of the checks of the CI, never merged.

// golangci-lint: nothing uses this function.
func trialUnused() int { return 1 }

// gofmt: not indented as it should.
var trialFormat = map[string]int{"a": 1,
  "b": 2}
