package diag

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// The user sees the message alone; the log and errors.Is see the cause.
func TestQuiet(t *testing.T) {
	cause := fmt.Errorf("Get \"https://api.example/x?api_key=secret\": %w", context.DeadlineExceeded)
	err := Quiet("TMDB unreachable", cause)
	if err.Error() != "TMDB unreachable" {
		t.Errorf("message: %q", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("cause lost")
	}
	if d := Detail(fmt.Errorf("search: %w", err)); d != "search: TMDB unreachable ("+cause.Error()+")" {
		t.Errorf("detail: %q", d)
	}
	if d := Detail(errors.New("plain")); d != "plain" {
		t.Errorf("detail of a plain error: %q", d)
	}
}
