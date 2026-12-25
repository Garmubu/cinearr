package cardigann

import (
	"net/url"
	"testing"
)

// The characters of windows-1251 are read and written as the sites do.
func TestWindows1251(t *testing.T) {
	const text = "Ёлки, ёжик № 5 «Ирландец» – 100 € Їжак"
	raw := []byte("\xa8\xeb\xea\xe8, \xb8\xe6\xe8\xea \xb9 5 \xab\xc8\xf0\xeb\xe0\xed\xe4\xe5\xf6\xbb \x96 100 \x88 \xaf\xe6\xe0\xea")
	for _, enc := range []string{"windows-1251", "Windows-1251", "cp1251"} {
		if got := string(DecodeCharset(raw, enc)); got != text {
			t.Errorf("%s: %q", enc, got)
		}
		if got, err := url.QueryUnescape(EncodeQueryComponent(text, enc)); err != nil || got != string(raw) {
			t.Errorf("%s: %q %v", enc, got, err)
		}
	}
	// every byte comes back
	for c := 0x80; c <= 0xFF; c++ {
		if got := encode1251(decode1251(byte(c))); got != byte(c) {
			t.Errorf("%#x becomes %#x", c, got)
		}
	}
	if got := EncodeQueryComponent("Amélie & Léon", "windows-1251"); got != "Am%3Flie+%26+L%3Fon" {
		t.Error(got)
	}
	// a page already in UTF-8 is left as it is, and the Western encodings work as before
	if got := string(DecodeCharset([]byte("Ирландец"), "windows-1251")); got != "Ирландец" {
		t.Error(got)
	}
	if got := string(DecodeCharset([]byte("Am\xe9lie \x80"), "windows-1252")); got != "Amélie €" {
		t.Error(got)
	}
	if got := EncodeQueryComponent("Amélie 2001", "iso-8859-1"); got != "Am%E9lie+2001" {
		t.Error(got)
	}
	if got := EncodeQueryComponent("Amélie", "UTF-8"); got != "Am%C3%A9lie" {
		t.Error(got)
	}
}
