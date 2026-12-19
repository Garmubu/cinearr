package indexer

import (
	"context"
	"slices"
	"testing"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

// Titles damaged by the sites are repaired; the others are left alone.
func TestCleanTitle(t *testing.T) {
	cases := map[string]string{
		// as The Pirate Bay sends them
		"Am&eacute;lie (2001) BDRip 1080p DTS multi HighCode-PHD":          "Amélie (2001) BDRip 1080p DTS multi HighCode-PHD",
		"Amelie [AmÃ©lie Poulain].2001.BRRip.x264.AAC[5.1]-VLiS":           "Amelie [Amélie Poulain].2001.BRRip.x264.AAC[5.1]-VLiS",
		"Le.fabuleux.destin.d_AmÃ©lie.Poulain.2001.DVDRip.H.264.MP4.AAC.M": "Le.fabuleux.destin.d_Amélie.Poulain.2001.DVDRip.H.264.MP4.AAC.M",
		`Fabuleux destin d\'Amélie Poulain, Le (2001)`:                     "Fabuleux destin d'Amélie Poulain, Le (2001)",
		// entities encoded twice, numeric, non-breaking space
		"Am&amp;eacute;lie (2001)":  "Amélie (2001)",
		"Am&#233;lie&#xE9; 2001":    "Amélieé 2001",
		"Am&eacute;lie&nbsp;(2001)": "Amélie (2001)",
		// UTF-8 read as Windows-1252, twice, and Cyrillic
		"Lâ€™Ã©cole 2001":           "L’école 2001",
		"AmÃƒÂ©lie 2001":            "Amélie 2001",
		"Ð¡Ñ‚Ð°Ð»ÐºÐµÑ€ 1979 1080p": "Сталкер 1979 1080p",
		// unchanged
		"Fast & Furious 2009 1080p":           "Fast & Furious 2009 1080p",
		"Tom&Jerry 2021":                      "Tom&Jerry 2021",
		"Amélie (2001) MULTi 1080p":           "Amélie (2001) MULTi 1080p",
		"SÃO PAULO 2010":                      "SÃO PAULO 2010",
		"PÂTÉ 2020":                           "PÂTÉ 2020",
		"ESPAÑA 2019":                         "ESPAÑA 2019",
		"Cœur de pirate 2010":                 "Cœur de pirate 2010",
		"Ålesund Ärzte 2015":                  "Ålesund Ärzte 2015",
		"Inception.2010.1080p.BluRay-GROUP":   "Inception.2010.1080p.BluRay-GROUP",
		"千と千尋の神隠し 2001":                       "千と千尋の神隠し 2001",
		"Sex & The City (2008) [1080p] MULTi": "Sex & The City (2008) [1080p] MULTi",
	}
	for in, want := range cases {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

// Each title is searched without its accents, then as written when it
// differs; a title already searched is not searched again.
func TestTitleKeywords(t *testing.T) {
	got := titleKeywords(2001, "Le Fabuleux Destin d'Amélie Poulain", "Amélie", "Le Fabuleux Destin d'Amélie Poulain")
	want := []string{"Le Fabuleux Destin d Amelie Poulain 2001", "Le Fabuleux Destin d Amélie Poulain 2001", "Amelie 2001", "Amélie 2001"}
	if !slices.Equal(got, want) {
		t.Errorf("Amélie: %q, want %q", got, want)
	}
	if got := titleKeywords(2010, "Inception", "Inception", ""); !slices.Equal(got, []string{"Inception 2010"}) {
		t.Errorf("Inception: %q", got)
	}
	if got := titleKeywords(0, "Сталкер", " "); !slices.Equal(got, []string{"Сталкер"}) {
		t.Errorf("Сталкер: %q", got)
	}
}

// recorder is a site that records the keywords it is searched with and
// answers with damaged titles.
type recorder struct{ keywords []string }

func (r *recorder) Search(_ context.Context, q cardigann.Query) ([]model.Release, error) {
	r.keywords = append(r.keywords, q.Keywords)
	return []model.Release{{Title: "Am&eacute;lie (2001) 1080p", GUID: q.Keywords}}, nil
}

func (r *recorder) Download(context.Context, string) (*cardigann.DownloadResult, error) {
	return nil, nil
}

// A film is searched with and without the accents of its titles, and the
// titles of the results are repaired.
func TestSearchOneAccents(t *testing.T) {
	site := &recorder{}
	rels, err := searchOne(context.Background(), site, MovieQuery{Title: "Le Fabuleux Destin d'Amélie Poulain", EnglishTitle: "Amélie",
		OriginalTitle: "Le Fabuleux Destin d'Amélie Poulain", Year: 2001})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Le Fabuleux Destin d Amelie Poulain 2001", "Le Fabuleux Destin d Amélie Poulain 2001", "Amelie 2001", "Amélie 2001"}; !slices.Equal(site.keywords, want) {
		t.Errorf("keywords %q, want %q", site.keywords, want)
	}
	for _, r := range rels {
		if r.Title != "Amélie (2001) 1080p" {
			t.Errorf("title %q not repaired", r.Title)
		}
	}
}
