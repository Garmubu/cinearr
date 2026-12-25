package cardigann

// Encodings of the sites that do not use UTF-8: the single-byte Western
// ones and the Cyrillic windows-1251. The others are read as UTF-8 with
// replacement characters.

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// cp1252 gives the characters 0x80 to 0x9F of windows-1252, the others
// being those of Unicode.
var cp1252 = [32]rune{
	0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178,
}

// cp1251 gives the characters 0x80 to 0xBF of windows-1251, followed by
// the alphabet from А (U+0410) to я.
var cp1251 = [64]rune{
	0x402, 0x403, 0x201A, 0x453, 0x201E, 0x2026, 0x2020, 0x2021, 0x20AC, 0x2030, 0x409, 0x2039, 0x40A, 0x40C, 0x40B, 0x40F,
	0x452, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x98, 0x2122, 0x459, 0x203A, 0x45A, 0x45C, 0x45B, 0x45F,
	0xA0, 0x40E, 0x45E, 0x408, 0xA4, 0x490, 0xA6, 0xA7, 0x401, 0xA9, 0x404, 0xAB, 0xAC, 0xAD, 0xAE, 0x407,
	0xB0, 0xB1, 0x406, 0x456, 0x491, 0xB5, 0xB6, 0xB7, 0x451, 0x2116, 0x454, 0xBB, 0x458, 0x405, 0x455, 0x457,
}

// decode1251 is the character of a byte of windows-1251 above 0x7F.
func decode1251(c byte) rune {
	if c >= 0xC0 {
		return 0x0410 + rune(c-0xC0)
	}
	return cp1251[c-0x80]
}

// encode1251 gives the byte of a character in windows-1251, "?" when it
// has none.
func encode1251(r rune) byte {
	if r < 0x80 {
		return byte(r)
	}
	for c := 0x80; c <= 0xFF; c++ {
		if decode1251(byte(c)) == r {
			return byte(c)
		}
	}
	return '?'
}

// charset normalises the name of an encoding.
func charset(enc string) string {
	switch e := strings.ToLower(strings.ReplaceAll(enc, "_", "-")); e {
	case "iso-8859-1", "latin1":
		return "iso-8859-1"
	case "windows-1252", "cp1252", "iso-8859-15":
		return "windows-1252"
	case "windows-1251", "cp1251":
		return "windows-1251"
	}
	return ""
}

// DecodeCharset converts a page written in the encoding enc to UTF-8; a
// page already in UTF-8 is left as it is.
func DecodeCharset(b []byte, enc string) []byte {
	e := charset(enc)
	if e == "" || utf8.Valid(b) {
		return b
	}
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c < 0x80:
			sb.WriteByte(c)
		case e == "windows-1251":
			sb.WriteRune(decode1251(c))
		case c < 0xA0 && e == "windows-1252":
			sb.WriteRune(cp1252[c-0x80])
		default:
			sb.WriteRune(rune(c))
		}
	}
	return []byte(sb.String())
}

// EncodeQueryComponent escapes a value of a form or of an address for a
// site whose pages are in the encoding enc.
func EncodeQueryComponent(s, enc string) string {
	e := charset(enc)
	if e == "" {
		return url.QueryEscape(s)
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			b.WriteString(url.QueryEscape(string(r)))
		case e == "windows-1251":
			b.WriteString(url.QueryEscape(string([]byte{encode1251(r)})))
		case r < 0x100:
			fmt.Fprintf(&b, "%%%02X", r)
		default:
			b.WriteString(url.QueryEscape(string(r)))
		}
	}
	return b.String()
}
