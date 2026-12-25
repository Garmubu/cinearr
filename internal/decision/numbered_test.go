package decision

import (
	"testing"

	"cinearr/internal/model"
)

// anime has 25 episodes in its first season, 12 in the second and 22 in the
// third one: S03E05 is the episode 42.
func anime() model.Series {
	s := model.Series{TmdbID: 1429, Title: "L'Attaque des Titans", OriginalTitle: "進撃の巨人", EnglishTitle: "Attack on Titan", RomajiTitle: "Shingeki no Kyojin",
		AlternativeTitles: []string{"Attack on Titan", "Shingeki no Kyojin", "AoT", "Shingeki no Kyojin Season 3", "Attack on Titan 2nd Season"},
		Year:              2013, Runtime: 24, OriginalLanguage: "ja", Countries: []string{"JP"}, GenreIDs: []int{16, 10759}}
	for n, count := range []int{3, 25, 12, 22} {
		se := model.Season{Number: n}
		for e := 1; e <= count; e++ {
			se.Episodes = append(se.Episodes, model.Episode{Season: n, Number: e, AirDate: "2013-04-07"})
		}
		s.Seasons = append(s.Seasons, se)
	}
	return s
}

func TestEvaluateNumbered(t *testing.T) {
	p := DefaultProfile()
	p.RequiredLanguages = nil
	evaluate := func(s model.Series, k model.EpisodeKey, title string) Decision {
		return EvaluateEpisodes([]model.Release{rel(title, 1)}, p, EpisodeContext{Series: s, Wanted: []model.EpisodeKey{k}, Searched: k})[0]
	}
	key := func(season, episode int) model.EpisodeKey { return model.EpisodeKey{Season: season, Episode: episode} }
	soap := anime()
	soap.Title, soap.OriginalTitle, soap.EnglishTitle, soap.RomajiTitle, soap.AlternativeTitles = "Plus belle la vie", "Plus belle la vie", "", "", nil
	soap.OriginalLanguage, soap.Countries, soap.GenreIDs = "fr", []string{"FR"}, []int{10766}
	classic := soap
	classic.GenreIDs = []int{18}

	for _, c := range []struct {
		s     model.Series
		k     model.EpisodeKey
		title string
		label string // empty: refused
	}{
		{anime(), key(3, 5), "[Group] Shingeki no Kyojin - 42 (1080p)", "S03E05"},
		{anime(), key(3, 4), "[Group] Shingeki no Kyojin - 42 (1080p)", ""},
		{anime(), key(3, 5), "[Group] AoT - 42 (1080p)", "S03E05"},
		{anime(), key(3, 5), "[Group] Shingeki no Kyojin S3 - 05 (1080p)", "S03E05"},
		{anime(), key(3, 5), "[Group] Shingeki no Kyojin S2 - 05 (1080p)", ""},
		{anime(), key(2, 5), "[Group] Shingeki no Kyojin S2 - 05 (1080p)", "S02E05"},
		{anime(), key(4, 5), "[Group] Shingeki no Kyojin S2 - 05 (1080p)", ""}, // not a pack of the seasons 2 to 5
		{anime(), key(3, 5), "Shingeki.no.Kyojin.S03E05.1080p.WEB.H264-GRP", "S03E05"},
		{anime(), key(3, 5), "Shingeki no Kyojin S02E17 - 42 (1080p)", ""}, // the season comes first
		{anime(), key(1, 5), "[Group] Shingeki no Kyojin - 05 (1080p)", "S01E05"},
		{anime(), key(3, 5), "[Group] Shingeki no Kyojin - 05 (1080p)", ""},
		// the title of a season: its numbers start again, 5 is S02E05
		{anime(), key(1, 5), "[Group] Attack on Titan 2nd Season - 05 (1080p)", ""},
		{soap, key(3, 5), "Plus belle la vie 42 FRENCH 720p WEB", "S03E05"},
		{soap, key(3, 5), "Plus.belle.la.vie.E0042.FRENCH.720p.WEB", "S03E05"},
		{soap, key(3, 6), "Plus belle la vie 42 FRENCH 720p WEB", ""},
		// nothing changes for the other series
		{classic, key(3, 5), "Plus belle la vie 42 FRENCH 720p WEB", ""},
		{classic, key(2, 5), "Plus belle la vie S2 - 05 (1080p)", ""},
	} {
		d := evaluate(c.s, c.k, c.title)
		label := ""
		if d.Approved {
			label = d.Label
			if len(d.Covered) != 1 || d.Covered[0] != c.k {
				t.Errorf("%s: covers %v", c.title, d.Covered)
			}
		}
		if label != c.label {
			t.Errorf("%s, for %v: %q %v, want %q", c.title, c.k, label, d.Rejections, c.label)
		}
	}

	// a real pack is still one
	ctx := EpisodeContext{Series: anime()}
	for _, se := range ctx.Series.Seasons[1:] {
		for _, e := range se.Episodes {
			ctx.Wanted = append(ctx.Wanted, key(se.Number, e.Number))
		}
	}
	if d := EvaluateEpisodes([]model.Release{rel("Shingeki no Kyojin S01-S03 1080p BluRay", 60)}, p, ctx)[0]; !d.Approved || len(d.Covered) != 59 {
		t.Errorf("pack: %d episodes, %v", len(d.Covered), d.Rejections)
	}
	// and the search of a season does not take a number for an episode
	if d := EvaluateEpisodes([]model.Release{rel("[Group] Shingeki no Kyojin - 42 (1080p)", 1)}, p, ctx)[0]; d.Approved {
		t.Error("number accepted by the search of a season")
	}
}
