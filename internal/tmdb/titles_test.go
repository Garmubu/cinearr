package tmdb

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Films and series read their other titles the same way, from the fields
// TMDB names differently for each.
func TestTitles(t *testing.T) {
	var film Details
	if err := json.Unmarshal([]byte(`{"title":"La Vie de Jésus","original_title":"La Vie de Jésus","original_language":"fr",
		"alternative_titles":{"titles":[{"title":"The Life of Jesus","iso_3166_1":"US"},{"title":"la vie de jésus","iso_3166_1":"FR"}]},
		"translations":{"translations":[{"iso_639_1":"de","iso_3166_1":"DE","data":{"title":"Das Leben Jesu"}},{"iso_639_1":"en","iso_3166_1":"GB","data":{"title":" "}}]}}`), &film); err != nil {
		t.Fatal(err)
	}
	if got, want := film.AllTitles(), []string{"La Vie de Jésus", "The Life of Jesus", "Das Leben Jesu"}; !reflect.DeepEqual(got, want) {
		t.Errorf("film titles = %q", got)
	}
	if got := film.EnglishTitle(); got != "The Life of Jesus" {
		t.Errorf("film English title = %q (from the alternative titles)", got)
	}

	var series TVDetails
	if err := json.Unmarshal([]byte(`{"name":"Les Revenants","original_name":"Les Revenants","original_language":"fr",
		"alternative_titles":{"results":[{"title":"Rebound","iso_3166_1":"CA"}]},
		"translations":{"translations":[{"iso_639_1":"en","iso_3166_1":"GB","data":{"name":"The Returned (UK)"}},{"iso_639_1":"en","iso_3166_1":"US","data":{"name":"The Returned"}}]}}`), &series); err != nil {
		t.Fatal(err)
	}
	if got, want := series.AllTitles(), []string{"Les Revenants", "Rebound", "The Returned (UK)", "The Returned"}; !reflect.DeepEqual(got, want) {
		t.Errorf("series titles = %q", got)
	}
	if got := series.EnglishTitle(); got != "The Returned" {
		t.Errorf("series English title = %q (the American translation first)", got)
	}

	var english Details
	_ = json.Unmarshal([]byte(`{"title":"Heat","original_title":"Heat","original_language":"en"}`), &english)
	if got := english.EnglishTitle(); got != "Heat" {
		t.Errorf("English film = %q", got)
	}
}

// The Japanese title in Latin letters, among the titles used in Japan.
func TestRomajiTitle(t *testing.T) {
	for in, want := range map[string]string{
		`[{"title":"Attack on Titan","iso_3166_1":"US"},{"title":"進撃の巨人 Season 2","iso_3166_1":"JP"},{"title":"SNK","iso_3166_1":"JP","type":"short"},
		  {"title":"Shingeki no Kyojin","iso_3166_1":"JP","type":"Romaji"}]`: "Shingeki no Kyojin",
		`[{"title":"L'Attaque des Titans","iso_3166_1":"FR"},{"title":"Shingeki no Kyojin","iso_3166_1":"JP","type":""},{"title":"SnK","iso_3166_1":"JP"}]`: "Shingeki no Kyojin",
		`[{"title":"Gekijouban","iso_3166_1":"FR"},{"title":"86","iso_3166_1":"JP"},{"title":"進撃の巨人","iso_3166_1":"JP"}]`:                                   "",
	} {
		var d TVDetails
		if err := json.Unmarshal([]byte(`{"alternative_titles":{"results":`+in+`}}`), &d); err != nil {
			t.Fatal(err)
		}
		if got := d.RomajiTitle(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
