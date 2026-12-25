package model

import "testing"

// season makes a season whose episodes go from first to last.
func season(n, first, last int) Season {
	s := Season{Number: n}
	for e := first; e <= last; e++ {
		s.Episodes = append(s.Episodes, Episode{Season: n, Number: e})
	}
	return s
}

func TestEpisodeNumber(t *testing.T) {
	restart := Series{Seasons: []Season{season(0, 1, 5), season(1, 1, 25), season(2, 1, 12), season(3, 1, 22)}}
	follow := Series{Seasons: []Season{season(0, 1, 3), season(1, 1, 61), season(2, 62, 77), season(3, 78, 91)}}
	// a second season in two parts, the second one entered as a season that goes on with its numbers
	parts := Series{Seasons: []Season{season(1, 1, 12), season(2, 1, 12), season(3, 13, 24), season(4, 1, 10)}}
	for _, c := range []struct {
		s    Series
		k    EpisodeKey
		want int
	}{
		{restart, EpisodeKey{Season: 1, Episode: 5}, 5},
		{restart, EpisodeKey{Season: 2, Episode: 1}, 26}, // the specials are not counted
		{restart, EpisodeKey{Season: 3, Episode: 5}, 42},
		{restart, EpisodeKey{Season: 0, Episode: 2}, 0},
		{restart, EpisodeKey{Season: 3, Episode: 40}, 0},
		{restart, EpisodeKey{}, 0},
		{follow, EpisodeKey{Season: 2, Episode: 62}, 62}, // not added twice
		{follow, EpisodeKey{Season: 3, Episode: 80}, 80},
		{parts, EpisodeKey{Season: 3, Episode: 13}, 25},
		{parts, EpisodeKey{Season: 4, Episode: 1}, 37},
	} {
		if got := c.s.EpisodeNumber(c.k); got != c.want {
			t.Errorf("%+v: %d, want %d", c.k, got, c.want)
		}
	}
}

func TestNumbered(t *testing.T) {
	for _, c := range []struct {
		s               Series
		numbered, anime bool
	}{
		{Series{GenreIDs: []int{16, 10759}, OriginalLanguage: "ja", Countries: []string{"JP"}}, true, true},
		{Series{GenreIDs: []int{16}, Countries: []string{"JP"}}, true, true},
		{Series{GenreIDs: []int{16, 35}, OriginalLanguage: "en", Countries: []string{"US"}}, false, false},
		{Series{GenreIDs: []int{18}, OriginalLanguage: "ja", Countries: []string{"JP"}}, false, false}, // not an animation
		{Series{GenreIDs: []int{10766}, OriginalLanguage: "fr", Countries: []string{"FR"}}, true, false},
		{Series{Genres: []string{"Animation", "Soap"}, OriginalLanguage: "ja"}, false, false}, // the names are translated: never read
	} {
		if c.s.Numbered() != c.numbered || c.s.Anime() != c.anime {
			t.Errorf("%+v: numbered %v, anime %v", c.s, c.s.Numbered(), c.s.Anime())
		}
	}
}
