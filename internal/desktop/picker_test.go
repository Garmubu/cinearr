package desktop

import (
	"encoding/base64"
	"testing"
)

func TestDecodePSOutput(t *testing.T) {
	want := `C:\Séries`
	if got := decodePSOutput(base64.StdEncoding.EncodeToString([]byte(want))); got != want {
		t.Errorf("got %q", got)
	}
	// not base64 (an older script, an error text): kept as it is
	if got := decodePSOutput(`C:\Films`); got != `C:\Films` {
		t.Errorf("got %q", got)
	}
}
