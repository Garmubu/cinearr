package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// castOf and crewOf write the credits of a title: "Name" or "Name|department he is
// known for", the job of the crew before a colon.
func castOf(names ...string) (out []fields) {
	for i, n := range names {
		p := someone(n, "Acting")
		p["order"] = i
		out = append(out, p)
	}
	slices.Reverse(out) // TMDB gives the order in a field
	return out
}

func crewOf(jobs ...string) (out []fields) {
	for _, j := range jobs {
		job, name, _ := strings.Cut(j, ": ")
		p := someone(name, map[string]string{"Director": "Directing", "Original Music Composer": "Sound", "Screenplay": "Writing", "Story": "Writing", "Novel": "Writing"}[job])
		p["job"] = job
		out = append(out, p)
	}
	return out
}

func someone(name, department string) fields {
	name, other, ok := strings.Cut(name, "|")
	if ok {
		department = other
	}
	id := 0
	for _, c := range name {
		id = (id*31 + int(c)) % 1000000
	}
	p := fields{"id": id + 1, "name": name, "known_for_department": department, "profile_path": "/p.jpg"}
	if strings.HasPrefix(name, "No portrait") {
		p["profile_path"] = nil
	}
	if strings.HasPrefix(name, "Marked") {
		p["adult"] = true
	}
	return p
}

// movie is the answer for a film, with its credits; saga 0 for a film alone.
func movie(saga int, cast, crew []fields) fields {
	f := fields{"credits": fields{"cast": cast, "crew": crew}, "belongs_to_collection": nil}
	if saga > 0 {
		f["belongs_to_collection"] = fields{"id": saga, "name": "Saga"}
	}
	return f
}

// describe is a row: "Name (known title, …)".
func describe(rows []Row, key string) (out []string) {
	for _, r := range rows {
		if r.Key == key {
			for _, p := range r.People {
				out = append(out, p.Name+" ("+strings.Join(p.KnownFor, ", ")+")")
			}
		}
	}
	return out
}

func check(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestPopularPeople: those who come back most often among the films with the most
// votes, a saga counting once.
func TestPopularPeople(t *testing.T) {
	marked := film(9, "Marked film", 900, nil)
	marked["adult"] = true
	calls := answer(t, map[string]any{
		"/discover/movie": fields{"total_pages": 500, "results": []fields{film(1, "Saga 1", 1000, nil), film(2, "Saga 2", 950, nil), film(3, "Saga 3", 940, nil), marked,
			film(4, "Alone", 500, nil), film(5, "Alone too", 400, nil), film(6, "Making of", 300, fields{"genre_ids": []int{genreDocumentary}})}},
		"/movie/1": movie(70, castOf("Hero", "Friend", "Marked man", "Third", "Fourth", "Fifth"), crewOf("Director: Saga Director", "Producer: Nobody", "Original Music Composer: Composer", "Novel: Novelist", "Story: Second", "Screenplay: Both", "Story: Both")),
		"/movie/2": movie(70, castOf("Hero", "Friend"), crewOf("Director: Saga Director|Writing", "Original Music Composer: Composer", "Characters: Novelist", "Screenplay: Both")),
		"/movie/3": movie(70, castOf("Hero", "Friend"), crewOf("Director: Friend|Acting", "Director: Saga Director")),
		"/movie/4": movie(0, castOf("Star", "Friend"), crewOf("Director: Great Director|Production", "Director: No portrait", "Original Music Composer: Composer")),
		"/movie/5": movie(0, castOf("Star", "Singer|Sound"), crewOf("Director: Great Director|Production", "Conductor: Nobody", "Screenplay: Great Director|Production", "Screenplay: Star|Acting")),
	})
	rows := readTab(New("k", ""), Tab{"person", "popular"}, rowsNow)
	check(t, "actors", describe(rows, "acting"), "Friend (Saga 1, Alone, Saga 2)", "Star (Alone, Alone too)", "Hero (Saga 1, Saga 2, Saga 3)", "Third (Saga 1)", "Fourth (Saga 1)", "Singer (Alone too)")
	check(t, "directors", describe(rows, "directing"), "Great Director (Alone, Alone too)", "Saga Director (Saga 1, Saga 2, Saga 3)", "Friend (Saga 3)", "No portrait (Alone)")
	check(t, "composers", describe(rows, "music"), "Composer (Saga 1, Alone, Saga 2)")
	check(t, "writers", describe(rows, "writing"), "Both (Saga 1, Saga 2)", "Second (Saga 1)", "Great Director (Alone too)", "Star (Alone too)")
	pages := map[string]bool{}
	for _, r := range *calls {
		if q := r.URL.Query(); r.URL.Path == "/discover/movie" {
			pages[q.Get("page")] = true // "" for the first one
			if q.Get("sort_by") != "vote_count.desc" || q.Get("include_adult") != "false" {
				t.Errorf("asked %v", q)
			}
		} else if r.URL.Path == "/movie/9" || r.URL.Path == "/movie/6" {
			t.Errorf("asked %s", r.URL.Path)
		}
	}
	if len(pages) != popularPages {
		t.Errorf("%d pages", len(pages))
	}
	rows = readTab(New("k", "").ShowAdult(true), Tab{"person", "popular"}, rowsNow)
	if !slices.ContainsFunc(rows[0].People, func(p PersonSummary) bool { return p.Name == "Marked man" }) {
		t.Errorf("adult: %v", describe(rows, "acting"))
	}
}

// TestTrendingPeople: those of the titles of the week, in their order, who has two of
// them first; a series comes after the film of its place.
func TestTrendingPeople(t *testing.T) {
	of := func(m map[string]any, media string) fields { m["media_type"] = media; return m }
	calls := answer(t, map[string]any{
		"/trending/movie/week": fields{"results": []fields{film(1, "First", 5, nil), film(2, "Second", 5, nil), film(3, "Third", 5, nil), film(4, "Fourth", 5, nil)}},
		"/trending/tv/week": fields{"results": []fields{of(series(1, "The Late Show", 5, 0, []int{genreTalk}, nil), "tv"), of(series(2, "Contest", 5, 0, []int{genreReality}, nil), "tv"),
			of(series(3, "Drama", 5, 0, []int{18}, nil), "tv")}},
		"/movie/1": movie(0, castOf("A1", "A2"), crewOf("Director: D1", "Original Music Composer: C1", "Screenplay: W1")),
		"/movie/2": movie(0, castOf("B1", "Everywhere"), crewOf("Director: B1|Acting", "Original Music Composer: C2")),
		"/movie/3": movie(0, castOf("Everywhere"), crewOf("Director: D3", "Original Music Composer: C1")),
		"/tv/3/aggregate_credits": fields{"cast": castOf("S1", "S2"), "crew": []fields{
			with(someone("Few episodes", "Directing"), "Director", 1), with(someone("Many episodes", "Directing"), "Director", 6), with(someone("S music", "Sound"), "Original Music Composer", 8),
			with(someone("S producer", "Production"), "Producer", 8), with(someone("S writer", "Writing"), "Writer", 5), with(someone("S author", "Writing"), "Novel", 8)}},
		"/person/" + strconv.Itoa(someone("A1", "")["id"].(int)): fields{"id": 1, "name": "A1", "known_for_department": "Acting", "combined_credits": fields{
			"cast": []fields{film(50, "Small", 5, nil), film(51, "Classic", 5000, nil), film(52, "Hit", 900, nil), film(53, "Other", 700, nil)},
			"crew": []fields{film(54, "Directed", 9000, crew("Directing", "Director"))}}},
		"/person/" + strconv.Itoa(someone("W1", "")["id"].(int)): fields{"id": 2, "name": "W1", "known_for_department": "Writing", "combined_credits": fields{
			"crew": []fields{film(60, "From the book", 9000, crew("Writing", "Novel")), film(61, "Written", 100, crew("Writing", "Screenplay")), series(62, "Created", 50, 3, nil, crew("Creator", "Creator"))}}},
	})
	rows := readTab(New("k", ""), Tab{"person", "trending"}, rowsNow)
	if rows[0].Error != "" {
		t.Fatal(rows[0].Error)
	}
	check(t, "actors", describe(rows, "acting"), "Everywhere (Second, Third)", "A1 (Classic, Hit, Other)", "B1 (Second)", "A2 (First)", "S1 (Drama)", "S2 (Drama)")
	check(t, "directors", describe(rows, "directing"), "D1 (First)", "D3 (Third)", "Many episodes (Drama)", "Few episodes (Drama)", "B1 (Second)")
	check(t, "composers", describe(rows, "music"), "C1 (First, Third)", "C2 (Second)", "S music (Drama)")
	check(t, "writers", describe(rows, "writing"), "W1 (Written, Created)", "S writer (Drama)")
	for _, r := range *calls {
		if strings.HasPrefix(r.URL.Path, "/tv/1/") || strings.HasPrefix(r.URL.Path, "/tv/2/") {
			t.Errorf("asked %s", r.URL.Path)
		}
	}
}

func with(p fields, job string, episodes int) fields {
	p["jobs"] = []fields{{"job": job, "episode_count": episodes}}
	return p
}

// TestPeopleErrors: some credits missing change nothing; without the lists, or with
// too few credits, every row says why.
func TestPeopleErrors(t *testing.T) {
	var results []fields
	answers := map[string]any{}
	for i := 1; i <= 10; i++ {
		results = append(results, film(i, fmt.Sprint("F", i), 100-i, nil))
		answers[fmt.Sprint("/movie/", i)] = movie(0, castOf(fmt.Sprint("A", i)), crewOf(fmt.Sprint("Director: D", i), fmt.Sprint("Original Music Composer: C", i)))
	}
	answers["/trending/movie/week"], answers["/trending/tv/week"] = fields{"results": results}, fields{"results": []fields{}}
	missing := func(n int) {
		left := maps.Clone(answers)
		for i := 1; i <= n; i++ {
			delete(left, fmt.Sprint("/movie/", i))
		}
		if n < 0 {
			delete(left, "/trending/movie/week")
		}
		answer(t, left)
	}
	missing(2)
	if rows := readTab(New("k", ""), Tab{"person", "trending"}, rowsNow); rows[0].Error != "" || len(rows[0].People) != 8 {
		t.Errorf("%+v", rows[0])
	}
	for _, n := range []int{3, -1} {
		missing(n)
		rows := readTab(New("k", ""), Tab{"person", "trending"}, rowsNow)
		if len(rows) != 4 {
			t.Fatal(rows)
		}
		for _, r := range rows {
			if r.Error == "" || len(r.People) != 0 || r.Items == nil {
				t.Errorf("%d missing: %+v", n, r)
			}
		}
	}
}

// TestPeopleKept: the rows of the people are kept like the others, and read again
// once a day.
func TestPeopleKept(t *testing.T) {
	f := newSlowTMDB(t)
	file := filepath.Join(t.TempDir(), "discover.json")
	tab := Tab{"person", "trending"}
	look := func(d *Discover) []Row {
		t.Helper()
		rows, err := tabOf(context.Background(), d, New("key", "fr-FR"), tab)
		if err != nil || len(rows) != 4 || rows[3].Title != "Writers" || rows[0].Title != "Actors" || rows[1].Title != "Directors" || rows[2].Title != "Composers" {
			t.Fatalf("%+v, %v", rows, err)
		}
		return rows
	}
	d := openDiscover(t, file)
	rows := look(d)
	for _, r := range rows {
		if len(r.People) != RowSize || !strings.HasPrefix(r.People[0].KnownFor[0], "Known ") && r.Key != "directing" && r.Key != "writing" {
			t.Errorf("%+v", r)
		}
	}
	settled(t, d)
	f.asked()
	f.series.Store(1)
	start := wallClock()
	for _, x := range []struct {
		age  time.Duration
		read bool
	}{{0, false}, {23 * time.Hour, false}, {25 * time.Hour, true}} {
		d = openDiscover(t, file)
		d.now = func() time.Time { return start.Add(x.age) }
		if again := look(d); again[0].People[0].ID != rows[0].People[0].ID {
			t.Errorf("%s: the rows kept are not shown", x.age)
		}
		settled(t, d)
		if lists, _ := f.asked(); lists > 0 != x.read {
			t.Errorf("%s: %d requests", x.age, lists)
		}
		if next := look(d); next[0].People[0].ID != rows[0].People[0].ID != x.read {
			t.Errorf("%s, next visit: %+v", x.age, next[0].People[0])
		}
	}

	// the file written by a version without the people: read again
	var kept discoverFile
	data, _ := os.ReadFile(file)
	if err := json.Unmarshal(data, &kept); err != nil || len(kept.Tabs) != 1 {
		t.Fatal(err, len(kept.Tabs))
	}
	for _, x := range kept.Tabs {
		for i := range x.Rows {
			x.Rows[i].People = nil
		}
	}
	if err := writeFile(file, kept); err != nil {
		t.Fatal(err)
	}
	if rows := look(openDiscover(t, file)); len(rows[0].People) != RowSize {
		t.Errorf("%+v", rows[0])
	}
}

// TestPeopleAhead: the people are read after the films and the series.
func TestPeopleAhead(t *testing.T) {
	f := newSlowTMDB(t)
	d := openDiscover(t, filepath.Join(t.TempDir(), "discover.json"))
	c := New("key", "fr-FR")
	hold := make(chan struct{})
	f.hold = hold
	if _, err := tabOf(context.Background(), d, c, Tab{"tv", "trending"}); err != nil {
		t.Fatal(err)
	}
	f.asked()
	done := make(chan []Row)
	go func() {
		rows, _ := d.Ahead(context.Background(), c, Tab{"person", "trending"})
		done <- rows
	}()
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	for _, p := range f.paths {
		if !strings.HasSuffix(p, "/images") {
			t.Errorf("%s asked before the end of the series", p)
		}
	}
	f.mu.Unlock()
	close(hold)
	if rows := <-done; len(rows) != 3 || len(rows[2].People) != RowSize {
		t.Errorf("%+v", rows)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for u := range c.cache {
		if strings.Contains(u, "credits") {
			t.Errorf("kept in memory: %s", u)
		}
	}
}
