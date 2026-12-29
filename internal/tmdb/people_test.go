package tmdb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"cinearr/internal/i18n"
)

type fields = map[string]any

func answer(t *testing.T, answers map[string]any) *[]*http.Request {
	var mu sync.Mutex
	calls := &[]*http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls = append(*calls, r)
		mu.Unlock()
		if v, ok := answers[r.URL.Path]; ok {
			_ = json.NewEncoder(w).Encode(v)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	old := APIBase
	APIBase = srv.URL
	t.Cleanup(func() { APIBase = old; srv.Close() })
	return calls
}

func film(id int, title string, votes int, more fields) fields {
	f := fields{"media_type": "movie", "id": id, "title": title, "release_date": "1954-04-26", "vote_count": votes}
	for k, v := range more {
		f[k] = v
	}
	return f
}

func series(id int, name string, votes, episodes int, genres []int, more fields) fields {
	f := fields{"media_type": "tv", "id": id, "name": name, "first_air_date": "1990-04-08", "vote_count": votes, "episode_count": episodes, "genre_ids": genres}
	for k, v := range more {
		f[k] = v
	}
	return f
}

func crew(department, job string) fields { return fields{"department": department, "job": job} }

func role(character string) fields { return fields{"character": character} }

func TestSearchPeople(t *testing.T) {
	known := []fields{film(1, "Seven Samurai", 1, nil), series(2, "The Late Show", 1, 0, []int{genreTalk}, nil), film(3, "Marked", 1, fields{"adult": true}),
		film(4, "Ran", 1, nil), series(5, "Penance", 1, 0, nil, nil), film(6, "Ikiru", 1, nil)}
	calls := answer(t, map[string]any{"/search/person": fields{"total_pages": 2, "results": []fields{
		{"id": 5026, "name": "Akira Kurosawa", "profile_path": "/a.jpg", "known_for_department": "Directing", "known_for": known},
		{"id": 7, "name": "Somebody Kurosawa", "adult": true},
		{"id": 8, "name": "Nobody Kurosawa", "profile_path": nil, "known_for": []fields{}}}}})
	ctx := context.Background()
	list, hidden, more, err := New("k", "fr-FR").SearchPeople(ctx, "Kurosawa", 0)
	if err != nil || len(list) != 2 || hidden != 1 || !more {
		t.Fatalf("%+v, %d hidden, more %v, %v", list, hidden, more, err)
	}
	if p := list[0]; p.Name != "Akira Kurosawa" || p.ProfilePath != "/a.jpg" || p.Department != "Directing" || !slices.Equal(p.KnownFor, []string{"Seven Samurai", "Ran", "Penance"}) {
		t.Errorf("%+v", p)
	}
	if p := list[1]; p.ProfilePath != "" || p.KnownFor == nil || DepartmentLabel(p.Department) != "" {
		t.Errorf("%+v", p)
	}
	if q := (*calls)[0].URL.Query(); q.Get("query") != "Kurosawa" || q.Get("include_adult") != "false" || q.Get("language") != "fr-FR" || q.Has("page") {
		t.Errorf("asked %v", q)
	}
	list, hidden, more, _ = New("k", "fr-FR").ShowAdult(true).SearchPeople(ctx, "Kurosawa", 2)
	if len(list) != 3 || hidden != 0 || more || !slices.Contains(list[0].KnownFor, "Marked") {
		t.Errorf("adult: %+v, %d hidden, more %v", list, hidden, more)
	}
	if q := (*calls)[1].URL.Query(); q.Get("include_adult") != "true" || q.Get("page") != "2" {
		t.Errorf("asked %v", q)
	}
}

// works is what a person did, one line for each trade: "trade: title (role), …".
func works(f *Filmography) []string {
	var out []string
	for _, x := range f.Trades {
		var titles []string
		for _, w := range x.Works {
			titles = append(titles, w.Title+" ("+w.RoleLabel(x.Key)+")")
		}
		out = append(out, x.Key+": "+strings.Join(titles, ", "))
	}
	return out
}

func TestPerson(t *testing.T) {
	calls := answer(t, map[string]any{
		"/person/5026": fields{"id": 5026, "name": "Akira Kurosawa", "known_for_department": "Directing", "combined_credits": fields{
			"cast": []fields{film(10, "AK", 60, role("Self"))},
			"crew": []fields{film(1, "Sanjuro", 800, crew("Directing", "Director")), film(2, "Seven Samurai", 4000, crew("Writing", "Screenplay")),
				film(2, "Seven Samurai", 4000, crew("Directing", "Director")), film(2, "Seven Samurai", 4000, crew("Editing", "Editor")),
				film(2, "Seven Samurai", 4000, crew("Writing", "Story")), film(2, "Seven Samurai", 4000, crew("Writing", "Writer")),
				film(3, "Horse", 10, crew("Directing", "Assistant Director")), film(4, "Star Wars", 9000, crew("Crew", "Thanks")),
				film(5, "Marked", 9000, fields{"department": "Directing", "job": "Director", "adult": true}), film(6, "", 9000, crew("Directing", "Director"))}}},
		"/person/5602": fields{"id": 5602, "name": "David Lynch", "known_for_department": "Directing", "combined_credits": fields{
			"cast": []fields{series(1920, "Twin Peaks", 3000, 5, []int{18}, role("Gordon Cole")), series(20, "The Late Show", 400, 6, []int{genreTalk}, role("Self")),
				series(21, "Morning News", 40, 1, []int{genreNews}, role("")), series(22, "Big Quiz", 40, 1, []int{35}, role("Self - Guest")),
				series(23, "The Story of Film", 90, 1, []int{genreDocumentary}, role("Self")), series(24, "Weather Report", 5, 400, []int{genreTalk}, role("Self - Host")),
				series(25, "Saturday Night", 600, 12, []int{35, genreNews}, role("Various"))},
			"crew": []fields{series(1920, "Twin Peaks", 3000, 30, []int{18}, crew("Creator", "Creator")), series(1920, "Twin Peaks", 3000, 24, []int{18}, crew("Directing", "Director")),
				film(30, "Blue Velvet", 3500, crew("Directing", "Director")), film(1920, "Dune", 3200, crew("Directing", "Director")),
				film(30, "Blue Velvet", 3500, crew("Sound", "Sound Designer")), film(30, "Blue Velvet", 3500, crew("Sound", "Lyricist"))}}},
		"/person/491": fields{"id": 491, "name": "John Williams", "known_for_department": "Sound", "combined_credits": fields{
			"cast": []fields{film(40, "Making a Score", 9, role("Self"))},
			"crew": []fields{film(41, "Jaws", 9000, crew("Sound", "Original Music Composer")), film(41, "Jaws", 9000, crew("Sound", "Conductor"))}}},
		"/person/12": fields{"id": 12, "name": "Somebody Else", "known_for_department": "Costume & Make-Up", "adult": true},
	})
	c := New("k", "en-US")
	for id, want := range map[int][]string{
		5026: {"directing: Seven Samurai (Director), Sanjuro (Director)", "acting: AK (Self)", "writing: Seven Samurai (Screenplay, Story, Writer)",
			"editing: Seven Samurai (Editing)", "other: Horse (Assistant director)"},
		5602: {"directing: Blue Velvet (Director), Dune (Director), Twin Peaks (Director)",
			"acting: Twin Peaks (Gordon Cole), Saturday Night (Various), The Story of Film (Self), Weather Report (Self - Host)",
			"writing: Twin Peaks (Creator)", "music: Blue Velvet (Music)", "sound: Blue Velvet (Sound design)"},
		491: {"music: Jaws (Music, Conductor)", "acting: Making a Score (Self)"},
	} {
		f, err := c.Person(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if got := works(f); !slices.Equal(got, want) {
			t.Errorf("%s:\n%s\nwant\n%s", f.Name, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if q := (*calls)[0].URL.Query(); q.Get("append_to_response") != "combined_credits" {
		t.Errorf("asked %v", q)
	}
	for _, id := range []int{12, 13} {
		if _, err := c.Person(context.Background(), id); err == nil || err.Error() != "not found on TMDB" {
			t.Errorf("%d: %v", id, err)
		}
	}
	if f, err := New("k", "").ShowAdult(true).Person(context.Background(), 12); err != nil || len(f.Trades) != 0 {
		t.Errorf("%+v, %v", f, err)
	}
}

// TestJobNames: every trade and every job shown has a name in each language.
func TestJobNames(t *testing.T) {
	names := []string{"Crew", "Music and sound"}
	for _, x := range trades {
		names = append(names, x.label)
	}
	for _, d := range peopleRowDefs {
		names = append(names, d.label)
	}
	for _, l := range jobLabels {
		names = append(names, l)
	}
	for _, l := range i18n.Languages {
		if l.Code == "en" {
			continue
		}
		catalog := i18n.Catalog(l.Code)
		for _, n := range names {
			if catalog[n] == "" {
				t.Errorf("%s: no translation of %q", l.Code, n)
			}
		}
	}
}
