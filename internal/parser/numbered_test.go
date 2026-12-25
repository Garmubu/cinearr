package parser

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestParseSeasonDash(t *testing.T) {
	for in, want := range map[string]string{
		"[SubsPlease] Spy x Family S2 - 05 (1080p) [ABCD1234].mkv": "Spy x Family 2 [5]",
		"[SubsPlease] Spy x Family S2 - 05v2 (1080p)":              "Spy x Family 2 [5]",
		"Spy.x.Family.S02.-.05.1080p.WEB":                          "Spy x Family 2 [5]",
		"[Group] Title Season 3 - 12 [1080p]":                      "Title 3 [12]",
		"[Group] Title S2 - 05 - 1080p":                            "Title 2 [5]",
		"[Group] Title S1 - 01 ~ 03 (BD 1080p)":                    "Title 1 [1 2 3]",
		"[Group] Title S2 - 05.5 (1080p)":                          "", // a recap
		"[Group] Title S2 - 1080p":                                 "",
		"Title S01-S03 1080p":                                      "",
		"Title S01 - S03 1080p":                                    "",
		"Title S01-03 1080p":                                       "",
		"Title S02E05 1080p":                                       "",
		"[Group] Title - 05 (1080p)":                               "",
		"Title - S02 - 1080p":                                      "",
	} {
		got := ""
		if p := ParseSeasonDash(in); p != nil {
			got = fmt.Sprintf("%s %d %v", p.SeriesTitle, p.Season, p.Episodes)
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	p := ParseSeasonDash("[SubsPlease] Spy x Family S2 - 05 (1080p) [ABCD1234].mkv")
	if p.Quality.Quality.Resolution != 1080 || p.FullSeason || !p.Covers(2, 5) || p.Covers(3, 5) {
		t.Errorf("%+v", p)
	}
	// the reading of the other series does not change: seasons 2 to 5
	if p := ParseEpisodeTitle("[SubsPlease] Spy x Family S2 - 05 (1080p)"); p == nil || !slices.Equal(p.Seasons, []int{2, 3, 4, 5}) {
		t.Errorf("%+v", p)
	}
}

func TestParseEpisodeNumber(t *testing.T) {
	titles := []string{"L'Attaque des Titans", "Attack on Titan", "進撃の巨人", "Shingeki no Kyojin", "Mob Psycho 100", "86", "Plus belle la vie"}
	year := time.Now().Year()
	for _, c := range []struct {
		in     string
		number int
		title  string // empty: not this episode
	}{
		{"[Group] Shingeki no Kyojin - 42 (1080p) [ABCD1234].mkv", 42, "Shingeki no Kyojin"},
		{"[Group] Shingeki no Kyojin - 42 (1080p)", 41, ""},
		{"[Group] Shingeki no Kyojin - 42 (1080p)", 1080, ""},
		{"[Group] Shingeki no Kyojin - 042v2 [720p]", 42, "Shingeki no Kyojin"},
		{"[Group] Shingeki no Kyojin - 05 [720p]", 5, "Shingeki no Kyojin"},
		{"L'Attaque des Titans 42 VOSTFR 1080p", 42, "L'Attaque des Titans"},
		{"Plus belle la vie 42 FRENCH", 42, "Plus belle la vie"}, // the e of "vie" is not a mark
		{"Attack.on.Titan.E42.1080p.WEB", 42, "Attack on Titan"},
		{"Attack on Titan Episode 42", 42, "Attack on Titan"},
		{"Attack on Titan (2013) - 42 [1080p]", 42, "Attack on Titan"},
		{"Attack on Titan [42][1080p]", 42, "Attack on Titan"},
		{"Attack on Titan #42", 42, "Attack on Titan"},
		{"進撃の巨人 42 1080p", 42, "進撃の巨人"},
		{"[Group] Mob Psycho 100 - 100 (1080p)", 100, "Mob Psycho 100"},
		{"[Group] Mob Psycho 100 - 05 (1080p)", 100, ""},
		{"[Group] 86 - 05 (1080p)", 5, "86"},
		{"[Group] 86 - 05 (1080p)", 86, ""},
		{"Attack on Titan 1080 HDTV", 1080, "Attack on Titan"},
		// several episodes, a recap, another series or season
		{"[Group] Attack on Titan - 41-42 (1080p)", 42, ""},
		{"[Group] Attack on Titan - 42 ~ 50 (1080p)", 42, ""},
		{"[Group] Attack on Titan - 42.5 (1080p)", 42, ""},
		{"[Group] Attack on Titan Junior High - 42 (1080p)", 42, ""},
		{"[Group] Attack on Titan 2nd Season - 42 (1080p)", 42, ""},
		{"Attack on Titan OVA 42", 42, ""},
		// a year is not an episode, unless a dash or an E says so
		{fmt.Sprintf("Attack on Titan %d 1080p", year), year, ""},
		{fmt.Sprintf("Attack on Titan (%d) 1080p", year), year, ""},
		{fmt.Sprintf("Attack on Titan - %d [1080p]", year), year, "Attack on Titan"},
		{fmt.Sprintf("Attack on Titan E%d 1080p", year), year, "Attack on Titan"},
		{"Attack on Titan 2531 1080p", 2531, "Attack on Titan"},
	} {
		got := ""
		p := ParseEpisodeNumber(c.in, titles, 3, 5, c.number)
		if p != nil {
			got = p.SeriesTitle
			if p.Season != 3 || !slices.Equal(p.Episodes, []int{5}) || p.FullSeason {
				t.Errorf("%q: %+v", c.in, p)
			}
		}
		if got != c.title {
			t.Errorf("%q, episode %d: %q, want %q", c.in, c.number, got, c.title)
		}
	}
}
