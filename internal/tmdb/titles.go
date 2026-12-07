package tmdb

import (
	"cmp"
	"strings"
)

// The titles of a film or a series beside its own: alternative titles and
// translations, which the searches and the scan match against release and
// folder names. Films and series share them; only the name of their fields
// differs in the answers of TMDB (title for a film, name for a series).

// altTitle is an alternative title, with the country that uses it.
type altTitle struct {
	Title   string `json:"title"`
	Country string `json:"iso_3166_1"`
}

// translation is a translation of a film (title) or of a series (name).
type translation struct {
	Language string `json:"iso_639_1"`
	Country  string `json:"iso_3166_1"`
	Data     struct {
		Title string `json:"title,omitempty"`
		Name  string `json:"name,omitempty"`
	} `json:"data"`
}

func (t translation) title() string { return strings.TrimSpace(cmp.Or(t.Data.Title, t.Data.Name)) }

// videos are the videos of a film or a series (the interface shows the
// trailer).
type videos struct {
	Results []struct {
		Key  string `json:"key"`
		Site string `json:"site"`
		Type string `json:"type"`
	} `json:"results"`
}

// allTitles returns every known title once, whatever its case: the local
// and original titles, the alternative titles and the translations.
func allTitles(title, original string, alts []altTitle, trs []translation) []string {
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
	}
	add(title)
	add(original)
	for _, t := range alts {
		add(t.Title)
	}
	for _, t := range trs {
		add(t.title())
	}
	return out
}

// englishTitle returns the English title (the one most trackers use): the
// American translation, else another English one, else the original title
// of an English work, else the title known in an English-speaking country.
func englishTitle(original, language string, alts []altTitle, trs []translation) string {
	best := ""
	for _, t := range trs {
		if t.Language != "en" || t.title() == "" {
			continue
		}
		if t.Country == "US" {
			return t.title()
		}
		if best == "" {
			best = t.title()
		}
	}
	if best == "" && language == "en" {
		best = original
	}
	if best == "" {
		// "La vie de Jésus" is "The Life of Jesus" in the alternative titles
		byCountry := map[string]string{}
		for _, t := range alts {
			if _, ok := byCountry[t.Country]; !ok {
				byCountry[t.Country] = t.Title
			}
		}
		for _, c := range []string{"US", "GB", "CA", "AU"} {
			if t := strings.TrimSpace(byCountry[c]); t != "" {
				return t
			}
		}
	}
	return best
}
