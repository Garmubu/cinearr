package indexer

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"

	"cinearr/internal/parser"
)

// entity finds an HTML entity left in a text (&eacute;, &#233;, &#xE9;).
var entity = regexp.MustCompile(`&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[a-zA-Z][a-zA-Z0-9]{1,31});`)

// CleanTitle repairs the release titles some sites send damaged: HTML
// entities left in the text (Am&eacute;lie, even encoded twice), UTF-8 read
// as Latin-1 or Windows-1252 (AmÃ©lie) and quotes escaped with a backslash
// (d\'Amélie). A title without these marks is returned unchanged.
func CleanTitle(s string) string {
	for i := 0; i < 3 && entity.MatchString(s); i++ {
		s = html.UnescapeString(s)
	}
	for i := 0; i < 3; i++ {
		r := repairMojibake(s)
		if r == s {
			break
		}
		s = r
	}
	if strings.ContainsAny(s, "\\\u00a0") {
		s = strings.NewReplacer(`\'`, "'", `\"`, `"`, "\u00a0", " ").Replace(s)
	}
	return s
}

// cp1252 gives the byte of the Windows-1252 characters outside Latin-1.
var cp1252 = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89, 'Š': 0x8A,
	'‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97,
	'˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// repairMojibake undoes one reading of UTF-8 as Latin-1 or Windows-1252:
// when every character of s is one byte of those encodings and the bytes
// are valid UTF-8, they are what the site meant ("AmÃ©lie" is "Amélie").
// Real text almost never passes: an accented letter alone ("é", "Ã" of
// "SÃO") is not followed by the continuation bytes UTF-8 needs.
func repairMojibake(s string) string {
	// lead bytes of the Latin and Cyrillic letters and of the punctuation in
	// UTF-8, read as Latin-1
	if !strings.ContainsAny(s, "ÂÃÄÅÆÐÑâ") {
		return s
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 0x100 {
			b = append(b, byte(r))
			continue
		}
		c, ok := cp1252[r]
		if !ok {
			return s
		}
		b = append(b, c)
	}
	if !utf8.Valid(b) {
		return s
	}
	return string(b)
}

// titleKeywords are the keywords searched for the titles of a film or a
// series: each title without its accents, as Radarr and Sonarr send it
// (GetQueryTitle: release names rarely have accents, and many sites do not
// find "Amelie" with "Amélie"), then as written when it differs, for the
// sites that index the accented names.
func titleKeywords(year int, titles ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range titles {
		if strings.TrimSpace(t) == "" {
			continue
		}
		for _, k := range []string{kw(parser.RemoveAccent(t), year), kw(t, year)} {
			if key := strings.ToLower(k); !seen[key] {
				seen[key] = true
				out = append(out, k)
			}
		}
	}
	return out
}
