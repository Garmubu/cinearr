package lists

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"

	"cinearr/internal/i18n"
	"cinearr/internal/tmdb"
)

// ErrNotFound is a title of a list that TMDB does not know.
var ErrNotFound = errors.New("not found on TMDB")

// Resolve gives the TMDB id and the kind of an item: known already, found
// from its IMDb or TheTVDB id, or searched by its title and year. memo
// keeps the answers from one sync to the next; it may be nil.
func Resolve(ctx context.Context, tm *tmdb.Client, it Item, memo map[string]string) (Item, error) {
	if it.TmdbID > 0 {
		if it.Media == "" {
			it.Media = Movie
		}
		return it, nil
	}
	key := identity(it)
	if r, ok := parseKey(memo[key]); ok && key != "" {
		r.Title, r.Year = it.Title, it.Year
		return r, nil
	}
	if tm == nil || !tm.Configured() {
		return it, i18n.New("TMDB key missing: enter it in Settings")
	}
	r, err := find(ctx, tm, it)
	if err != nil {
		return it, err
	}
	if memo != nil && key != "" {
		memo[key] = r.Key()
	}
	return r, nil
}

func find(ctx context.Context, tm *tmdb.Client, it Item) (Item, error) {
	found := func(media string, s *tmdb.Summary) Item {
		return Item{Media: media, TmdbID: s.ID, ImdbID: it.ImdbID, TvdbID: it.TvdbID, Title: s.Title, Year: s.Year}
	}
	// an error of TMDB (unreachable, key refused) stops the search: the
	// title is tried again at the next sync
	if it.ImdbID != "" {
		movies, series, err := tm.Find(ctx, it.ImdbID, "imdb_id")
		if err != nil {
			return it, err
		}
		if len(movies) > 0 && it.Media != TV {
			return found(Movie, &movies[0]), nil
		}
		if len(series) > 0 && it.Media != Movie {
			return found(TV, &series[0]), nil
		}
	}
	if it.TvdbID > 0 && it.Media != Movie {
		_, series, err := tm.Find(ctx, strconv.Itoa(it.TvdbID), "tvdb_id")
		if err != nil {
			return it, err
		}
		if len(series) > 0 {
			return found(TV, &series[0]), nil
		}
	}
	if strings.TrimSpace(it.Title) == "" {
		return it, ErrNotFound
	}
	media := it.Media
	if media == "" {
		media = Movie
	}
	search := func(year int) ([]tmdb.Summary, error) {
		if media == TV {
			list, _, err := tm.SearchTVPage(ctx, it.Title, year, 1)
			return list, err
		}
		list, _, err := tm.SearchPage(ctx, it.Title, year, 1)
		return list, err
	}
	list, err := search(it.Year)
	if err != nil {
		return it, err
	}
	if len(list) == 0 && it.Year > 0 {
		// the year of the list may differ by one from the one of TMDB
		if list, err = search(0); err != nil {
			return it, err
		}
	}
	if s := bestMatch(list, it.Title, it.Year); s != nil {
		return found(media, s), nil
	}
	return it, ErrNotFound
}

// bestMatch picks the search result of a title: the same title of the
// same year (one year apart at most), else the first result of that year;
// without a year, the same title, else the first result.
func bestMatch(list []tmdb.Summary, title string, year int) *tmdb.Summary {
	want := simplify(title)
	near := func(s tmdb.Summary) bool { return year == 0 || s.Year == 0 || s.Year >= year-1 && s.Year <= year+1 }
	for i, s := range list {
		if near(s) && (simplify(s.Title) == want || simplify(s.OriginalTitle) == want) {
			return &list[i]
		}
	}
	for i, s := range list {
		if near(s) {
			return &list[i]
		}
	}
	return nil
}

// simplify keeps the letters and digits of a title, in lower case.
func simplify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
