package app

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/cast"
	"cinearr/internal/cast/casttest"
	"cinearr/internal/model"
)

// livingRoom is a library with the film 1 and the episode 1 of the series 2, next to a
// television. A second of the cast lasts 20 ms.
func livingRoom(t *testing.T, tv *casttest.Television) *App {
	t.Helper()
	if err := tv.Start(); err != nil {
		t.Fatal(err)
	}
	old := cast.System
	cast.System = tv.Network()
	a := testApp(t)
	a.second = 20 * time.Millisecond
	t.Cleanup(func() { a.StopCast(); tv.Off(); cast.System = old })
	s := a.Store.Settings()
	s.SetupDone, s.Player.Cast = true, true
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := func(name string) *model.MovieFile {
		p := filepath.Join(dir, name)
		touchSize(t, p, 5000)
		return &model.MovieFile{Path: p, Size: 5000}
	}
	film := file("Film.mkv")
	sub := filepath.Join(dir, "Film.fr.srt")
	write(t, sub, []byte("1\n00:00:01,000 --> 00:00:02,000\n\xc9lan\n")) // not in UTF-8
	_ = a.Store.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Year: 2020, Status: model.StatusAvailable, File: film, Subtitles: []model.SubtitleFile{
		{Path: sub, Language: "fr", Delay: model.SubtitleDelay{Seconds: 1.5, Of: delayMark(film.Path, sub)}},
		{Path: filepath.Join(dir, "missing.srt"), Language: "en"}}})
	_ = a.Store.PutSeries(model.Series{TmdbID: 2, Title: "Serie", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, Title: "One", Status: model.StatusAvailable, File: file("Serie.S01E01.mkv")}, {Season: 1, Number: 2}}}}})
	return a
}

// theTelevision searches the televisions, and gives the id of the DLNA one.
func theTelevision(t *testing.T, a *App) string {
	t.Helper()
	for range 5 {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(200*time.Millisecond, cancel) // it does not take its time
		list, err := a.CastDevices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range list {
			if d.Kind == "DLNA" {
				return d.ID
			}
		}
	}
	t.Fatal("no television found")
	return ""
}

// TestCast: a film and an episode are played on the television, with its remote control in
// the interface.
func TestCast(t *testing.T) {
	tv := &casttest.Television{Name: "Salon", Speed: 50}
	a := livingRoom(t, tv)
	id := theTelevision(t, a)
	if a.Cast() != nil {
		t.Fatalf("already playing: %+v", a.Cast())
	}
	if err := a.StartCast(t.Context(), MovieRef(1), id, SubtitleChoice{Set: true, Index: 0}); err != nil {
		t.Fatal(err)
	}
	shows := func(what string, ok func(CastStatus) bool) {
		t.Helper()
		eventually(t, what, func() bool { c := a.Cast(); return c != nil && ok(*c) })
	}
	shows("the film", func(c CastStatus) bool { return c.State == cast.Playing && c.Position > 0 && c.Volume == 10 })
	if c := a.Cast(); c.Movie != 1 || c.Title != "Film (2020)" || c.Device != "Salon" || c.Duration != 5400 || c.Error != "" {
		t.Errorf("status: %+v", c)
	}
	if _, _, _, _, subtitle := tv.Given(); !strings.Contains(subtitle, "00:00:02,500 --> 00:00:03,500\r\nÉlan") {
		t.Errorf("subtitle: %q", subtitle)
	}
	order := func(action string, value float64) {
		t.Helper()
		if err := a.ControlCast(t.Context(), action, value); err != nil {
			t.Fatal(err)
		}
	}
	order("pause", 0)
	shows("the pause", func(c CastStatus) bool { return c.State == cast.Paused })
	order("seek", 2000)
	shows("the position", func(c CastStatus) bool { return c.Position == 2000 })
	order("volume", 30)
	shows("the volume", func(c CastStatus) bool { return c.Volume == 30 })
	order("resume", 0)
	shows("the film again", func(c CastStatus) bool { return c.State == cast.Playing && c.Position > 2000 })
	if err := a.ControlCast(t.Context(), "dance", 0); err == nil {
		t.Error("an unknown order is followed")
	}

	// an episode takes its place
	if err := a.StartCast(t.Context(), EpisodeRef(2, 1, 1), id, SubtitleChoice{}); err != nil {
		t.Fatal(err)
	}
	shows("the episode", func(c CastStatus) bool {
		return c.Series == 2 && c.Episode == 1 && c.Title == "Serie - S01E01 - One" && c.State == cast.Playing
	})
	uri, _, _, _, subtitle := tv.Given()
	if subtitle != "" {
		t.Errorf("a subtitle that was not chosen: %q", subtitle)
	}
	order("stop", 0)
	if state, _, _ := tv.Shows(); a.Cast() != nil || state != "STOPPED" {
		t.Errorf("after the end: %+v, the television is %s", a.Cast(), state)
	}
	if resp, err := http.Get(uri); err == nil {
		resp.Body.Close()
		t.Errorf("the server still answers: %s", resp.Status)
	}
	if err := a.ControlCast(t.Context(), "pause", 0); err == nil {
		t.Error("an order without a playback")
	}
	if got := len(historyOf(a, "played")); got != 2 {
		t.Errorf("%d lines in the history", got)
	}
}

// TestCastRefused: what cannot be sent, and why.
func TestCastRefused(t *testing.T) {
	a := livingRoom(t, &casttest.Television{})
	id := theTelevision(t, a)
	text := filepath.Join(t.TempDir(), "Text.mkv")
	write(t, text, []byte("not a video, whatever its name says"))
	_ = a.Store.PutMovie(model.Movie{TmdbID: 3, Title: "Text", File: &model.MovieFile{Path: text}})
	none := SubtitleChoice{}
	for _, c := range []struct {
		name   string
		ref    Ref
		id     string
		choice SubtitleChoice
	}{
		{"another television", MovieRef(1), "uuid:other", none},
		{"a film that is not in the library", MovieRef(9), id, none},
		{"an episode without a file", EpisodeRef(2, 1, 2), id, none},
		{"a file that is not a video", MovieRef(3), id, none},
		{"a subtitle that does not exist", MovieRef(1), id, SubtitleChoice{Set: true, Index: 7}},
		{"a subtitle that is gone", MovieRef(1), id, SubtitleChoice{Set: true, Index: 1}},
	} {
		if err := a.StartCast(t.Context(), c.ref, c.id, c.choice); err == nil || a.Cast() != nil {
			t.Errorf("%s: %v, %+v", c.name, err, a.Cast())
		}
	}
}

// TestCastLost: a television that is switched off during the film ends the playback, with
// the reason, until the user closes it.
func TestCastLost(t *testing.T) {
	tv := &casttest.Television{Name: "Salon", Speed: 50}
	a := livingRoom(t, tv)
	if err := a.StartCast(t.Context(), MovieRef(1), theTelevision(t, a), SubtitleChoice{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the film", func() bool { c := a.Cast(); return c != nil && c.State == cast.Playing })
	tv.Off()
	eventually(t, "the end", func() bool { c := a.Cast(); return c != nil && c.State == cast.Ended })
	if c := a.Cast(); c.Error != "Salon no longer answers" || c.Title != "Film (2020)" {
		t.Errorf("status %+v", c)
	}
	if err := a.ControlCast(t.Context(), "stop", 0); err != nil || a.Cast() != nil {
		t.Errorf("%v, %+v", err, a.Cast())
	}
}

// TestCastWatched: a film played on the television is watched by the rule of the Cinearr
// player; what was played of another one is kept.
func TestCastWatched(t *testing.T) {
	tv := &casttest.Television{Speed: 2, Seconds: 20}
	a := livingRoom(t, tv)
	id := theTelevision(t, a)
	play := func(r Ref) {
		t.Helper()
		if err := a.StartCast(t.Context(), r, id, SubtitleChoice{}); err != nil {
			t.Fatal(err)
		}
	}
	viewing := func(r Ref) model.Viewing { v, _ := a.viewingOf(r); return v }
	play(EpisodeRef(2, 1, 1))
	eventually(t, "the start", func() bool { c := a.Cast(); return c != nil && c.Position >= 2 })
	if err := a.ControlCast(t.Context(), "seek", 18); err != nil { // straight to the end
		t.Fatal(err)
	}
	eventually(t, "the end", func() bool { return a.Cast() == nil })
	eventually(t, "what was played", func() bool { return viewing(EpisodeRef(2, 1, 1)).Played > 0 })
	if v := viewing(EpisodeRef(2, 1, 1)); !v.Watched.IsZero() {
		t.Errorf("the episode: %+v", v)
	}
	tv.Do(func() { tv.Seconds = 10 })
	play(MovieRef(1))
	eventually(t, "the end", func() bool { return a.Cast() == nil })
	if v := viewing(MovieRef(1)); v.Watched.IsZero() {
		t.Errorf("the film: %+v", v)
	}
}

// TestCastOff: while the option is off, nothing goes to the network and no port is open,
// whatever is asked.
func TestCastOff(t *testing.T) {
	tv, chromecast := &casttest.Television{}, &casttest.Chromecast{}
	a := livingRoom(t, tv)
	if err := chromecast.Start(); err != nil {
		t.Fatal(err)
	}
	defer chromecast.Off()
	cast.System = casttest.Together(tv, chromecast)
	id := theTelevision(t, a)
	if err := a.StartCast(t.Context(), MovieRef(1), id, SubtitleChoice{}); err != nil {
		t.Fatal(err)
	}
	with := sockets(t)
	a.StopCast()
	s := a.Store.Settings()
	s.Player.Cast = false
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	packets, open := tv.Packets(), sockets(t)
	searches, _, _ := chromecast.Counts()
	if runtime.GOOS == "linux" && len(open) >= len(with) {
		t.Errorf("open during the film: %d, after it: %d", len(with), len(open))
	}
	if _, err := a.CastDevices(t.Context()); err == nil {
		t.Error("the televisions are searched")
	}
	if err := a.StartCast(t.Context(), MovieRef(1), id, SubtitleChoice{}); err == nil {
		t.Error("the film is sent")
	}
	if err := a.ControlCast(t.Context(), "pause", 0); err == nil {
		t.Error("an order is given")
	}
	if a.Cast() != nil {
		t.Errorf("status %+v", a.Cast())
	}
	time.Sleep(200 * time.Millisecond)
	if n := tv.Packets() - packets; n != 0 {
		t.Errorf("%d packets sent", n)
	}
	if n, connections, _ := chromecast.Counts(); n != searches || connections != 0 {
		t.Errorf("%d searches of the Chromecasts, %d connections", n-searches, connections)
	}
	if now := sockets(t); !slices.Equal(now, open) {
		t.Errorf("sockets: %v, then %v", open, now)
	}
}

// sockets are those that this program has open, where the system tells (Linux).
func sockets(t *testing.T) (list []string) {
	t.Helper()
	entries, _ := os.ReadDir("/proc/self/fd")
	for _, e := range entries {
		if to, err := os.Readlink("/proc/self/fd/" + e.Name()); err == nil && strings.HasPrefix(to, "socket:") {
			list = append(list, to)
		}
	}
	slices.Sort(list)
	return list
}
