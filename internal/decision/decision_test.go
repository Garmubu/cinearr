package decision

import (
	"slices"
	"testing"

	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
)

func TestEvaluate(t *testing.T) {
	movie := model.Movie{TmdbID: 27205, ImdbID: "tt1375666", Title: "Inception", OriginalTitle: "Inception", Year: 2010, Runtime: 148}
	rel := func(title string, size int64, seeds int) model.Release {
		return model.Release{Title: title, Size: size, Seeders: seeds, DownloadURL: "http://x/" + title, Indexer: "t"}
	}
	rs := []model.Release{
		rel("Inception.2010.MULTi.1080p.BluRay.x264-QTZ", 9<<30, 200),
		rel("Inception.2010.720p.WEB-DL.x264-ABC", 3<<30, 500),
		rel("Inception.2010.1080p.BluRay.x264-FAKE", 300<<20, 900),
		rel("Inception.2010.HDCAM.x264", 1<<30, 50),
		rel("Interstellar.2014.1080p.BluRay.x264-AAA", 9<<30, 50),
		rel("Inception.2010.1080p.WEBRip.x264.exe", 2<<30, 50),
		rel("Inception.2010.1080p.BluRay.x264-NOSEED", 9<<30, 0),
	}
	ds := Evaluate(rs, DefaultProfile(), Context{Movie: movie})
	if !ds[0].Approved || ds[0].Release.Title != rs[0].Title {
		t.Fatalf("best = %s %v", ds[0].Release.Title, ds[0].Rejections)
	}
	approved := 0
	for _, d := range ds {
		if d.Approved {
			approved++
		}
	}
	if approved != 2 {
		for _, d := range ds {
			t.Logf("%v %s %v", d.Approved, d.Release.Title, d.Rejections)
		}
		t.Fatalf("approved %d, want 2", approved)
	}
	// an existing Bluray-1080p (the cutoff) blocks further grabs
	movie.File = &model.MovieFile{QualityID: quality.Bluray1080p.ID, QualityName: "Bluray-1080p"}
	for _, d := range Evaluate(rs, DefaultProfile(), Context{Movie: movie}) {
		if d.Approved {
			t.Fatalf("%s approved although cutoff reached", d.Release.Title)
		}
	}
}

// The MULTi tag is found between any separators, and its points and the
// languages always agree (Jackie Brown, French profile).
func TestMultiTagAndScore(t *testing.T) {
	movie := model.Movie{TmdbID: 184, Title: "Jackie Brown", OriginalTitle: "Jackie Brown", Year: 1997, Runtime: 154, OriginalLanguage: "en"}
	cases := []struct {
		title string
		score int
		langs string
	}{
		{"Jackie.Brown.1997.MULTi.VF2.1080p.BluRay.x264-GRP", 30, "French, Original"},
		{"Jackie Brown 1997 [MULTi] 1080p BluRay x264", 30, "French, Original"},
		{"Jackie Brown 1997 1080p BluRay x264 MULTi-GRP", 30, "French, Original"},
		{"Jackie Brown (1997) [1080p] [MULTI] x265", 30, "French, Original"},
		{"MULTi.Jackie.Brown.1997.1080p.BluRay.x264", 30, "French, Original"},
		// no language tag: the original language of the film
		{"Jackie.Brown.1997.1080p.BluRay.x264-GRP", 0, "English, Original"},
		// "multi" inside a word is not the tag
		{"Jackie.Brown.1997.Multiverse.1080p.BluRay.x264-GRP", 0, "English, Original"},
	}
	for _, c := range cases {
		r := model.Release{Title: c.title, Size: 10 << 30, Seeders: 10, DownloadURL: "http://x/1", Indexer: "t"}
		d := Evaluate([]model.Release{r}, DefaultProfile(), Context{Movie: movie})[0]
		if d.PreferenceScore != c.score || joinLangs(d.Languages) != c.langs {
			t.Errorf("%s: preference points %d languages %q, want %d %q", c.title, d.PreferenceScore, joinLangs(d.Languages), c.score, c.langs)
		}
	}
}

// A release without any language tag is in the original language of the
// title; without it, the language stays unknown.
func TestOriginalLanguage(t *testing.T) {
	p := DefaultProfile()
	for _, c := range []struct{ original, want string }{{"en", "English, Original"}, {"fr", "French, Original"}, {"", "Unknown"}, {"xx", "Unknown"}} {
		if got := joinLangs(EffectiveLanguages("Film.2020.1080p.BluRay.x264-GRP", []string{"Unknown"}, p, c.original)); got != c.want {
			t.Errorf("original %q: %q, want %q", c.original, got, c.want)
		}
	}
	// a tagged release keeps its own languages
	if got := joinLangs(EffectiveLanguages("Film.2020.FRENCH.1080p.BluRay.x264-GRP", []string{"French"}, p, "en")); got != "French" {
		t.Errorf("tagged release: %q", got)
	}
}

func joinLangs(l []string) string {
	out := ""
	for i, x := range l {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

// Each part of the score, on a French profile (default qualities from
// HDTV-720p to Bluray-1080p).
func TestScoreParts(t *testing.T) {
	movie := model.Movie{TmdbID: 184, Title: "Jackie Brown", Year: 1997, Runtime: 154, OriginalLanguage: "en"}
	eval := func(title string, seeds int, private bool) Decision {
		r := model.Release{Title: title, Size: 10 << 30, Seeders: seeds, DownloadURL: "http://x/1", Indexer: "t", Private: private}
		return Evaluate([]model.Release{r}, DefaultProfile(), Context{Movie: movie})[0]
	}
	p := DefaultProfile()
	bluray1080 := slices.Index(p.Allowed, quality.Bluray1080p.ID) + 1
	cases := []struct {
		title   string
		seeds   int
		private bool
		want    ScoreParts
	}{
		{"Jackie.Brown.1997.1080p.BluRay.x264-GRP", 1, false, ScoreParts{Quality: 50 * bluray1080}},
		{"Jackie.Brown.1997.1080p.BluRay.x264-GRP", 10, false, ScoreParts{Quality: 50 * bluray1080, Seeds: 2}},
		{"Jackie.Brown.1997.1080p.BluRay.x264-GRP", 1000, false, ScoreParts{Quality: 50 * bluray1080, Seeds: 6}},
		{"Jackie.Brown.1997.PROPER.1080p.BluRay.x264-GRP", 3, false, ScoreParts{Quality: 50 * bluray1080, Revision: 40}},
		{"Jackie.Brown.1997.MULTi.VFF.1080p.BluRay.x264-GRP", 100, true,
			ScoreParts{Quality: 50 * bluray1080, Languages: 20, Terms: 15, Freeleech: 1, Seeds: 4}},
		{"Jackie.Brown.1997.HDCAM.x264-GRP", 100, false, ScoreParts{Seeds: 4}}, // not allowed: no quality points
	}
	for _, c := range cases {
		d := eval(c.title, c.seeds, c.private)
		if d.ScoreParts != c.want {
			t.Errorf("%s (%d seeds): parts %+v, want %+v", c.title, c.seeds, d.ScoreParts, c.want)
		}
		w := c.want
		if sum := w.Quality + w.Revision + w.Languages + w.Terms + w.Freeleech + w.Seeds; d.Score != sum || d.PreferenceScore != w.Languages+w.Terms+w.Freeleech {
			t.Errorf("%s: score %d (preferences %d), want %d", c.title, d.Score, d.PreferenceScore, sum)
		}
	}
}

// The order of Sort follows the score among the accepted releases, and a
// Bluray-1080p in the original version with many seeds beats a WEB-DL
// 720p MULTi.
func TestSortFollowsScore(t *testing.T) {
	movie := model.Movie{TmdbID: 184, Title: "Jackie Brown", Year: 1997, Runtime: 154, OriginalLanguage: "en"}
	rel := func(title string, seeds int) model.Release {
		return model.Release{Title: title, Size: 9 << 30, Seeders: seeds, DownloadURL: "http://x/" + title, Indexer: "t"}
	}
	ds := Evaluate([]model.Release{
		rel("Jackie.Brown.1997.MULTi.720p.WEB-DL.x264-GRP", 50),
		rel("Jackie.Brown.1997.1080p.BluRay.x264-GRP", 900),
		rel("Jackie.Brown.1997.REPACK.1080p.WEB-DL.x264-GRP", 5),
		rel("Jackie.Brown.1997.MULTi.1080p.BluRay.x264-QTZ", 30),
		rel("Jackie.Brown.1997.720p.HDTV.x264-GRP", 3000),
		rel("Jackie.Brown.1997.HDCAM.x264-GRP", 5000), // refused
	}, DefaultProfile(), Context{Movie: movie})
	last := 1 << 30
	refused := false
	for _, d := range ds {
		if !d.Approved {
			refused = true
			continue
		}
		if refused {
			t.Fatalf("accepted release after a refused one: %s", d.Release.Title)
		}
		if d.Score > last {
			t.Errorf("score not decreasing: %s %d after %d", d.Release.Title, d.Score, last)
		}
		last = d.Score
	}
	score := map[string]int{}
	for _, d := range ds {
		score[d.Release.Title] = d.Score
	}
	vo, multi := score["Jackie.Brown.1997.1080p.BluRay.x264-GRP"], score["Jackie.Brown.1997.MULTi.720p.WEB-DL.x264-GRP"]
	if vo < multi+50 {
		t.Errorf("Bluray-1080p VO %d not clearly above WEB-DL-720p MULTi %d", vo, multi)
	}
	if ds[0].Release.Title != "Jackie.Brown.1997.MULTi.1080p.BluRay.x264-QTZ" {
		t.Errorf("best = %s", ds[0].Release.Title)
	}
}

// The releases that the manual search shows only on demand, those of another
// title or with a name that cannot be read, are never approved (the automatic
// search takes approved releases only) and always say why.
func TestDiscardedReleases(t *testing.T) {
	p := DefaultProfile()
	p.RequiredLanguages, p.AntiFakeMinSize = nil, false
	check := func(ds []Decision, good string) {
		t.Helper()
		for _, d := range ds {
			if ok := d.Release.Title == good; d.TitleMatched != ok || d.Approved != ok || (len(d.Rejections) == 0) != ok {
				t.Errorf("%s: title matched %v, approved %v, %v", d.Release.Title, d.TitleMatched, d.Approved, d.Rejections)
			}
		}
	}
	movie := model.Movie{TmdbID: 9430, Title: "Go", OriginalTitle: "Go", Year: 1999, Runtime: 102}
	check(Evaluate([]model.Release{rel("Go.1999.1080p.BluRay.x264-GRP", 8), rel("Go.West.1940.1080p.BluRay.x264-GRP", 8), rel("Go FRENCH DVDRip", 8)}, p,
		Context{Movie: movie}), "Go.1999.1080p.BluRay.x264-GRP")
	check(EvaluateEpisodes([]model.Release{rel("Twin.Peaks.S02E01.1080p.BluRay.x264-GRP", 2), rel("Fargo.S02E01.1080p.BluRay.x264-GRP", 2), rel("Twin Peaks - Episode 8 VOSTFR", 2)}, p,
		EpisodeContext{Series: twinPeaks(), Wanted: []model.EpisodeKey{{Season: 2, Episode: 1}}}), "Twin.Peaks.S02E01.1080p.BluRay.x264-GRP")
}

// originalProfile is the French profile once "Original version" is chosen in the
// settings.
func originalProfile() Profile {
	p := DefaultProfile()
	p.PreferredLanguages = []string{"Original"}
	p.Preferred = []PreferredTerm{{Term: HDRTerm, Score: 2}}
	return p
}

// TestHDRTerm: every way to write HDR in the name of a release.
func TestHDRTerm(t *testing.T) {
	for tags, want := range map[string]bool{"HDR": true, "HDR10": true, "HDR10+": true, "HDR10Plus": true, "HDR10P": true, "hdr10plus": true, "DV.HDR": true, "HDR.DV": true, "HDR 10": true,
		"SDR": false, "HDRip": false, "UHDRip": false, "HDTV": false, "DV": false, "HDR1": false} {
		if got := termMatches(HDRTerm, "Dune.2021.2160p.WEB-DL."+tags+".HEVC-GRP"); got != want {
			t.Errorf("%s: %v", tags, got)
		}
	}
}

// The points of the languages of a release and of the terms that go with them, with
// the version preferred: in French (what they were before the choice, VO aside), or
// the original one. The same for a film and for a series.
func TestPreferredVersion(t *testing.T) {
	cases := []struct {
		tag              string
		french, original int
		langs            string // of an American title
	}{
		{"", 0, 20, "English, Original"},
		{"ENGLISH.", 0, 20, "English, Original"},
		{"VO.", 0, 20, "English, Original"}, // 20 in French before: Radarr reads it as French
		{"VOSTFR.", 0, 20, "English, Original"},
		{"SUBFRENCH.", 0, 20, "English, Original"},
		{"MULTi.", 30, 20, "French, Original"},
		{"MULTi.VFF.", 35, 20, "French, Original"},
		{"MULTi.VO.", 30, 20, "French, Original, English"},
		{"VFF.", 25, 0, "French"},
		{"VFQ.", 20, 0, "French"},
		{"TRUEFRENCH.", 20, 0, "French"},
		{"FRENCH.", 20, 0, "French"},
		{"VF.VO.", 20, 20, "French, English, Original"},
		{"GERMAN.", 0, 0, "German"},
		{"HDR10.", 2, 22, "English, Original"},
	}
	movie := model.Movie{TmdbID: 184, Title: "Jackie Brown", Year: 1997, Runtime: 154, OriginalLanguage: "en"}
	series := twinPeaks()
	series.OriginalLanguage = "en"
	eval := func(p Profile, tag string, episode bool) Decision {
		r := model.Release{Title: "Jackie.Brown.1997." + tag + "1080p.BluRay.x264-GRP", Size: 10 << 30, Seeders: 10, DownloadURL: "http://x/1", Indexer: "t"}
		if !episode {
			return Evaluate([]model.Release{r}, p, Context{Movie: movie})[0]
		}
		r.Title = "Twin.Peaks.S02E01." + tag + "1080p.BluRay.x264-GRP"
		return EvaluateEpisodes([]model.Release{r}, p, EpisodeContext{Series: series, Wanted: []model.EpisodeKey{{Season: 2, Episode: 1}}})[0]
	}
	for _, c := range cases {
		for _, episode := range []bool{false, true} {
			f, o := eval(DefaultProfile(), c.tag, episode), eval(originalProfile(), c.tag, episode)
			if f.PreferenceScore != c.french || o.PreferenceScore != c.original || joinLangs(f.Languages) != c.langs {
				t.Errorf("%q (episode %v): %d in French, %d original, %q; want %d, %d, %q", c.tag, episode,
					f.PreferenceScore, o.PreferenceScore, joinLangs(f.Languages), c.french, c.original, c.langs)
			}
		}
	}

	// the quality comes first: the French version in 1080p before the original one in 720p
	list := []model.Release{
		{Title: "Jackie.Brown.1997.VO.720p.BluRay.x264-GRP", Size: 5 << 30, Seeders: 900, DownloadURL: "http://x/1"},
		{Title: "Jackie.Brown.1997.VFF.1080p.BluRay.x264-GRP", Size: 10 << 30, Seeders: 2, DownloadURL: "http://x/2"}}
	if d := Evaluate(list, originalProfile(), Context{Movie: movie})[0]; d.Release.DownloadURL != "http://x/2" {
		t.Errorf("first: %s", d.Release.Title)
	}
}

// The original version is recognised in every language, and VO tells nothing else.
func TestOriginalVersion(t *testing.T) {
	for _, c := range []struct{ title, original, want string }{
		{"Film.2020.FRENCH.1080p.WEB.x264-GRP", "fr", "French, Original"},
		{"Film.2020.VFF.1080p.WEB.x264-GRP", "fr", "French, Original"},
		{"Film.2020.VO.1080p.WEB.x264-GRP", "fr", "French, Original"},
		{"Film.2020.ENGLISH.1080p.WEB.x264-GRP", "fr", "English"},
		{"Film 2020 [VO] 1080p WEB", "ja", "Japanese, Original"},
		{"Film_2020_VO_1080p", "ja", "Japanese, Original"},
		{"Film.2020.VO.1080p.WEB.x264-GRP", "", "Original"},
		{"Volcano.2020.1080p.WEB.x264-GRP", "", "Unknown"},
		// the word French of the title is not the language of the release
		{"French.Kiss.1995.VO.1080p.WEB.x264-GRP", "en", "English, Original"},
	} {
		m := parser.ParseMovieTitle(c.title, false)
		if m == nil {
			t.Fatalf("%s not read", c.title)
		}
		if got := joinLangs(EffectiveLanguages(c.title, m.Languages, DefaultProfile(), c.original)); got != c.want {
			t.Errorf("%s (%s): %q, want %q", c.title, c.original, got, c.want)
		}
	}
}
