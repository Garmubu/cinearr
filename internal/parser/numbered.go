package parser

// The names of the animes and the soaps, which often give the number of the
// episode since the first one ("Title - 42") or put it after a dash ("Title
// S2 - 05"). They are only read for the series known to be so, and a number
// is only compared with the one searched: see decision.ReadEpisode.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	// "S2 - 05" or "Season 2 - 05": ParseEpisodeTitle reads the seasons 2 to 5
	seasonDashRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])` + seasonWord + `[ ._-]?(\d{1,2})[ ._]+[-–][ ._]+(\d{1,4})`)
	// what may follow a number: a version, then the end of the word
	afterNumberRe = regexp.MustCompile(`^(?:v\d)?(?:[^\pL\pN]|$)`)
	// the end of a range ("01-12", "01 ~ 12") or a decimal ("42.5")
	rangeEndRe = regexp.MustCompile(`^(?:v\d)?[ ._]*[-–~][ ._]*(\d{1,4})(?:v\d)?(?:[^\pL\pN]|$)`)
	decimalRe  = regexp.MustCompile(`^\.\d(?:\D|$)`)
	numberRe   = regexp.MustCompile(`\d+`)
	// what may stand between the title and the number
	beforeNumberRe = regexp.MustCompile(`(?i)(?:^|[ ._\-–(\[#])(?:(?:E|Ep|Episode|[ÉE]pisode|Episodio|Folge)[ ._]?)?$`)
	numberMarkRe   = regexp.MustCompile(`(?i)(?:[-–#][ ._]*|(?:^|[^\pL\pN])(?:E|Ep|Episode|[ÉE]pisode|Episodio|Folge)[ ._]?)$`)
)

// ParseSeasonDash reads "Title S2 - 05", or several episodes "Title S2 - 01 ~
// 12". It returns nil for any other name, "Title S01-S03" among them.
func ParseSeasonDash(title string) *ParsedEpisode {
	name := cleanEpisodeName(title)
	loc := seasonDashRe.FindStringSubmatchIndex(name)
	if loc == nil {
		return nil
	}
	p := &ParsedEpisode{}
	p.Season, _ = strconv.Atoi(name[loc[2]:loc[3]])
	first, _ := strconv.Atoi(name[loc[4]:loc[5]])
	last, rest := first, name[loc[5]:]
	if m := rangeEndRe.FindStringSubmatch(rest); m != nil {
		if last, _ = strconv.Atoi(m[1]); last <= first || last-first > 100 {
			return nil
		}
	} else if !afterNumberRe.MatchString(rest) || decimalRe.MatchString(rest) {
		return nil
	}
	for e := first; e <= last; e++ {
		p.Episodes = append(p.Episodes, e)
	}
	return p.describe(title, name[:loc[0]])
}

// ParseEpisodeNumber reads a name without a season as the episode of the
// season given, when the number that follows one of the titles is exactly
// number: "Title - 42", "Title 042", "Title E42". It returns nil for any
// other name, for several episodes, for a resolution (1080p) and, without a
// dash or an E before it, for a number that may be a year.
func ParseEpisodeNumber(title string, titles []string, season, episode, number int) *ParsedEpisode {
	name := cleanEpisodeName(title)
	for _, loc := range numberRe.FindAllStringIndex(name, -1) {
		if n, err := strconv.Atoi(name[loc[0]:loc[1]]); err != nil || n != number {
			continue
		}
		before, rest := name[:loc[0]], name[loc[1]:]
		if !beforeNumberRe.MatchString(before) || !afterNumberRe.MatchString(rest) || rangeEndRe.MatchString(rest) || decimalRe.MatchString(rest) {
			continue
		}
		marked := numberMarkRe.MatchString(before)
		if !marked && number >= 1900 && number <= time.Now().Year()+1 {
			continue
		}
		before = strings.TrimRight(numberMarkRe.ReplaceAllString(before, ""), " ._-–([#")
		p := (&ParsedEpisode{Season: season, Episodes: []int{episode}}).describe(title, before)
		if p != nil && slices.ContainsFunc(titles, func(t string) bool { return t != "" && CleanSeriesTitle(t) == CleanSeriesTitle(p.SeriesTitle) }) {
			return p
		}
	}
	return nil
}
