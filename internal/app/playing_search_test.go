package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cinearr/internal/model"
)

// subtitleSite is an OpenSubtitles-compatible service with three subtitles.
type subtitleSite struct {
	searches, downloads atomic.Int32
	empty, down, quota  atomic.Bool
	hold                chan struct{} // the search waits for it, when it is set
	left                chan struct{} // a request was given up
}

func newSubtitleSite(t *testing.T, a *App) *subtitleSite {
	s := &subtitleSite{left: make(chan struct{}, 8)}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case s.down.Load():
			http.Error(w, "{}", http.StatusBadGateway)
		case strings.HasSuffix(r.URL.Path, "/subtitles"):
			s.searches.Add(1)
			if s.hold != nil {
				select {
				case <-s.hold:
				case <-r.Context().Done():
					s.left <- struct{}{}
					return
				}
			}
			if s.empty.Load() {
				fmt.Fprint(w, `{"data":[]}`)
				return
			}
			one := func(id int, lang, release string, hi, forced bool) string {
				return fmt.Sprintf(`{"id":"%d","attributes":{"language":%q,"release":%q,"hearing_impaired":%v,"foreign_parts_only":%v,"feature_details":{"tmdb_id":7,"title":"Film d’été","year":2001},"files":[{"file_id":%d,"file_name":"x.srt"}]}}`,
					id, lang, release, hi, forced, id)
			}
			fmt.Fprintf(w, `{"data":[%s,%s,%s]}`, one(1, "fr", "Film.d.ete.2001.1080p-GRP", false, false), one(2, "en", "Film.2001.720p", true, false), one(3, "fr", "Film.2001.FORCED", false, true))
		case strings.HasSuffix(r.URL.Path, "/download"):
			s.downloads.Add(1)
			if s.quota.Load() {
				http.Error(w, "{}", http.StatusNotAcceptable)
				return
			}
			fmt.Fprintf(w, `{"link":"%s/file.srt"}`, srv.URL)
		case r.URL.Path == "/file.srt":
			fmt.Fprint(w, "1\n00:00:01,000 --> 00:03:00,000\nBonjour à tous, nous sommes là pour vous et pour eux\n")
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	set := a.Store.Settings()
	set.Subtitles = fakeSubtitles(srv.URL)
	if err := a.Store.SaveSettings(set); err != nil {
		t.Fatal(err)
	}
	return s
}

// menu is the last state of the search given to the script.
func (p *fakePlayer) menu() (s searchState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.seen {
		if len(c) == 4 && c[0] == "script-message-to" && c[1] == "cinearr_ui" && c[2] == "search" {
			s = searchState{}
			_ = json.Unmarshal([]byte(c[3].(string)), &s)
		}
	}
	return s
}

func (p *fakePlayer) state(want string) searchState {
	p.t.Helper()
	until(p.t, "menu: "+want, func() bool { return p.menu().State == want })
	return p.menu()
}

func (p *fakePlayer) sent(command string) (out [][]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.seen {
		if c[0] == command {
			out = append(out, c)
		}
	}
	return out
}

func (p *fakePlayer) forget() { p.mu.Lock(); defer p.mu.Unlock(); p.seen = nil }

func TestSubtitleSearchInPlayer(t *testing.T) {
	a := testApp(t)
	site := newSubtitleSite(t, a)
	opened := useFakePlayer(t, a)
	video, srt := playedFilm(t, a)
	if err := a.Play(MovieRef(7), false, SubtitleChoice{}, ""); err != nil {
		t.Fatal(err)
	}
	p := opened()
	if p.option("search") != "yes" {
		t.Error("the search is not offered")
	}
	for _, x := range p.args { // the script has no key, no address
		if strings.Contains(x, "127.0.0.1") || strings.Contains(x, "apiKey") {
			t.Errorf("given to the player: %s", x)
		}
	}
	// a number before any search, and requests that do not exist
	p.say("pick", "1")
	p.say("search", "/etc/passwd")
	p.say("download", "http://example.org/x.srt")
	time.Sleep(100 * time.Millisecond)
	if p.menu().State != "" || site.searches.Load() > 0 {
		t.Fatalf("%+v", p.menu())
	}

	// one search at a time
	site.hold = make(chan struct{})
	p.say("search")
	p.state("searching")
	p.forget()
	p.say("pick", "1")
	p.say("search")
	// each is answered by the state of the search: both read before the site answers
	until(t, "two answers", func() bool { return len(p.sent("script-message-to")) == 2 })
	p.state("searching")
	close(site.hold)
	m := p.state("results")
	if site.searches.Load() != 1 {
		t.Errorf("%d searches", site.searches.Load())
	}
	cands, _, err := a.SearchSubtitles(context.Background(), MovieRef(7)) // the page of the film
	if err != nil || len(cands) != 3 || len(m.Items) != 3 || m.Error != "" || len(m.Notes) > 0 {
		t.Fatalf("%+v %v", m, err)
	}
	for i, c := range cands {
		if !strings.Contains(m.Items[i].Title, c.Release) || !strings.Contains(m.Items[i].Hint, fmt.Sprintf("%d %%", c.Percent)) ||
			strings.Contains(m.Items[i].Hint, "forced") != c.Forced || strings.Contains(m.Items[i].Hint, "HI") != c.HI {
			t.Errorf("result %d: %+v for %+v", i+1, m.Items[i], c)
		}
	}
	first := 0
	for i, c := range cands {
		if c.ID == "1" {
			first = i + 1
		}
	}
	for _, n := range []string{"0", "-1", "4", "1x", "", srt} {
		p.say("pick", n)
	}
	time.Sleep(100 * time.Millisecond)
	if site.downloads.Load() != 0 {
		t.Fatal("downloaded without a valid number")
	}

	// the quota is reached, then the site is down, then all is well
	site.quota.Store(true)
	p.say("pick", fmt.Sprint(first))
	until(t, "quota", func() bool { m := p.menu(); return m.State == "results" && m.Error != "" })
	if m := p.menu(); len(m.Items) != 3 || m.Index != 0 {
		t.Errorf("after the quota: %+v", m)
	}
	site.quota.Store(false)
	site.down.Store(true)
	p.forget()
	p.say("pick", fmt.Sprint(first))
	until(t, "failure", func() bool { m := p.menu(); return m.State == "results" && m.Error != "" })
	site.down.Store(false)

	// the file of the film that had this name is replaced, in the player too
	a.keepDelay(MovieRef(7), video, playedSub{path: srt}, 1.5)
	p.mu.Lock()
	p.props["track-list"] = []any{map[string]any{"id": 1, "type": "sub"}, map[string]any{"id": 3, "type": "sub", "external-filename": srt}, map[string]any{"id": 1, "type": "video"}}
	p.mu.Unlock()
	p.forget()
	p.say("pick", fmt.Sprint(first))
	if m := p.state("added"); m.Index != first || m.Error != "" {
		t.Errorf("%+v", m)
	}
	if b, _ := os.ReadFile(srt); !strings.Contains(string(b), "Bonjour à tous") {
		t.Errorf("%s: %q", srt, b)
	}
	if r := p.sent("sub-remove"); len(r) != 1 || r[0][1] != 3.0 {
		t.Errorf("old one: %v", r)
	}
	if r := p.sent("sub-add"); len(r) != 1 || r[0][1] != srt || r[0][2] != "select" || r[0][4] != "fr" {
		t.Errorf("new one: %v", r)
	}
	film, _ := a.Store.Movie(7)
	if len(film.Subtitles) != 1 || film.Subtitles[0].Provider == "" || film.Subtitles[0].Delay != (model.SubtitleDelay{}) {
		t.Errorf("%+v", film.Subtitles)
	}

	// another one, whose delay is kept as for the others
	second := 0
	for i, c := range cands {
		if c.ID == "3" {
			second = i + 1
		}
	}
	p.forget()
	p.say("pick", fmt.Sprint(second))
	p.state("added")
	var told struct{ ID, Path string }
	for _, c := range p.sent("script-message-to") {
		if c[2] == "subtitle" {
			_ = json.Unmarshal([]byte(c[3].(string)), &told)
		}
	}
	if filepath.Base(told.Path) != "Film d’été.fr.forced.srt" || told.ID == "" {
		t.Fatalf("%+v", told)
	}
	p.say("delay", told.ID, "-2")
	until(t, "delay of the new one", func() bool {
		film, _ := a.Store.Movie(7)
		return len(film.Subtitles) == 2 && film.Subtitles[1].Delay.Seconds == -2
	})

	// nothing found, then no answer at all
	site.empty.Store(true)
	p.say("search")
	until(t, "nothing", func() bool {
		m := p.menu()
		return m.State == "results" && len(m.Items) == 0 && len(m.Notes) == 0 && m.Error == ""
	})
	site.down.Store(true)
	p.say("search")
	until(t, "provider in error", func() bool { m := p.menu(); return m.State == "results" && len(m.Notes) == 1 })
	site.down.Store(false)

	// the player closes during a search
	site.hold = make(chan struct{})
	asked := site.searches.Load()
	p.say("search")
	until(t, "the request", func() bool { return site.searches.Load() > asked })
	p.conn.Close()
	select {
	case <-site.left:
	case <-time.After(5 * time.Second):
		t.Error("the search goes on without the player")
	}
}

// While the film downloads, and once its file was replaced, nothing is
// searched.
func TestSubtitleSearchRefused(t *testing.T) {
	a := testApp(t)
	site := newSubtitleSite(t, a)
	opened := useFakePlayer(t, a)
	video, _ := playedFilm(t, a)
	if err := a.Play(MovieRef(7), false, SubtitleChoice{}, ""); err != nil {
		t.Fatal(err)
	}
	p := opened()
	better := filepath.Join(filepath.Dir(video), "better.mkv")
	_ = os.WriteFile(better, []byte("x"), 0o644)
	a.Store.UpdateMovie(7, func(m *model.Movie) { m.File = &model.MovieFile{Path: better} })
	p.say("search")
	if m := p.state("results"); m.Error == "" || site.searches.Load() > 0 {
		t.Errorf("%+v", m)
	}
	p.conn.Close()

	md, _ := a.media(MovieRef(7))
	if err := a.launch(md, better, true, SubtitleChoice{}, ""); err != nil {
		t.Fatal(err)
	}
	p = opened()
	if p.option("search") != "live" || p.option("tracks") != "[]" {
		t.Errorf("%s %s", p.option("search"), p.option("tracks"))
	}
	p.say("search")
	p.say("pick", "1")
	time.Sleep(200 * time.Millisecond)
	if p.menu().State != "" || site.searches.Load() > 0 {
		t.Errorf("searched during the download: %+v", p.menu())
	}
}
