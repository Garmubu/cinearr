package rx

import (
	"strings"
	"testing"
	"time"
)

// What the expressions of the ported projects rely on, and that Go's own package
// does not have or does otherwise.
func TestDotNet(t *testing.T) {
	for _, c := range []struct {
		pattern string
		opts    Options
		in      string
		want    string // the whole match
		ok      bool
	}{
		{`(?<=\d{4})x`, 0, "1999x", "x", true},
		{`(?<!\d)x`, 0, "1x ax", "x", true},
		{`foo(?!bar)`, 0, "foobar foobaz", "foo", true},
		{`(?-i:WEB)$`, IgnoreCase, "movie web", "", false},
		{`(?-i:WEB)$`, IgnoreCase, "movie WEB", "WEB", true},
		{`(\w+)-\1`, 0, "ab-ab", "ab-ab", true},
		{`{{\s*if\s*(.+?)\s*}}`, 0, "x{{ if .Keywords }}y", "{{ if .Keywords }}", true},
		{`(?<x>a)|(?<x>b)`, 0, "b", "b", true},
		{"a # comment\n b", IgnorePatternWhitespace, "ab", "ab", true},
		{`(?>a+)a`, 0, "aaaa", "", false},
		{`é`, IgnoreCase, "É", "É", true},
		{`a$`, 0, "a\n", "a", true},
	} {
		re, err := Compile(c.pattern, c.opts)
		if err != nil {
			t.Fatalf("%q: %v", c.pattern, err)
		}
		m := re.FindStringMatch(c.in)
		if (m != nil) != c.ok || re.MatchString(c.in) != c.ok || c.ok && m.String() != c.want {
			t.Errorf("%q on %q: %v, want %q", c.pattern, c.in, m, c.want)
		}
	}
}

func TestGroups(t *testing.T) {
	m := MustCompile(`(?<title>.+?)\.(?<year>\d{4})(?<tag>x)?`, 0).FindStringMatch("Amélie.2001.1080p")
	if Text(m, "title") != "Amélie" || Text(m, "year") != "2001" || !Has(m, "year") {
		t.Errorf("%q %q", Text(m, "title"), Text(m, "year"))
	}
	// one that took no part, one that does not exist
	if Has(m, "tag") || Text(m, "tag") != "" || Has(m, "other") || Text(m, "other") != "" || Text(m, "9") != "" {
		t.Error("a group that captured nothing")
	}
	// in characters, not in bytes
	if g := m.GroupByName("year"); g.RuneIndex != 7 || g.RuneLength != 4 {
		t.Errorf("at %d, %d characters", g.RuneIndex, g.RuneLength)
	}
	// the groups without a name are numbered first
	m = MustCompile(`(?<n>a)(b)`, 0).FindStringMatch("ab")
	if Text(m, "1") != "b" || Text(m, "2") != "a" {
		t.Errorf("group 1 %q, group 2 %q", Text(m, "1"), Text(m, "2"))
	}
	m = MustCompile(`(?<n>a)(b)`, ExplicitCapture).FindStringMatch("ab")
	if Text(m, "1") != "a" || Text(m, "2") != "" {
		t.Errorf("explicit capture: group 1 %q, group 2 %q", Text(m, "1"), Text(m, "2"))
	}
	m = MustCompile(`(?:(?<d>\d),?)+`, 0).FindStringMatch("1,2,3")
	if g := m.GroupByName("d"); g.String() != "3" || len(g.Captures) != 3 || g.Captures[1].RuneIndex != 2 {
		t.Errorf("captures %+v", g.Captures)
	}
}

func TestReplace(t *testing.T) {
	for _, c := range [][4]string{
		{`(\w+)@(\w+)`, "$2@$1 ${1}", "a@b c@d", "b@a a d@c c"},
		{`\s*`, "-", "a b", "-a--b-"},
		// a group comes before those it holds: the episodes of an anime on RuTracker,
		// the year that Torrent9 gives after the language
		{`\[(\d+(\+\d+)?)\s+из\s+(\d+(\+\d+)?)\]`, "E$1 of $3", "[64+4 из 64+5]", "E64+4 of 64+5"},
		{`(?i)\b(FRENCH|MULTI)\b(.+?)(\b((19|20)\d{2})\b)$`, "$3 $1$2", "Le Film FRENCH DVDRIP 2019", "Le Film 2019 FRENCH DVDRIP "},
		{`((?<y>\d{2})(\d{2}))`, "$1 $2 ${y}", "2019", "2019 19 20"},
		{`([\p{IsCJKUnifiedIdeographs}\W]+)`, ".", "盗梦空间 Inception", ".Inception"},
		{`\p{IsCyrillic}+`, "", "Начало Inception", " Inception"},
	} {
		if got := MustCompile(c[0], 0).ReplaceAllString(c[2], c[1]); got != c[3] {
			t.Errorf("%s: %q, want %q", c[0], got, c[3])
		}
	}
	upper := func(m *Match) string { return strings.ToUpper(Text(m, "1")) + "!" }
	if got := MustCompile(`<(\w+)>`, 0).ReplaceAllStringFunc("<a> <b>", upper); got != "A! B!" {
		t.Errorf("%q", got)
	}
	if parts := MustCompile(`[ ]+(?:AKA|\/)[ ]+`, IgnoreCase).Split("Foo AKA Bar / Baz"); len(parts) != 3 || parts[2] != "Baz" {
		t.Errorf("%q", parts)
	}
	re := MustCompile(`\d+`, 0)
	if all := re.FindAllStringMatch("1 22 333"); len(all) != 3 || re.LastMatch("1 22 333").String() != "333" || re.LastMatch("a") != nil {
		t.Errorf("%v", all)
	}
}

// TestSlowExpression: an expression that would take years finds nothing, and
// leaves the text as it is.
func TestSlowExpression(t *testing.T) {
	re, err := Cached(`(a|aa|aaa)+\1$`, 0)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("a", 200) + "b"
	start := time.Now()
	if re.MatchString(text) || re.FindStringMatch(text) != nil || len(re.FindAllStringMatch(text)) > 0 || re.ReplaceAllString(text, "x") != text {
		t.Error("found")
	}
	if d := time.Since(start); d > 4*maxTime+2*time.Second {
		t.Errorf("%v", d)
	}
	if _, err := Cached(`(`, 0); err == nil {
		t.Error("compiled")
	}
	if again, err := Cached(`(a|aa|aaa)+\1$`, 0); err != nil || again != re {
		t.Error("read twice")
	}
}
