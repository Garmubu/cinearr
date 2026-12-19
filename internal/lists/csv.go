package lists

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"cinearr/internal/i18n"
)

// csvColumns are the names of the columns read in a CSV file, written
// without case nor separators: the exports of Letterboxd (Name, Year),
// IMDb (Const, Title, Title Type, Year), Trakt and TMDB, and any table.
var csvColumns = map[string][]string{
	"tmdb":  {"tmdb", "tmdbid", "themoviedbid"},
	"imdb":  {"const", "imdb", "imdbid", "imdbtitleid"},
	"tvdb":  {"tvdb", "tvdbid"},
	"title": {"title", "name", "filmtitle", "movie", "film", "originaltitle"},
	"year":  {"year", "releaseyear", "filmyear"},
	"date":  {"releasedate", "firstairdate"},
	"type":  {"titletype", "type", "mediatype", "media", "kind"},
	"url":   {"url", "link", "letterboxduri"},
}

// ParseCSV reads the titles of a CSV file. The header is the first line
// that names a title or an id column (a Letterboxd list export starts with
// a block describing the list); commas, semicolons and tabs are accepted.
func ParseCSV(data []byte) ([]Item, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(data) {
		// an export saved by a spreadsheet in Windows-1252
		var b strings.Builder
		for _, c := range data {
			b.WriteRune(rune(c))
		}
		data = []byte(b.String())
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = csvSeparator(data)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var cols map[string]int
	var out []Item
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, i18n.New("this file is not a CSV table")
		}
		if h := csvHeader(rec); h != nil {
			cols = h
			continue
		}
		if cols == nil {
			continue
		}
		if it, ok := csvItem(rec, cols); ok {
			out = append(out, it)
		}
	}
	if cols == nil {
		return nil, i18n.New("no title or ID column in this file: the first line must contain the column names (Title, Year, IMDb or TMDB ID…)")
	}
	return out, nil
}

// csvSeparator is the most frequent separator of the first line.
func csvSeparator(data []byte) rune {
	line, _, _ := bytes.Cut(data, []byte("\n"))
	best, n := ',', bytes.Count(line, []byte(","))
	for _, c := range []rune{';', '\t'} {
		if k := bytes.Count(line, []byte(string(c))); k > n {
			best, n = c, k
		}
	}
	return best
}

func normColumn(s string) string {
	return strings.NewReplacer("_", "", "-", "", " ", "", ".", "").Replace(strings.ToLower(strings.TrimSpace(s)))
}

// csvHeader reads a line as a header: it names a title column with a year
// column, or an id column.
func csvHeader(rec []string) map[string]int {
	cols := map[string]int{}
	for i, c := range rec {
		n := normColumn(c)
		for k, names := range csvColumns {
			for _, name := range names {
				if n == name {
					if _, ok := cols[k]; !ok {
						cols[k] = i
					}
				}
			}
		}
	}
	_, title := cols["title"]
	_, year := cols["year"]
	_, tmdb := cols["tmdb"]
	_, imdb := cols["imdb"]
	_, tvdb := cols["tvdb"]
	if title && year || tmdb || imdb || tvdb {
		return cols
	}
	// a table with a title column alone: accepted when it has a few columns
	if title && len(rec) <= 3 {
		return cols
	}
	return nil
}

func csvItem(rec []string, cols map[string]int) (Item, bool) {
	cell := func(k string) string {
		if i, ok := cols[k]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	it := Item{}
	m, ok := mediaOf(cell("type"))
	if !ok {
		return it, false // an episode, a game…
	}
	it.Media = m
	it.TmdbID, _ = strconv.Atoi(cell("tmdb"))
	it.ImdbID = imdbID.FindString(cell("imdb"))
	if it.ImdbID == "" {
		it.ImdbID = imdbID.FindString(cell("url"))
	}
	it.TvdbID, _ = strconv.Atoi(cell("tvdb"))
	if it.TmdbID == 0 {
		if u := tmdbURL.FindStringSubmatch(cell("url")); u != nil {
			it.Media = u[1]
			it.TmdbID, _ = strconv.Atoi(u[2])
		}
	}
	it.Title = cell("title")
	it.Year, _ = strconv.Atoi(cell("year"))
	if d := cell("date"); it.Year == 0 && len(d) >= 4 {
		it.Year, _ = strconv.Atoi(d[:4])
	}
	if it.TmdbID > 0 && it.Media == "" {
		it.Media = Movie
	}
	return it, identity(it) != ""
}
