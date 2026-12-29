package cast

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

// TestMessage: a message is written as the protocol buffers of Google write it (the bytes
// come from their own library), and read with what else they may hold.
func TestMessage(t *testing.T) {
	m := message{source: sender, destination: platform, namespace: aboutPulse, payload: `{"type":"PONG"} é ` + strings.Repeat("x", 200)}
	want, err := hex.DecodeString("0800120e73656e6465722d63696e656172721a0a72656365697665722d30222775726e3a782d636173743a636f6d2e676f6f676c652e636173742e74702e686561727462656174280032db017b2274797065223a22504f4e47227d20c3a920" + strings.Repeat("78", 200))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.pack(); !bytes.Equal(got, want) {
		t.Errorf("%x", got)
	}
	// a number, 8 and 4 bytes, and a payload that is not a text
	more := append(bytes.Clone(want), 0x40, 0xac, 0x02, 0x49, 1, 2, 3, 4, 5, 6, 7, 8, 0x55, 1, 2, 3, 4, 0x3a, 2, 0, 0xff)
	for _, b := range [][]byte{want, more} {
		if got, err := unpack(b); err != nil || got != m {
			t.Errorf("%+v, %v", got, err)
		}
	}
	for n := 1; n < len(want); n++ { // cut anywhere: an error, or what comes before
		if got, err := unpack(want[:n]); err == nil && got.payload != "" {
			t.Errorf("%d bytes: %+v", n, got)
		}
	}
	for _, s := range []string{"ffffffffffffffffffffff", "12ffffffffffffffffff01", "0f", "49010203", "55ff", "1205"} {
		b, _ := hex.DecodeString(s)
		if got, err := unpack(b); !errors.Is(err, errMessage) {
			t.Errorf("%s: %+v, %v", s, got, err)
		}
	}
	if _, err := readMessage(io.MultiReader(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff}), neverEnds{})); !errors.Is(err, errMessage) {
		t.Errorf("an endless message: %v", err)
	}
}

type neverEnds struct{}

func (neverEnds) Read(b []byte) (int, error) { return len(b), nil }

func TestPlainText(t *testing.T) {
	for in, want := range map[string]string{"Salon": "Salon", `T\195\169l\195\169`: "Télé", `a\\b\032c\.d`: `a\b c.d`, `end\`: `end\`, `\999`: "999", `\195`: "?"} {
		if got := plainText(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

// FuzzMessage: whatever a device sends, it is read or refused.
func FuzzMessage(f *testing.F) {
	f.Add(message{source: "a", destination: "b", namespace: "c", payload: "{}"}.pack())
	f.Add([]byte{0x12, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := unpack(b)
		if err == nil {
			if again, err := unpack(m.pack()); err != nil || again != m {
				t.Errorf("%+v, then %+v, %v", m, again, err)
			}
		}
		_ = plainText(string(b))
	})
}
