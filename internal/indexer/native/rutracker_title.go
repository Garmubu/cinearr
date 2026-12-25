package native

// The names of the torrents of RuTracker, rewritten so that they are read
// like the others: port of RuTrackerTitleParser (RuTracker.cs of Prowlarr,
// commit given in rutracker.go).

import (
	"slices"
	"strings"

	"cinearr/internal/rx"
)

var (
	ruStripCyrillic = rx.MustCompile(`(\([\p{IsCyrillic}\W]+\))|(^[\p{IsCyrillic}\W\d]+\/ )|([\p{IsCyrillic} \-]+,+)|([\p{IsCyrillic}]+)`, rx.IgnoreCase)

	ruDashes = rx.MustCompile(`\p{Pd}`, rx.IgnoreCase)
	ru4K     = rx.MustCompile(`\b(2160p), 4K\b`, rx.IgnoreCase)

	ruBluRayDisc = rx.MustCompile(`\bBlu-ray Disc\b`, rx.IgnoreCase)
	ruDirector   = rx.MustCompile(`(\([\p{IsCyrillic}\W]+)(?:\s/\s(.+?))?\)`, rx.IgnoreCase)
	ruVoiceOver  = rx.MustCompile(`((?:\dx\s)?(?:[A-Z])?VO\s\(.+?\))`, 0)
	ruR5         = rx.MustCompile(`(.*)(.R5.)(.*)`, 0)
	ruSub        = rx.MustCompile(`(\bSub\b[^+]*\b|\b[\+]*Sub[\+]*\b)`, 0)
)

// ruRule replaces what an expression finds in a name.
type ruRule struct {
	re   *rx.Regexp
	repl string
}

// ruTVRules rewrite the seasons and the episodes of a series, in order.
var ruTVRules = []ruRule{
	{rx.MustCompile(`\s(\d+),(\d+)`, 0), " $1-$2"},
	{rx.MustCompile(`([\s-])Х+([\s\)\]])`, rx.IgnoreCase), "$1XX$2"},
	{rx.MustCompile(`Сезон\s*[:]*\s+(\d+).+(?:Серии|Эпизод|Выпуски)+\s*[:]*\s+(\d+(?:-\d+)?)\s*из\s*([\w?])`, rx.IgnoreCase), "S$1E$2 of $3"},
	{rx.MustCompile(`Сезон\s*[:]*\s+(\d+).+(?:Серии|Эпизод|Выпуски)+\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "S$1E$2"},
	{rx.MustCompile(`Сезон\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "S$1"},
	{rx.MustCompile(`(?:Серии|Эпизод|Выпуски)+\s*[:]*\s+(\d+(?:-\d+)?)\s*из\s*([\w?])`, rx.IgnoreCase), "E$1 of $2"},
	{rx.MustCompile(`(?:Серии|Эпизод|Выпуски)+\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "E$1"},
	{rx.MustCompile(`ТВ[-]*(?:(\d+))`, rx.IgnoreCase), "S$1"},
	{rx.MustCompile(`\[(\d+(\+\d+)?)\s+из\s+(\d+(\+\d+)?)\]`, rx.IgnoreCase), "E$1 of $3"},
}

// ruLastRules clean every name, in order.
var ruLastRules = []ruRule{
	{rx.MustCompile(`\b-Rip\b`, rx.IgnoreCase), "Rip"},
	{rx.MustCompile(`\bHDTVRip\b`, rx.IgnoreCase), "HDTV"},
	{rx.MustCompile(`\bWEB-DLRip\b`, rx.IgnoreCase), "WEB-DL"},
	{rx.MustCompile(`\bWEBDLRip\b`, rx.IgnoreCase), "WEB-DL"},
	{rx.MustCompile(`\bWEBDL\b`, rx.IgnoreCase), "WEB-DL"},
	{rx.MustCompile(`\bКураж-Бамбей\b`, rx.IgnoreCase), "kurazh"},
	{rx.MustCompile(`\(\s*\/\s*`, 0), "("},
	{rx.MustCompile(`\s*\/\s*\)`, 0), ")"},
	{rx.MustCompile(`[\[\(]\s*[\)\]]`, 0), ""},
	{rx.MustCompile(`\s+\+(?:\s+\+)+\s+`, 0), " + "},
}

var ruSpaces = rx.MustCompile(`\s+`, 0)

// ruTitleOptions are the settings of the indexer about the names.
type ruTitleOptions struct {
	stripCyrillic, addRus             bool
	moveFirstTagsToEnd, moveTagsToEnd bool
}

// ruTitle rewrites a name (RuTrackerTitleParser.Parse).
func ruTitle(title string, categories []int, o ruTitleOptions) string {
	title = ruDashes.ReplaceAllString(title, "-")
	title = ru4K.ReplaceAllString(title, "$1") // the quality written twice

	tv := slices.ContainsFunc(categories, func(c int) bool { return c/1000 == catTV/1000 })
	movie := slices.ContainsFunc(categories, func(c int) bool { return c/1000 == catMovies/1000 })
	if tv {
		for _, r := range ruTVRules {
			title = r.re.ReplaceAllString(title, r.repl)
		}
	} else if movie {
		// Radarr reads "Blu-ray Disc" as Bluray-1080p instead of BR-DISK
		title = ruBluRayDisc.ReplaceAllString(title, "BR-DISK")
	}
	if tv || movie {
		// The name of the director, after the titles: Ирландец / The Irishman
		// (Мартин Скорсезе / Martin Scorsese) [2019, США, WEB-DL 1080p]
		title = ruDirector.ReplaceAllString(title, "")
		title = ruVoiceOver.ReplaceAllString(title, "") // VO, MVO and DVO
		title = ruR5.ReplaceAllString(title, "$1")
		title = ruSub.ReplaceAllString(title, "")
		// Prowlarr adds RUS whether or not the name has it: in its test, "\b"
		// is a backspace, not the edge of a word.
		if o.addRus {
			title += " RUS"
		}
	}
	if o.stripCyrillic {
		title = strings.Trim(ruStripCyrillic.ReplaceAllString(title, ""), " -")
	}
	if o.moveTagsToEnd {
		title = ruMoveTags(title)
	} else if o.moveFirstTagsToEnd {
		title = ruMoveFirstTags(title)
	}
	for _, r := range ruLastRules {
		title = r.re.ReplaceAllString(title, r.repl)
	}
	title = strings.Trim(title, ` &,.!?+-_|/\:`)
	return strings.TrimSpace(ruSpaces.ReplaceAllString(title, " "))
}

// ruTag is a part of a name between brackets, and where it starts.
type ruTag struct {
	at   int
	text []rune
}

// ruTags finds the parts of a name between two brackets, those inside
// them included in the part. It stands for the FindTagsInTitles
// expressions, whose balancing groups internal/rx does not have: an
// opening bracket never closed is passed over.
func ruTags(s []rune, opening, closing rune) []ruTag {
	var out []ruTag
	for i := 0; i < len(s); i++ {
		if s[i] != opening {
			continue
		}
		depth := 0
		for j := i; j < len(s); j++ {
			switch s[j] {
			case opening:
				depth++
			case closing:
				depth--
			}
			if depth == 0 {
				out = append(out, ruTag{i, s[i : j+1]})
				i = j
				break
			}
		}
	}
	return out
}

var ruBrackets = [][2]rune{{'(', ')'}, {'[', ']'}}

// ruMoveTags puts every tag at the end (MoveAllTagsToEndOfReleaseTitle).
func ruMoveTags(input string) string {
	output := input
	for _, b := range ruBrackets {
		for _, tag := range ruTags([]rune(input), b[0], b[1]) {
			text := string(tag.text)
			output = strings.TrimSpace(strings.ReplaceAll(output, text, "") + " " + text)
		}
	}
	return strings.TrimSpace(output)
}

// ruMoveFirstTags puts the tags the name starts with at its end
// (MoveFirstTagsToEndOfReleaseTitle).
func ruMoveFirstTags(input string) string {
	output := input
	for _, b := range ruBrackets {
		expected := 0
		for _, tag := range ruTags([]rune(output), b[0], b[1]) {
			if tag.at > expected {
				if now := []rune(output); strings.TrimSpace(string(now[expected:min(tag.at, len(now))])) != "" {
					break
				}
				expected = tag.at
			}
			text := string(tag.text)
			output = strings.TrimSpace(strings.Replace(output, text, "", 1) + " " + text)
			expected += len(tag.text)
		}
	}
	return strings.TrimSpace(output)
}
