package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"cinearr/internal/decision"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/store"
	"cinearr/internal/subtitles"
)

// A video needs no subtitles in a language when it is in the original
// version of its film and that version is in the language; a dubbing in the
// language does not count.
func TestOriginalInLanguage(t *testing.T) {
	cases := []struct {
		langs    []string
		original string
		lang     string
		want     bool
	}{
		{[]string{"French"}, "fr", "fr", true},              // FRENCH release of a French film
		{[]string{"French", "Original"}, "fr", "fr", true},  // untagged or MULTi
		{[]string{"Original"}, "FR", "fr", true},            // codes in any case
		{[]string{"Portuguese"}, "pt", "pt-br", true},       // a regional variant reads the language
		{[]string{"English"}, "fr", "fr", false},            // English dubbing of a French film
		{[]string{"French", "Original"}, "en", "fr", false}, // MULTi of an English film: watched in English
		{[]string{"French"}, "en", "fr", false},             // French dubbing of an English film
		{[]string{"English"}, "en", "fr", false},            // English film for a French reader
		{[]string{"Unknown"}, "fr", "fr", false},            // languages not known
		{nil, "fr", "fr", false},                            // no release languages (file found by the scan)
		{[]string{"French"}, "", "fr", false},               // original language not known
		{[]string{"French"}, "fr", "", false},               // no subtitle language
	}
	for _, c := range cases {
		if got := originalInLanguage(c.langs, c.original, c.lang); got != c.want {
			t.Errorf("%v %q %q: %v, want %v", c.langs, c.original, c.lang, got, c.want)
		}
	}

	// with the languages read in the name of a release: an American film needs
	// subtitles in French whatever its version, and none in English in its own
	for tag, inEnglish := range map[string]bool{"": true, "VO.": true, "ENGLISH.": true, "VOSTFR.": true, "MULTi.": true, "VFF.": false, "TRUEFRENCH.": false} {
		title := "Jackie.Brown.1997." + tag + "1080p.BluRay.x264-GRP"
		langs := decision.EffectiveLanguages(title, parser.ParseMovieTitle(title, false).Languages, decision.DefaultProfile(), "en")
		if originalInLanguage(langs, "en", "fr") || originalInLanguage(langs, "en", "en") != inEnglish {
			t.Errorf("%s: %v", title, langs)
		}
	}
}

// The automatic subtitles of a film or an episode in its original version,
// in the first subtitle language, are not searched (the history says why),
// unless the subtitles for the deaf and hard of hearing are wanted; the
// other films are searched as before.
func TestAutoSubtitlesOwnLanguage(t *testing.T) {
	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/subtitles") {
			searches.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	a := testApp(t)
	set := a.Store.Settings()
	set.Subtitles = fakeSubtitles(srv.URL)
	if err := a.Store.SaveSettings(set); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	film := func(id int, original string, langs ...string) {
		p := filepath.Join(dir, original+string(rune('0'+id))+".mkv")
		write(t, p, []byte("video"))
		if err := a.Store.PutMovie(model.Movie{TmdbID: id, Title: "Film", OriginalLanguage: original, Status: model.StatusAvailable,
			File: &model.MovieFile{Path: p, Languages: langs, TracksRead: true}}); err != nil {
			t.Fatal(err)
		}
	}
	film(1, "fr", "French")
	film(2, "en", "English")
	film(3, "fr", "English")
	ep := filepath.Join(dir, "Serie.S01E01.mkv")
	write(t, ep, []byte("video"))
	if err := a.Store.PutSeries(model.Series{TmdbID: 4, Title: "Serie", OriginalLanguage: "fr", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, File: &model.MovieFile{Path: ep, Languages: []string{"French", "Original"}, TracksRead: true}}}}}}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	run := func(r Ref, wantSearch bool) {
		t.Helper()
		before := searches.Load()
		if err := a.AutoSubtitles(ctx, r); err != nil {
			t.Fatalf("%s: %v", r, err)
		}
		if searched := searches.Load() > before; searched != wantSearch {
			t.Errorf("%s: searched %v, want %v", r, searched, wantSearch)
		}
	}
	run(MovieRef(1), false)
	run(EpisodeRef(4, 1, 1), false)
	run(MovieRef(2), true) // English film
	run(MovieRef(3), true) // English dubbing of a French film
	skipped := 0
	for _, e := range a.Store.History() {
		if strings.Contains(e.Message, "in your language (FR)") {
			skipped++
		}
	}
	if skipped != 2 {
		t.Errorf("history: %d entries for the subtitles not downloaded, want 2", skipped)
	}

	set = a.Store.Settings()
	set.Subtitles.HearingImpaired = true
	if err := a.Store.SaveSettings(set); err != nil {
		t.Fatal(err)
	}
	run(MovieRef(1), true)
}

// fakeSubtitles are subtitle settings with one OpenSubtitles-compatible
// service at base, French then English.
func fakeSubtitles(base string) store.SubtitleSettings {
	return store.SubtitleSettings{Auto: true, Languages: []string{"fr", "en"}, MinPercent: 50, Providers: []subtitles.Config{
		{ID: "custom-api", Enabled: true, Settings: map[string]string{"name": "Fake", "url": base + "/api/v1/", "apiKey": "k"}}}}
}
