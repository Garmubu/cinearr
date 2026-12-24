package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/player"
)

// ---------------------------------------------------------------------------
// The player of the tests

// fakePlayerProcess is this test program started as the Cinearr player: it
// joins its JSON interface to the test, which plays the part of mpv.
func fakePlayerProcess(test string) {
	for _, a := range os.Args {
		if addr, ok := strings.CutPrefix(a, "--input-ipc-server="); ok {
			l, err := net.Listen("unix", addr)
			if err != nil {
				return
			}
			c, err := l.Accept()
			if err != nil {
				return
			}
			t, err := net.Dial("unix", test)
			if err != nil {
				return
			}
			args, _ := json.Marshal(os.Args[1:])
			_, _ = t.Write(append(args, '\n'))
			go func() {
				_, _ = io.Copy(t, c) // Cinearr left: the film goes on
				_, _ = t.Write([]byte("{\"command\":[\"cinearr left\"]}\n"))
			}()
			_, _ = io.Copy(c, t)
			_, _ = io.Copy(io.Discard, t) // until the test closes the player
			return
		}
	}
}

// fakePlayer is mpv, seen by Cinearr.
type fakePlayer struct {
	t     *testing.T
	conn  net.Conn
	args  []string
	mu    sync.Mutex
	props map[string]any
	seen  [][]any // commands received
}

// useFakePlayer makes the fake player the one of the settings, and returns
// the function that waits for its next start.
func useFakePlayer(t *testing.T, a *App) (opened func() *fakePlayer) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake player listens on a Unix socket; TestInstalledPlayer covers Windows")
	}
	dir, err := os.MkdirTemp("", "cp") // short: the path of a Unix socket is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	exe := filepath.Join(dir, "cinearr-player")
	self, _ := os.Executable()
	if err := os.Symlink(self, exe); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "test"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	t.Setenv("CINEARR_FAKE_PLAYER", l.Addr().String())
	setPlayer(t, a, exe)
	players := make(chan *fakePlayer, 4)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			p := &fakePlayer{t: t, conn: c, props: map[string]any{"mpv-version": "mpv fake"}}
			r := bufio.NewReader(c)
			line, _ := r.ReadBytes('\n')
			_ = json.Unmarshal(line, &p.args)
			players <- p
			go p.run(r)
		}
	}()
	return func() *fakePlayer {
		t.Helper()
		select {
		case p := <-players:
			t.Cleanup(func() { p.conn.Close() })
			return p
		case <-time.After(10 * time.Second):
			t.Fatal("no player opened")
			return nil
		}
	}
}

func setPlayer(t *testing.T, a *App, exe string) {
	t.Helper()
	s := a.Store.Settings()
	s.Player.Kind, s.Player.Path = player.Custom, exe
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close) // what was set in the player is saved before the folder goes
}

func (p *fakePlayer) run(r *bufio.Reader) {
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var q struct {
			Command   []any `json:"command"`
			RequestID int64 `json:"request_id"`
		}
		if json.Unmarshal(line, &q) != nil || len(q.Command) == 0 {
			continue
		}
		p.mu.Lock()
		p.seen = append(p.seen, q.Command)
		answer := map[string]any{"request_id": q.RequestID, "error": "success"}
		if q.Command[0] == "get_property" {
			answer["data"] = p.props[q.Command[1].(string)]
		}
		p.mu.Unlock()
		p.write(answer)
	}
}

func (p *fakePlayer) write(v any) {
	b, _ := json.Marshal(v)
	_, _ = p.conn.Write(append(b, '\n'))
}

// say is a message of the script of the player.
func (p *fakePlayer) say(args ...string) {
	p.write(map[string]any{"event": "client-message", "args": append([]string{"cinearr"}, args...)})
}

// option is a script option of the command line.
func (p *fakePlayer) option(name string) string {
	for _, a := range p.args {
		if v, ok := strings.CutPrefix(a, "--script-opts-append=cinearr_ui-"+name+"="); ok {
			return v
		}
	}
	return ""
}

// ids are the ids of the subtitles given to the player, by file name or
// number, and delays those kept.
func (p *fakePlayer) tracks() (ids map[string]string, delays map[string]float64) {
	var list []player.Track
	if err := json.Unmarshal([]byte(p.option("tracks")), &list); err != nil {
		p.t.Fatal(err)
	}
	ids, delays = map[string]string{}, map[string]float64{}
	for _, x := range list {
		name := fmt.Sprint(x.Number)
		if x.Path != "" {
			name = filepath.Base(x.Path)
		}
		ids[name], delays[name] = x.ID, x.Delay
	}
	return ids, delays
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

// playedFilm puts a film with a subtitle file and two tracks inside its video
// in the library.
func playedFilm(t *testing.T, a *App) (video, srt string) {
	t.Helper()
	data, err := os.ReadFile("testdata/film.mkv")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "Le Fabuleux Destin (2001)")
	_ = os.MkdirAll(dir, 0o755)
	video, srt = filepath.Join(dir, "Film d’été.mkv"), filepath.Join(dir, "Film d’été.fr.srt")
	_ = os.WriteFile(video, data, 0o644)
	_ = os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:03:00,000\nBonjour\n"), 0o644)
	m := model.Movie{TmdbID: 7, Title: "Film d’été", Year: 2001, Status: model.StatusAvailable, File: &model.MovieFile{Path: video, Size: int64(len(data))},
		Subtitles: []model.SubtitleFile{{Path: srt, Language: "fr"}}}
	readTracks(m.File)
	if len(m.File.Embedded) != 2 {
		t.Fatalf("%+v", m.File)
	}
	if err := a.Store.PutMovie(m); err != nil {
		t.Fatal(err)
	}
	return video, srt
}

// ---------------------------------------------------------------------------
// Delays

func TestSubtitleDelay(t *testing.T) {
	a := testApp(t)
	opened := useFakePlayer(t, a)
	video, srt := playedFilm(t, a)
	play := func() (*fakePlayer, map[string]string, map[string]float64) {
		t.Helper()
		if err := a.Play(MovieRef(7), false, SubtitleChoice{}, ""); err != nil {
			t.Fatal(err)
		}
		p := opened()
		ids, delays := p.tracks()
		return p, ids, delays
	}
	kept := func() (file, first, second float64) {
		m, _ := a.Store.Movie(7)
		return m.Subtitles[0].Delay.Seconds, m.File.Embedded[0].Delay.Seconds, m.File.Embedded[1].Delay.Seconds
	}
	want := func(what string, file, first, second float64) {
		t.Helper()
		until(t, what, func() bool { x, y, z := kept(); return x == file && y == first && z == second })
	}

	p, ids, delays := play()
	name := filepath.Base(srt)
	if len(ids) != 3 || ids[name] == "" || ids["1"] == "" || ids["2"] == "" || delays[name] != 0 {
		t.Fatalf("%v %v", ids, delays)
	}
	if !slices.Contains(p.args, "--watch-later-options-remove=sub-delay") {
		t.Error("mpv keeps the delay with the position too")
	}
	p.say("delay", ids[name], "1.200")
	want("delay of the file", 1.2, 0, 0)
	p.say("delay", ids["2"], "-0.35")
	want("delay of a track", 1.2, 0, -0.35)
	// nothing but a number for a subtitle given to the player
	for _, m := range [][]string{{"delay", "99", "5"}, {"delay", srt, "5"}, {"delay", ids["1"], "abc"}, {"delay", ids["1"], "NaN"}, {"delay", ids["1"], "Inf"},
		{"delay", ids["1"], "1e9"}, {"delay", ids["1"]}, {"delete", srt}, {}} {
		p.say(m...)
	}
	p.write(map[string]any{"event": "client-message", "args": []string{"other-script", "delay", ids["1"], "3"}})
	// killed right after a change
	p.say("delay", ids[name], "1.3")
	p.say("delay", ids[name], "1.4")
	p.conn.Close()
	want("last value of a player killed", 1.4, 0, -0.35)

	// given back at the next start, and set to zero
	p, ids, delays = play()
	if delays[name] != 1.4 || delays["1"] != 0 || delays["2"] != -0.35 {
		t.Errorf("%v", delays)
	}
	p.say("delay", ids[name], "0.000")
	want("reset", 0, 0, -0.35)
	p.say("delay", ids[name], "2")
	want("set again", 2, 0, -0.35)
	p.conn.Close()

	// a subtitle replaced loses its delay, not the others
	_ = os.WriteFile(srt, []byte("1\n00:00:02,000 --> 00:03:00,000\nAutre texte\n"), 0o644)
	p, ids, delays = play()
	if delays[name] != 0 || delays["2"] != -0.35 {
		t.Errorf("file replaced: %v", delays)
	}
	if !a.SyncMovieSubtitles(7) {
		t.Error("nothing changed on the page")
	}
	want("page of the film", 0, 0, -0.35)
	p.say("delay", ids[name], "0.5")
	want("new file", .5, 0, -0.35)
	p.conn.Close()

	// so do all when the video is replaced
	data, _ := os.ReadFile(video)
	_ = os.WriteFile(video, append(data, 0), 0o644)
	p, _, delays = play()
	if delays[name] != 0 || delays["2"] != 0 {
		t.Errorf("video replaced: %v", delays)
	}
	p.conn.Close()
	a.SyncMovieSubtitles(7)
	want("video replaced", 0, 0, 0)

	// Cinearr closes first: the value is saved, the player goes on
	p, ids, _ = play()
	p.say("delay", ids[name], "0.7")
	until(t, "message read", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.playings) == 1
	})
	time.Sleep(100 * time.Millisecond)
	a.Close()
	if x, _, _ := kept(); x != 0.7 {
		t.Errorf("at the end of Cinearr: %v", x)
	}
	until(t, "player left alone", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.seen) > 0 && p.seen[len(p.seen)-1][0] == "cinearr left"
	})
	time.Sleep(100 * time.Millisecond)
	if _, err := p.conn.Write([]byte("\n")); err != nil {
		t.Errorf("the player was closed: %v", err)
	}
}

// A better release takes the place of the video: its subtitles are kept,
// not their delays.
func TestDelayAfterUpgrade(t *testing.T) {
	a := testApp(t)
	video, srt := playedFilm(t, a)
	a.keepDelay(MovieRef(7), video, playedSub{path: srt}, 1.5)
	m, _ := a.Store.Movie(7)
	if m.Subtitles[0].Delay.Seconds != 1.5 {
		t.Fatalf("%+v", m.Subtitles)
	}
	dest := filepath.Join(filepath.Dir(video), "Film d’été 4K.mkv")
	_ = os.WriteFile(dest, []byte("a better video"), 0o644)
	subs := a.replaceFile(m.File, dest, m.Subtitles)
	f := model.MovieFile{Path: dest}
	if len(subs) != 1 || !forgetDelays(&f, subs) || subs[0].Delay != (model.SubtitleDelay{}) {
		t.Errorf("%+v", subs)
	}
}

// A file that holds two episodes: the delay is the same for both.
func TestDelayDoubleEpisode(t *testing.T) {
	a := testApp(t)
	video, srt := playedFilm(t, a)
	f := func() *model.MovieFile { return &model.MovieFile{Path: video} }
	sub := func() []model.SubtitleFile { return []model.SubtitleFile{{Path: srt, Language: "fr"}} }
	_ = a.Store.PutSeries(model.Series{TmdbID: 3, Title: "S", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Season: 1, Number: 1, File: f(), Subtitles: sub()}, {Season: 1, Number: 2, File: f(), Subtitles: sub()}, {Season: 1, Number: 3}}}}})
	a.keepDelay(EpisodeRef(3, 1, 1), video, playedSub{path: srt}, 2)
	s, _ := a.Store.Series(3)
	for _, n := range []int{1, 2} {
		if d := s.Episode(1, n).Subtitles[0].Delay.Seconds; d != 2 {
			t.Errorf("episode %d: %v", n, d)
		}
	}
}

// ---------------------------------------------------------------------------
// The real player

// TestInstalledPlayer plays a film in the player really installed
// (CINEARR_TEST_PLAYER, set by tools/release/test-setup.ps1), as the
// interface does, and looks at what Cinearr keeps.
func TestInstalledPlayer(t *testing.T) {
	exe := os.Getenv("CINEARR_TEST_PLAYER")
	if exe == "" {
		t.Skip("CINEARR_TEST_PLAYER not set")
	}
	for _, resume := range []bool{true, false} {
		t.Run(fmt.Sprintf("delays, resume %v", resume), func(t *testing.T) {
			a := testApp(t)
			setPlayer(t, a, exe)
			s := a.Store.Settings()
			s.Player.Resume, s.Subtitles.Languages = resume, []string{"fr"}
			_ = a.Store.SaveSettings(s)
			playedFilm(t, a)
			p := open(t, a, SubtitleChoice{Set: true, Index: 0})
			p.delay(0)
			for i := 0; i < 12; i++ {
				p.do("script-message-to", "cinearr_ui", "menu-event", `{"type":"activate","value":"delay 0.1"}`)
			}
			p.delay(1.2)
			p.do("set_property", "sid", 1) // a track inside the video: its own delay
			p.delay(0)
			p.do("keypress", "z")
			p.delay(-.1)
			p.do("set_property", "sid", 3)
			p.delay(1.2)
			p.do("set_property", "sid", 2)
			p.delay(0)
			p.do("set_property", "sid", "no")
			p.do("set_property", "sid", 1)
			p.delay(-.1)
			p.quit()
			until(t, "saved", func() bool {
				m, _ := a.Store.Movie(7)
				return m.Subtitles[0].Delay.Seconds == 1.2 && m.File.Embedded[0].Delay.Seconds == -.1 && m.File.Embedded[1].Delay.Seconds == 0
			})
			p = open(t, a, SubtitleChoice{Set: true, Index: 0})
			p.delay(1.2)
			p.do("set_property", "sid", 1)
			p.delay(-.1)
			p.do("script-message-to", "cinearr_ui", "menu-event", `{"type":"activate","value":"delay reset"}`)
			p.delay(0)
			p.kill()
			until(t, "forgotten", func() bool {
				m, _ := a.Store.Movie(7)
				return m.Subtitles[0].Delay.Seconds == 1.2 && m.File.Embedded[0].Delay == model.SubtitleDelay{}
			})
		})
	}
	t.Run("watched", func(t *testing.T) {
		a := testApp(t)
		setPlayer(t, a, exe)
		playedFilm(t, a)
		watched := func() bool { m, _ := a.Store.Movie(7); return !m.Watched.IsZero() }
		s := a.Store.Settings()
		s.Player.Resume = false
		_ = a.Store.SaveSettings(s)
		p := open(t, a, SubtitleChoice{})
		p.do("seek", 235, "absolute", "exact")
		time.Sleep(2500 * time.Millisecond)
		if watched() {
			t.Error("watched without being played")
		}
		p.quit()
		p = open(t, a, SubtitleChoice{})
		p.do("set_property", "speed", 20) // the film lasts 240 s
		for i := 0; i < 60 && !watched(); i++ {
			time.Sleep(500 * time.Millisecond)
		}
		if !watched() {
			t.Error("not watched at the end")
		}
	})
	t.Run("search", func(t *testing.T) {
		i18n.SetLanguage("fr")
		defer i18n.SetLanguage("en")
		a := testApp(t)
		site := newSubtitleSite(t, a)
		setPlayer(t, a, exe)
		_, srt := playedFilm(t, a)
		p := open(t, a, SubtitleChoice{Set: true, Index: 0})
		menu := func(want string) {
			t.Helper()
			until(t, want, func() bool { return p.text("user-data/uosc/menu/type") == want })
			time.Sleep(200 * time.Millisecond)
		}
		choose := func(value string) {
			t.Helper()
			p.do("script-message-to", "cinearr_ui", "menu-event", `{"type":"activate","value":"`+value+`"}`)
		}
		p.do("script-message-to", "cinearr_ui", "menu-event", `{"type":"activate","value":"delay 1"}`)
		p.delay(1)
		p.do("script-binding", "cinearr_ui/subtitles")
		menu("cinearr-subtitles")
		p.shot("4-search-line")
		site.hold = make(chan struct{})
		choose("search open")
		menu("cinearr-search")
		p.shot("5-searching")
		close(site.hold)
		until(t, "results", func() bool { return p.p.results() == 3 })
		p.shot("6-results")
		// the first result is a complete subtitle in the first language
		choose("pick 1")
		until(t, "added", func() bool { return p.text("current-tracks/sub/external-filename") == srt })
		p.delay(0) // replaced: its delay is forgotten
		p.shot("7-added")
		choose("pick 3")
		until(t, "another one", func() bool { return p.text("current-tracks/sub/external-filename") != srt })
		choose("search back")
		menu("cinearr-subtitles")
		p.shot("8-back")
		var tracks []map[string]any
		_ = p.p.conn.Get(context.Background(), "track-list", &tracks)
		if len(tracks) != 5 { // the video, its two subtitles, two files
			t.Errorf("%d tracks: %v", len(tracks), tracks)
		}
		var paused bool
		if p.p.conn.Get(context.Background(), "pause", &paused) != nil || paused || p.number("time-pos") <= 0 {
			t.Error("the film stopped")
		}
		// Cinearr closes: the menu says so
		p.do("script-message-to", "cinearr_ui", "menu-event", `{"type":"activate","value":"search open"}`)
		menu("cinearr-search")
		p.quit()
	})
}

// results counts the subtitles found.
func (p *playing) results() (n int) {
	done := make(chan struct{})
	select {
	case p.back <- func() { n = len(p.found); close(done) }:
		<-done
	case <-time.After(time.Second):
	}
	return n
}

func (r realPlayer) text(name string) (v string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.p.conn.Get(ctx, name, &v)
	return v
}

// shot keeps a picture of the window, to look at it.
func (r realPlayer) shot(name string) {
	if d := os.Getenv("CINEARR_TEST_SHOTS"); d != "" {
		time.Sleep(700 * time.Millisecond)
		r.do("screenshot-to-file", filepath.Join(d, name+".png"), "window")
	}
}

// realPlayer is a film open in the real player.
type realPlayer struct {
	t *testing.T
	p *playing
}

func open(t *testing.T, a *App, c SubtitleChoice) realPlayer {
	t.Helper()
	if err := a.Play(MovieRef(7), false, c, ""); err != nil {
		t.Fatal(err)
	}
	r := realPlayer{t: t}
	until(t, "connection", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for p := range a.playings {
			r.p = p
		}
		return r.p != nil
	})
	t.Cleanup(func() { r.kill() })
	until(t, "film loaded", func() bool { return r.number("time-pos") >= 0 })
	r.do("set_property", "window-scale", 18) // the picture is tiny
	time.Sleep(500 * time.Millisecond)
	return r
}

func (r realPlayer) do(args ...any) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := r.p.conn.Command(ctx, args...); err != nil {
		r.t.Fatalf("%v: %v", args, err)
	}
}

func (r realPlayer) number(name string) float64 {
	v := -99.0
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.p.conn.Get(ctx, name, &v)
	return v
}

func (r realPlayer) delay(want float64) {
	r.t.Helper()
	until(r.t, fmt.Sprintf("delay %v", want), func() bool { d := r.number("sub-delay") - want; return d < .0001 && d > -.0001 })
	time.Sleep(100 * time.Millisecond) // the script takes the change into account
}

// quit closes the player as its button does, and kill without a word.
func (r realPlayer) quit() {
	r.t.Helper()
	r.do("quit")
	select {
	case <-r.p.conn.Done():
	case <-time.After(10 * time.Second):
		r.t.Fatal("did not quit")
	}
}

func (r realPlayer) kill() {
	var pid int
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if r.p.conn.Get(ctx, "pid", &pid) == nil {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
			<-r.p.conn.Done()
		}
	}
}
