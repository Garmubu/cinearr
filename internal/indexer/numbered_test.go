package indexer

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

// asked records the searches made on a site that knows no id.
type asked []string

func (a *asked) Search(_ context.Context, q cardigann.Query) ([]model.Release, error) {
	*a = append(*a, fmt.Sprintf("%s|%s|%v|%v", q.Keywords, q.EpisodeString(), q.TV, q.Categories))
	return nil, nil
}

func (a *asked) Download(context.Context, string) (*cardigann.DownloadResult, error) { return nil, nil }

// An episode of an anime or of a soap is searched by its season, then by
// its number; the other series are searched as before.
func TestSearchByNumber(t *testing.T) {
	for _, c := range []struct {
		name string
		q    TVQuery
		want []string
	}{
		{"classic series", TVQuery{Title: "Twin Peaks", OriginalTitle: "Twin Peaks", Season: 2, Episode: 5},
			[]string{"Twin Peaks|S02E05|true|[5000]"}},
		{"soap", TVQuery{Title: "Plus belle la vie", OriginalTitle: "Plus belle la vie", Season: 9, Episode: 11, Number: 2031},
			[]string{"Plus belle la vie|S09E11|true|[5000]", "Plus belle la vie 2031||true|[5000]"}},
		{"anime", TVQuery{Title: "L'Attaque des Titans", EnglishTitle: "Attack on Titan", OriginalTitle: "進撃の巨人", RomajiTitle: "Shingeki no Kyojin", Season: 1, Episode: 5, Number: 5},
			[]string{"L Attaque des Titans|S01E05|true|[5000]", "Attack on Titan|S01E05|true|[5000]", "進撃の巨人|S01E05|true|[5000]", "Shingeki no Kyojin|S01E05|true|[5000]",
				"L Attaque des Titans 05||true|[5000]", "Attack on Titan 05||true|[5000]", "Shingeki no Kyojin 05||true|[5000]"}},
	} {
		var a asked
		if _, err := searchOneTV(context.Background(), &a, c.q); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(a, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, a, c.want)
		}
	}
}
