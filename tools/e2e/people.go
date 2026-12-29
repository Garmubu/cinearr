package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strings"
)

// Films of David Lynch, that only his page lists.
var lynchFilms = []map[string]any{
	{"id": 793, "title": "Blue Velvet", "original_title": "Blue Velvet", "original_language": "en", "release_date": "1986-08-23", "vote_average": 7.6, "vote_count": 3500},
	{"id": 1018, "title": "Mulholland Drive", "original_title": "Mulholland Drive", "original_language": "en", "release_date": "2001-06-06", "vote_average": 7.8, "vote_count": 6500},
	{"id": 900002, "title": "Film marqué", "original_title": "Film marqué", "release_date": "1990-01-01", "vote_count": 9000, "adult": true},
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
	blue, drive, marked := lynchFilms[0], lynchFilms[1], lynchFilms[2]
	people := []map[string]any{
		{"id": 5026, "name": "Akira Kurosawa", "known_for_department": "Directing", "profile_path": "/kurosawa.jpg", "known_for": []any{credit(samurai, nil), credit(ran, nil)},
			"combined_credits": map[string]any{
				"cast": []any{credit(film(77001, "A.K.", "A.K.", "1985-05-20", 60), map[string]any{"character": "Self"})},
				"crew": []any{credit(ran, job("Directing", "Director")), credit(samurai, job("Directing", "Director")), credit(samurai, job("Writing", "Screenplay")),
					credit(samurai, job("Editing", "Editor"))}}},
		{"id": 55165, "name": "Kiyoshi Kurosawa", "known_for_department": "Directing", "known_for": []any{credit(film(36095, "Cure", "CURE", "1997-11-06", 900), nil)},
			"combined_credits": map[string]any{"cast": []any{}, "crew": []any{}}},
		{"id": 99, "name": "Marked Kurosawa", "adult": true, "known_for": []any{}},
		{"id": 5602, "name": "David Lynch", "known_for_department": "Directing", "profile_path": "/lynch.jpg", "known_for": []any{credit(drive, nil), peaks, credit(marked, nil)},
			"combined_credits": map[string]any{
				"cast": []any{credit(peaks, map[string]any{"character": "Gordon Cole"}),
					map[string]any{"media_type": "tv", "id": 2224, "name": "The Late Show", "first_air_date": "1993-08-30", "vote_count": 9000, "genre_ids": []int{10767}, "episode_count": 4, "character": "Self"}},
				"crew": []any{credit(blue, job("Directing", "Director")), credit(drive, job("Directing", "Director")), credit(marked, job("Directing", "Director")),
					credit(peaks, job("Directing", "Director")), credit(peaks, job("Creator", "Creator")), credit(films[0], job("Sound", "Sound Designer"))}}},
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
		for _, p := range people {
			if path.Base(r.URL.Path) == fmt.Sprint(p["id"]) {
				_ = json.NewEncoder(w).Encode(p)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
}
