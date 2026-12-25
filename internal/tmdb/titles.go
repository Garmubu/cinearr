package tmdb

import (
	"cmp"
	"strings"
	"unicode"
)

// The titles of a film or a series beside its own: alternative titles and
// translations, which the searches and the scan match against release and
// folder names. Films and series share them; only the name of their fields
// differs in the answers of TMDB (title for a film, name for a series).

// altTitle is an alternative title, with the country that uses it.
type altTitle struct {
	Title   string `json:"title"`
	Country string `json:"iso_3166_1"`
	Type    string `json:"type"` // free text: "Romaji", "short title"…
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

// romajiTitle returns the title used in Japan written in Latin letters: the
// one marked so, else the first one.
func romajiTitle(alts []altTitle) string {
	best := ""
	for _, t := range alts {
		title := strings.TrimSpace(t.Title)
		if t.Country != "JP" || !latin(title) {
			continue
		}
		if kind := strings.ToLower(t.Type); strings.Contains(kind, "romaji") || strings.Contains(kind, "rōmaji") || strings.Contains(kind, "romani") {
			return title
		}
		best = cmp.Or(best, title)
	}
	return best
}

// latin reports whether a title has letters, all of the Latin alphabet.
func latin(s string) bool {
	found := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			if !unicode.Is(unicode.Latin, r) {
				return false
			}
			found = true
		}
	}
	return found
}
