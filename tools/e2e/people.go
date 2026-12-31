package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// Films of David Lynch, that only his page lists.
var lynchFilms = []map[string]any{
	{"id": 793, "title": "Blue Velvet", "original_title": "Blue Velvet", "original_language": "en", "release_date": "1986-08-23", "vote_average": 7.6, "vote_count": 3500},
	{"id": 1018, "title": "Mulholland Drive", "original_title": "Mulholland Drive", "original_language": "en", "release_date": "2001-06-06", "vote_average": 7.8, "vote_count": 6500},
	{"id": 900002, "title": "Film marqué", "original_title": "Film marqué", "release_date": "1990-01-01", "vote_count": 9000, "adult": true},
}

// The credits of the films and series of the fake TMDB, by id: name, character or job,
// and id of each person.
var fakeCredits = map[string]struct{ cast, crew [][3]string }{
	"27205": {[][3]string{{"Leonardo DiCaprio", "Cobb", "6193"}, {"Marion Cotillard", "Mal", "8293"}, {"Elliot Page", "Ariadne", "27578"}},
		[][3]string{{"Christopher Nolan", "Director", "525"}, {"Christopher Nolan", "Writer", "525"}, {"Hans Zimmer", "Original Music Composer", "947"}}},
	"157336": {[][3]string{{"Matthew McConaughey", "Cooper", "10297"}, {"Anne Hathaway", "Brand", "1813"}},
		[][3]string{{"Christopher Nolan", "Director", "525"}, {"Christopher Nolan", "Writer", "525"}, {"Hans Zimmer", "Original Music Composer", "947"}}},
	"603": {[][3]string{{"Keanu Reeves", "Neo", "6384"}, {"Carrie-Anne Moss", "Trinity", "530"}},
		[][3]string{{"Lana Wachowski", "Director", "9340"}, {"Lilly Wachowski", "Director", "9339"}, {"Don Davis", "Original Music Composer", "9341"}}},
	"129":    {[][3]string{{"Rumi Hiiragi", "Chihiro", "19587"}}, [][3]string{{"Hayao Miyazaki", "Director", "608"}, {"Hayao Miyazaki", "Screenplay", "608"}, {"Joe Hisaishi", "Original Music Composer", "636"}}},
	"680":    {[][3]string{{"John Travolta", "Vincent Vega", "8891"}, {"Samuel L. Jackson", "Jules", "2231"}}, [][3]string{{"Quentin Tarantino", "Director", "138"}}},
	"496243": {[][3]string{{"Song Kang-ho", "Ki-taek", "20738"}}, [][3]string{{"Bong Joon Ho", "Director", "21684"}, {"Jung Jae-il", "Original Music Composer", "1442583"}}},
	"900001": {nil, [][3]string{{"Marked Director", "Director", "98"}}}, // a person marked as adult, as the film
	"1920": {[][3]string{{"Kyle MacLachlan", "Dale Cooper", "6677"}, {"Sheryl Lee", "Laura Palmer", "6726"}},
		[][3]string{{"David Lynch", "Director", "5602"}, {"Angelo Badalamenti", "Original Music Composer", "5628"}}},
	"1399": {[][3]string{{"Emilia Clarke", "Daenerys Targaryen", "1223786"}}, [][3]string{{"Ramin Djawadi", "Original Music Composer", "10851"}}},
}

// creditsFake are the credits of a film, or of all the episodes of a series.
func creditsFake(id string) map[string]any {
	cast, crew := []map[string]any{}, []map[string]any{}
	person := func(x [3]string, trade string) map[string]any {
		n, _ := strconv.Atoi(x[2])
		return map[string]any{"id": n, "name": x[0], "known_for_department": trade, "profile_path": "/" + x[2] + ".jpg", "adult": strings.HasPrefix(x[0], "Marked")}
	}
	for i, x := range fakeCredits[id].cast {
		p := person(x, "Acting")
		p["character"], p["order"] = x[1], i
		cast = append(cast, p)
	}
	for _, x := range fakeCredits[id].crew {
		p := person(x, map[string]string{"Director": "Directing"}[x[1]])
		p["job"], p["jobs"] = x[1], []map[string]any{{"job": x[1], "episode_count": 10}}
		crew = append(crew, p)
	}
	return map[string]any{"cast": cast, "crew": crew}
}

// fakePeople adds the people of the fake TMDB: two Kurosawa, a third one marked as
// adult, David Lynch, and somebody without portrait nor title. The search of
// "unknown" finds nobody and the one of "down" fails.
func fakePeople(mux *http.ServeMux, films []map[string]any) {
	credit := func(m map[string]any, more map[string]any) map[string]any {
		out := map[string]any{"media_type": "movie", "vote_count": 100}
		maps.Copy(out, m)
		maps.Copy(out, more)
		return out
	}
	film := func(id int, title, original, date string, votes int) map[string]any {
		return map[string]any{"id": id, "title": title, "original_title": original, "original_language": "ja", "release_date": date, "vote_average": 8, "vote_count": votes}
	}
	job := func(department, job string) map[string]any {
		return map[string]any{"department": department, "job": job}
	}
	samurai, ran := film(346, "Les Sept Samouraïs", "七人の侍", "1954-04-26", 4000), film(11645, "Ran", "乱", "1985-06-01", 1500)
	peaks := map[string]any{"media_type": "tv", "id": 1920, "name": "Twin Peaks", "original_name": "Twin Peaks", "original_language": "en", "first_air_date": "1990-04-08",
		"vote_average": 8.3, "vote_count": 3000, "genre_ids": []int{18, 9648}, "episode_count": 30}
	nolan := job("Directing", "Director")
	blue, drive, marked := lynchFilms[0], lynchFilms[1], lynchFilms[2]
	people := []map[string]any{
		{"id": 5026, "name": "Akira Kurosawa", "known_for_department": "Directing", "profile_path": "/kurosawa.jpg", "known_for": []any{credit(samurai, nil), credit(ran, nil)},
			"combined_credits": map[string]any{
				"cast": []any{credit(film(77001, "A.K.", "A.K.", "1985-05-20", 60), map[string]any{"character": "Self"})},
				"crew": []any{credit(ran, job("Directing", "Director")), credit(samurai, job("Directing", "Director")), credit(samurai, job("Writing", "Screenplay")),
					credit(samurai, job("Editing", "Editor"))}}},
		{"id": 55165, "name": "Kiyoshi Kurosawa", "known_for_department": "Directing", "known_for": []any{credit(film(36095, "Cure", "CURE", "1997-11-06", 900), nil)},
			"combined_credits": map[string]any{"cast": []any{}, "crew": []any{}}},
		{"id": 525, "name": "Christopher Nolan", "known_for_department": "Directing", "known_for": []any{},
			"combined_credits": map[string]any{"cast": []any{}, "crew": []any{credit(films[0], nolan), credit(films[1], nolan)}}},
		{"id": 6193, "name": "Leonardo DiCaprio", "known_for_department": "Acting", "profile_path": "/6193.jpg", "known_for": []any{},
			"combined_credits": map[string]any{"cast": []any{credit(films[0], map[string]any{"character": "Cobb"})}, "crew": []any{}}},
		{"id": 99, "name": "Marked Kurosawa", "adult": true, "known_for": []any{}},
		{"id": 5602, "name": "David Lynch", "known_for_department": "Directing", "profile_path": "/lynch.jpg", "known_for": []any{credit(drive, nil), peaks, credit(marked, nil)},
			"combined_credits": map[string]any{
				"cast": []any{credit(peaks, map[string]any{"character": "Gordon Cole"}),
					map[string]any{"media_type": "tv", "id": 2224, "name": "The Late Show", "first_air_date": "1993-08-30", "vote_count": 9000, "genre_ids": []int{10767}, "episode_count": 4, "character": "Self"}},
				"crew": []any{credit(blue, job("Directing", "Director")), credit(drive, job("Directing", "Director")), credit(marked, job("Directing", "Director")),
					credit(peaks, job("Directing", "Director")), credit(peaks, job("Creator", "Creator")), credit(films[0], job("Sound", "Sound Designer"))}}},
	}
	for _, id := range []string{"1920", "1399"} {
		mux.HandleFunc("/tv/"+id+"/aggregate_credits", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(creditsFake(id)) })
	}
	mux.HandleFunc("/search/person", func(w http.ResponseWriter, r *http.Request) {
		q := strings.ToLower(r.URL.Query().Get("query"))
		if q == "down" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		found := []any{}
		for _, p := range people {
			if strings.Contains(strings.ToLower(p["name"].(string)), q) {
				found = append(found, p)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"page": 1, "total_pages": 1, "results": found})
	})
	mux.HandleFunc("/person/", func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/person/"), "/external_ids"); ok {
			fmt.Fprintf(w, `{"id":%s,"wikidata_id":%q}`, id, map[string]string{"6193": "Q38111", "8293": "Q8927", "27578": "Q173399", "5602": "Q2071"}[id])
			return
		}
		for _, p := range people {
			if path.Base(r.URL.Path) == fmt.Sprint(p["id"]) {
				_ = json.NewEncoder(w).Encode(p)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
}

// fakeWikidata has a page in French, one in English only, and one in neither.
func fakeWikidata(w http.ResponseWriter, r *http.Request) {
	links := map[string]string{"Q38111": `{"frwiki":{"title":"Leonardo DiCaprio"},"enwiki":{"title":"Leonardo DiCaprio"}}`, "Q2071": `{"enwiki":{"title":"David Lynch"}}`}[r.URL.Query().Get("ids")]
	if links == "" {
		links = "[]"
	}
	fmt.Fprintf(w, `{"entities":{"Q1":{"sitelinks":%s}}}`, links)
}
