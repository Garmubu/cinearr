package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cinearr/internal/model"
)

// ticks plays from a position for some seconds, read each second.
func ticks(v *viewing, now *time.Time, from, seconds, duration, speed float64) (watched bool) {
	for s := 0.0; s <= seconds; s++ {
		watched = v.see(*now, from+s*speed, duration, speed) || watched
		*now = now.Add(time.Second)
	}
	return watched
}

func TestViewing(t *testing.T) {
	const film = 6000.0
	now := time.Now()
	for name, tc := range map[string]struct {
		play func(v *viewing) bool
		want bool
	}{
		"to the end":    {func(v *viewing) bool { return ticks(v, &now, 0, 5400, film, 1) }, true},
		"not to 90 %":   {func(v *viewing) bool { return ticks(v, &now, 0, 5390, film, 1) }, false},
		"at 1.5":        {func(v *viewing) bool { return ticks(v, &now, 0, 3600, film, 1.5) }, true},
		"straight end":  {func(v *viewing) bool { return ticks(v, &now, 5950, 40, film, 1) }, false},
		"start and end": {func(v *viewing) bool { return ticks(v, &now, 0, 60, film, 1) || ticks(v, &now, 5900, 90, film, 1) }, false},
		"minutes, jump": {func(v *viewing) bool { return ticks(v, &now, 0, 185, film, 1) || ticks(v, &now, 5900, 5, film, 1) }, true},
		"small jumps": {func(v *viewing) bool {
			w := false
			for p := 0.0; p < film; p += 5 { // the arrow key held down
				w = v.see(now, p, film, 1) || w
				now = now.Add(100 * time.Millisecond)
			}
			return w
		}, false},
		"duration not known": {func(v *viewing) bool { return ticks(v, &now, 0, 6000, 0, 1) }, false},
		"short film":         {func(v *viewing) bool { return ticks(v, &now, 0, 230, 240, 1) }, true},
		"short film, end":    {func(v *viewing) bool { return ticks(v, &now, 200, 38, 240, 1) }, false},
		"paused at the end":  {func(v *viewing) bool { return ticks(v, &now, 5900, 3000, film, 0) }, false},
		"in two parts": {func(v *viewing) bool {
			if ticks(v, &now, 5000, 100, film, 1) {
				return false
			}
			next := viewing{played: v.played}
			return ticks(&next, &now, 5340, 100, film, 1)
		}, true},
	} {
		if got := tc.play(&viewing{}); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// moves sets the position the fake player gives.
func (p *fakePlayer) moves(pos, duration, speed float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.props["time-pos"], p.props["duration"], p.props["speed"] = pos, duration, speed
}

func TestWatchedInPlayer(t *testing.T) {
	lookEvery = 20 * time.Millisecond
	t.Cleanup(func() { lookEvery = time.Second })
	a := testApp(t)
	opened := useFakePlayer(t, a)
	video, _ := playedFilm(t, a)
	files, _ := os.ReadDir(filepath.Dir(video))
	film := func() model.Movie { m, _ := a.Store.Movie(7); return m }
	play := func(r Ref) *fakePlayer {
		t.Helper()
		if err := a.Play(r, false, SubtitleChoice{}, ""); err != nil {
			t.Fatal(err)
		}
		return opened()
	}
	// at 1000 times the speed: 20 s of film at each look
	run := func(p *fakePlayer, from, to, duration float64) {
		for pos := from; pos < to; pos += 10 {
			p.moves(pos, duration, 1000)
			time.Sleep(10 * time.Millisecond)
		}
	}
	closed := func() {
		t.Helper()
		until(t, "player closed", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.playings) == 0 })
	}

	// straight to the end, then two parts of the film
	p := play(MovieRef(7))
	p.moves(5990, 6000, 1)
	time.Sleep(100 * time.Millisecond)
	p.conn.Close()
	closed()
	if m := film(); !m.Watched.IsZero() {
		t.Error("watched without being played")
	}
	p = play(MovieRef(7))
	run(p, 0, 150, 6000)
	p.conn.Close()
	closed()
	if m := film(); !m.Watched.IsZero() || m.Played < 80 || m.Played > 160 {
		t.Errorf("first part: %+v", m.Viewing)
	}
	p = play(MovieRef(7))
	run(p, 5300, 5480, 6000)
	until(t, "watched", func() bool { return !film().Watched.IsZero() })
	if film().Played != 0 {
		t.Error("time played kept once watched")
	}
	// the mark taken away during the film does not come back
	_ = a.SetWatched(MovieRef(7), false)
	run(p, 5500, 5700, 6000)
	p.conn.Close()
	closed()
	if m := film(); m.Viewing != (model.Viewing{}) {
		t.Errorf("marked again: %+v", m.Viewing)
	}
	// nothing else changed
	if now, _ := os.ReadDir(filepath.Dir(video)); len(now) != len(files) || film().File == nil || film().Status != model.StatusAvailable {
		t.Error("the mark changed the files or the state")
	}

	// turned off
	s := a.Store.Settings()
	s.Player.NoAutoWatched = true
	_ = a.Store.SaveSettings(s)
	p = play(MovieRef(7))
	run(p, 5000, 5800, 6000)
	p.conn.Close()
	closed()
	if m := film(); m.Viewing != (model.Viewing{}) {
		t.Errorf("marked while turned off: %+v", m.Viewing)
	}
	s.Player.NoAutoWatched = false
	_ = a.Store.SaveSettings(s)

	// a file with two episodes
	f := func() *model.MovieFile { return &model.MovieFile{Path: video} }
	_ = a.Store.PutSeries(model.Series{TmdbID: 3, Title: "S", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, File: f()}, {Season: 1, Number: 2, File: f()}, {Season: 1, Number: 3, File: &model.MovieFile{Path: "other"}}}}}})
	p = play(EpisodeRef(3, 1, 2))
	run(p, 2400, 2990, 3000)
	until(t, "episode watched", func() bool { s, _ := a.Store.Series(3); return !s.Episode(1, 2).Watched.IsZero() })
	x, _ := a.Store.Series(3)
	if x.Episode(1, 1).Watched.IsZero() || !x.Episode(1, 3).Watched.IsZero() {
		t.Errorf("%+v", x.Seasons[0].Episodes)
	}
}

func TestWatchedByHand(t *testing.T) {
	a := testApp(t)
	video, _ := playedFilm(t, a)
	if err := a.SetWatched(MovieRef(7), true); err != nil {
		t.Fatal(err)
	}
	m, _ := a.Store.Movie(7)
	first := m.Watched
	_ = a.SetWatched(MovieRef(7), true)
	if m, _ = a.Store.Movie(7); first.IsZero() || !m.Watched.Equal(first) {
		t.Errorf("%v then %v", first, m.Watched)
	}
	past, future := "2001-01-01", time.Now().AddDate(1, 0, 0).Format("2006-01-02")
	_ = a.Store.PutSeries(model.Series{TmdbID: 3, Title: "S", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, AirDate: past, File: &model.MovieFile{Path: video}}, {Season: 1, Number: 2, AirDate: past}, {Season: 1, Number: 3, AirDate: future}}}}})
	watched := func() (out [3]bool) {
		s, _ := a.Store.Series(3)
		for i := range out {
			out[i] = !s.Seasons[0].Episodes[i].Watched.IsZero()
		}
		return out
	}
	if err := a.SetWatched(EpisodeRef(3, 1, 2), true); err != nil || watched() != [3]bool{false, true, false} {
		t.Error(err, watched())
	}
	if err := a.SetSeasonWatched(3, 1, true); err != nil || watched() != [3]bool{true, true, false} {
		t.Error("the season, without the episode not aired:", err, watched())
	}
	if err := a.SetSeasonWatched(3, 1, false); err != nil || watched() != [3]bool{} {
		t.Error(err, watched())
	}
	for _, err := range []error{a.SetWatched(MovieRef(8), true), a.SetWatched(EpisodeRef(3, 1, 9), true), a.SetWatched(EpisodeRef(4, 1, 1), true),
		a.SetSeasonWatched(3, 2, true), a.SetSeasonWatched(4, 1, true)} {
		if err == nil {
			t.Error("marked what does not exist")
		}
	}
}

// The mark stays when the information is reloaded, and goes with the film.
func TestWatchedKept(t *testing.T) {
	useTMDB(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie/7":
			_, _ = w.Write([]byte(`{"id":7,"title":"Nouveau titre","release_date":"2001-05-01"}`))
		case "/tv/3":
			_, _ = w.Write([]byte(`{"id":3,"name":"S","seasons":[{"season_number":1,"episode_count":1}]}`))
		case "/tv/3/season/1":
			_, _ = w.Write([]byte(`{"season_number":1,"episodes":[{"season_number":1,"episode_number":1,"name":"Pilot","air_date":"2001-01-01"}]}`))
		default:
			http.NotFound(w, r)
		}
	})))
	a := testApp(t)
	s := a.Store.Settings()
	s.TMDBKey = "k"
	_ = a.Store.SaveSettings(s)
	playedFilm(t, a)
	_ = a.Store.PutSeries(model.Series{TmdbID: 3, Title: "S", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Season: 1, Number: 1}}}}})
	_ = a.SetWatched(MovieRef(7), true)
	_ = a.SetWatched(EpisodeRef(3, 1, 1), true)
	ctx := context.Background()
	if err := a.RefreshMovie(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if err := a.RefreshSeries(ctx, 3); err != nil {
		t.Fatal(err)
	}
	m, _ := a.Store.Movie(7)
	x, _ := a.Store.Series(3)
	if e := x.Episode(1, 1); m.Watched.IsZero() || m.Title != "Nouveau titre" || e.Watched.IsZero() || e.Title != "Pilot" {
		t.Errorf("%+v %+v", m.Viewing, e)
	}
	// not in the files of those who do not use it
	b, _ := json.Marshal(model.Movie{Title: "x"})
	var fields map[string]any
	_ = json.Unmarshal(b, &fields)
	if _, ok := fields["watched"]; ok {
		t.Errorf("%s", b)
	}
	if err := a.DeleteMovie(ctx, 7, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddMovie(ctx, 7, false); err != nil {
		t.Fatal(err)
	}
	if m, _ := a.Store.Movie(7); !m.Watched.IsZero() {
		t.Error("watched after being added again")
	}
}
