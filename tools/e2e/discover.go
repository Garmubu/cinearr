package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// slowTMDB is the TMDB of discover_ui.py: ten titles for each row of
// Discover, in Japanese, whose posters are asked one by one, three people in the
// credits of each title, and answers that take their time. /_asked gives the number of requests since the last call;
// /_delay?ms= changes the time.
func slowTMDB(delay time.Duration) http.Handler {
	var asked, wait atomic.Int64
	wait.Store(int64(delay))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_asked":
			fmt.Fprint(w, asked.Swap(0))
			return
		case "/_delay":
			ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
			wait.Store(int64(time.Duration(ms) * time.Millisecond))
			return
		}
		asked.Add(1)
		time.Sleep(time.Duration(wait.Load()))
		switch {
		case strings.HasPrefix(r.URL.Path, "/genre/"):
			genreListFake(w, r)
		case strings.HasSuffix(r.URL.Path, "/images"):
			id := strings.Split(r.URL.Path, "/")[2]
			switch {
			case id == "1008": // the ninth title of the top 10, films or series
				w.WriteHeader(http.StatusInternalServerError)
			case strings.HasSuffix(id, "9"):
				fmt.Fprint(w, `{"posters":[]}`)
			default:
				fmt.Fprintf(w, `{"posters":[{"file_path":"/ja-%s.jpg","iso_639_1":"ja"}]}`, id)
			}
		case strings.HasPrefix(r.URL.Path, "/person/"):
			id := strings.Split(r.URL.Path, "/")[2]
			known := []map[string]any{{"media_type": "movie", "id": 1, "title": "Known film of " + id, "release_date": "2001-07-20", "department": "Directing", "job": "Director"}}
			json.NewEncoder(w).Encode(map[string]any{"id": 1, "name": "Person " + id, "combined_credits": map[string]any{"cast": known, "crew": known}})
		case strings.HasPrefix(r.URL.Path, "/movie/"), strings.HasSuffix(r.URL.Path, "/aggregate_credits"): // three people for each title
			id, _ := strconv.Atoi(strings.Split(r.URL.Path, "/")[2])
			person := func(n int, trade, job string) []map[string]any {
				return []map[string]any{{"id": 10*id + n, "name": fmt.Sprintf("Person %d", 10*id+n), "known_for_department": trade, "job": job, "profile_path": "/p.jpg"}}
			}
			cast, crew := person(1, "Acting", ""), append(person(2, "Directing", "Director"), person(3, "Sound", "Original Music Composer")...)
			json.NewEncoder(w).Encode(map[string]any{"cast": cast, "crew": crew, "credits": map[string]any{"cast": cast, "crew": crew}})
		default:
			genre, _ := strconv.Atoi(strings.Split(r.URL.Query().Get("with_genres"), "|")[0])
			var out []map[string]any
			for i := range 10 {
				id := 1000*(genre+1) + i
				out = append(out, map[string]any{"id": id, "title": fmt.Sprintf("Film %d", id), "name": fmt.Sprintf("Series %d", id), "original_language": "ja",
					"release_date": "2001-07-20", "first_air_date": "2001-07-20", "vote_average": 8.5, "poster_path": fmt.Sprintf("/fr-%d.jpg", id)})
			}
			json.NewEncoder(w).Encode(map[string]any{"results": out, "page": 1, "total_pages": 1})
		}
	})
}
