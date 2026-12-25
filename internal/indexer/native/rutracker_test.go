package native

// RuTracker. The pages are written for these tests after the selectors of
// RuTracker.cs: Prowlarr has no recorded page of the site, nor test of the
// titles. rutracker-titles.json holds what the expressions of
// RuTrackerTitleParser give when they run on .NET, for titles in the form
// used by the site.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/parser"
)

func TestRuTrackerTitles(t *testing.T) {
	data, err := os.ReadFile("testdata/rutracker-titles.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]string
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) < 40 {
		t.Fatal(len(cases), err)
	}
	options := map[string]ruTitleOptions{
		"default":     {},
		"strip":       {stripCyrillic: true},
		"strip+rus":   {stripCyrillic: true, addRus: true},
		"first":       {stripCyrillic: true, moveFirstTagsToEnd: true},
		"all":         {stripCyrillic: true, moveTagsToEnd: true},
		"all+russian": {moveTagsToEnd: true},
	}
	categories := map[string][]int{"movie": {catMoviesHD}, "tv": {catTVHD}, "other": {catAudio}}
	for _, c := range cases {
		for name, o := range options {
			if got := ruTitle(c["title"], categories[c["kind"]], o); got != c[name] {
				t.Errorf("%s, %s:\n got  %s\n want %s", c["title"], name, got, c[name])
			}
		}
	}
}

// ruTags finds what the balancing groups of .NET find.
func TestRuTrackerTags(t *testing.T) {
	for in, want := range map[string]string{
		"a (b (c) d) [e] (f":  "(b (c) d)",
		"((a (b)":             "(b)",
		"(a) (b)) (c)":        "(a)|(b)|(c)",
		"() x":                "()",
		"no tag":              "",
		"(((((((((((((((((((": "",
	} {
		var got []string
		for _, tag := range ruTags([]rune(in), '(', ')') {
			got = append(got, string(tag.text))
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// The names are then read as the film or the episodes they are.
func TestRuTrackerRecognised(t *testing.T) {
	const film = "Ирландец / The Irishman (Мартин Скорсезе / Martin Scorsese) [2019, США, криминал, драма, биография, WEB-DL 1080p] Dub (Пифагор) + Sub Rus, Eng + Original Eng"
	for _, strip := range []bool{false, true} {
		m := parser.ParseMovieTitle(ruTitle(film, []int{catMoviesHD}, ruTitleOptions{stripCyrillic: strip}), false)
		if m == nil || m.Year != 2019 || m.Quality.Quality.Name != "WEBDL-1080p" {
			t.Fatalf("%+v", m)
		}
		found := false
		for _, title := range m.MovieTitles {
			found = found || parser.CleanMovieTitle(title) == parser.CleanMovieTitle("The Irishman")
		}
		if !found {
			t.Fatalf("The Irishman is not in %q", m.MovieTitles)
		}
	}
	const series = "Чернобыль / Chernobyl / Сезон: 1 / Серии: 1-5 из 5 (Йохан Ренк / Johan Renck) [2019, США, драма, WEB-DL 1080p] MVO (LostFilm) + Original"
	e := parser.ParseEpisodeTitle(ruTitle(series, []int{catTVHD}, ruTitleOptions{stripCyrillic: true}))
	if e == nil || parser.CleanSeriesTitle(e.SeriesTitle) != "chernobyl" || e.Season != 1 || len(e.Episodes) != 5 || e.Quality.Quality.Name != "WEBDL-1080p" {
		t.Fatalf("%+v", e)
	}
}

// fakeRuTracker is the site, its pages in windows-1251: a login that gives
// a session cookie before going to the home page, a search and downloads
// for the signed-in members only.
type fakeRuTracker struct {
	mu      sync.Mutex
	base    string
	captcha bool
	status  int // forced status of the pages but the login
	logins  int
	session string // the session in force
	queries []string
}

const ruSignIn = `<html><head><meta charset="Windows-1251"></head><body><form id="login-form-full" action="login.php" method="post">%s</form></body></html>`

func encode1251(t *testing.T, s string) []byte {
	raw, err := url.QueryUnescape(cardigann.EncodeQueryComponent(s, rutrackerEncoding))
	if err != nil {
		t.Error(err)
	}
	return []byte(raw)
}

func (f *fakeRuTracker) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		page := func(s string) {
			w.Header().Set("Content-Type", "text/html; charset=windows-1251")
			w.Write(encode1251(t, s))
		}
		cookie, _ := r.Cookie("bb_session")
		member := cookie != nil && f.session != "" && cookie.Value == f.session
		if r.URL.Path == "/forum/login.php" && r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			// "пароль & 1" in windows-1251
			want := "login_username=jean&login_password=%EF%E0%F0%EE%EB%FC+%26+1&login=Login&redirect=index.php"
			switch {
			case cookie != nil || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("Referer") != f.base+"/forum/login.php":
				t.Errorf("login with the header %v", r.Header)
			case f.captcha:
				page(fmt.Sprintf(ruSignIn, `<h4 class="warnColor1 tCenter mrg_16">Введите код
					подтверждения</h4><img src="captcha.jpg">`))
			case string(body) != want:
				page(fmt.Sprintf(ruSignIn, `<h4 class="warnColor1 tCenter mrg_16">Вы ввели неверное/неактивное имя пользователя или неверный пароль</h4>`))
			default:
				f.logins++
				f.session = fmt.Sprintf("0-1-secret%d", f.logins)
				http.SetCookie(w, &http.Cookie{Name: "bb_session", Value: f.session, Path: "/forum/", HttpOnly: true})
				http.Redirect(w, r, "/forum/index.php", http.StatusFound)
			}
			return
		}
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		if !member {
			if r.URL.Path == "/forum/tracker.php" {
				http.Redirect(w, r, "/forum/login.php?redirect=tracker.php", http.StatusFound)
				return
			}
			page(fmt.Sprintf(ruSignIn, ""))
			return
		}
		switch r.URL.Path {
		case "/forum/index.php":
			page(`<html><body><a id="logged-in-username" href="profile.php">jean</a></body></html>`)
		case "/forum/tracker.php":
			f.queries = append(f.queries, r.URL.RawQuery)
			data, _ := os.ReadFile("testdata/rutracker.html")
			page(string(data))
		case "/forum/dl.php":
			w.Header().Set("Content-Type", "application/x-bittorrent")
			w.Write([]byte("d4:infod4:name1:aee"))
		case "/forum/viewtopic.php":
			link := ""
			if r.URL.Query().Get("t") == "101" {
				link = `<a class="magnet-link" href="magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&amp;tr=http%3A%2F%2Fbt.t-ru.org%2Fann">Скачать</a>`
			}
			page(`<html><body><a id="logged-in-username" href="profile.php">jean</a><table class="attach"><tr><td>` + link + `</td></tr></table></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}
}

func newRuTracker(t *testing.T, settings map[string]string) (*Indexer, *fakeRuTracker) {
	t.Helper()
	f := &fakeRuTracker{}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	f.base = srv.URL
	all := map[string]string{"username": "jean", "password": "пароль & 1"}
	for k, v := range settings {
		all[k] = v
	}
	return New(Get("rutracker"), "rutracker-1", "", all, srv.URL+"/"), f
}

func TestRuTracker(t *testing.T) {
	ctx := context.Background()
	ix, f := newRuTracker(t, nil)
	if ix.Private() || ix.Def.Type() != "semi-private" {
		t.Fatal("RuTracker is semi-private: its torrents are public")
	}
	rels, err := ix.Search(ctx, cardigann.Query{Keywords: "L'Irlandais: Ирландец 2019", Categories: []int{2000}})
	if err != nil || len(rels) != 2 { // the third row waits for a moderator
		t.Fatal(len(rels), err)
	}
	want := []model.Release{{ // the latest first
		GUID: f.base + "/forum/viewtopic.php?t=102", InfoURL: f.base + "/forum/viewtopic.php?t=102", DownloadURL: f.base + "/forum/dl.php?t=102",
		Title: "Чернобыль / Chernobyl / S1E1-5 of 5 [2019, США, Великобритания, драма, история, WEB-DL 1080p] + Original",
		Size:  21474836480, Seeders: 0, Peers: 2, Grabs: 50, Categories: []int{catTVHD}, PublishDate: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1, Indexer: "RuTracker.org", IndexerID: "rutracker-1",
	}, {
		GUID: f.base + "/forum/viewtopic.php?t=101", InfoURL: f.base + "/forum/viewtopic.php?t=101", DownloadURL: f.base + "/forum/dl.php?t=101",
		Title: "Ирландец / The Irishman [2019, США, криминал, драма, биография, WEB-DL 1080p] Dub + AVO + Original Eng",
		Size:  8589934592, Seeders: 42, Peers: 47, Grabs: 1234, Categories: []int{catMoviesHD}, PublishDate: time.Date(2019, 11, 28, 0, 0, 0, 0, time.UTC),
		DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1, Indexer: "RuTracker.org", IndexerID: "rutracker-1",
	}}
	for i := range want {
		if !equalRelease(rels[i], want[i]) {
			t.Errorf("\ngot  %+v\nwant %+v", rels[i], want[i])
		}
	}
	// the login is kept for the next requests
	if res, err := ix.Download(ctx, rels[1].DownloadURL); err != nil || len(res.Torrent) == 0 {
		t.Fatal(res, err)
	}
	if _, err := ix.Search(ctx, ix.TestQuery()); err != nil || f.logins != 1 {
		t.Fatal(f.logins, err)
	}
	// and made again once the session has expired, once for the searches in progress
	f.mu.Lock()
	f.session = ""
	f.mu.Unlock()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rels, err := ix.Search(ctx, cardigann.Query{Keywords: "x", Categories: []int{2000}}); err != nil || len(rels) != 2 {
				t.Error(len(rels), err)
			}
		}()
	}
	wg.Wait()
	if f.logins != 2 {
		t.Fatalf("%d logins", f.logins)
	}
	// a download too
	f.mu.Lock()
	f.session = ""
	f.mu.Unlock()
	if res, err := ix.Download(ctx, rels[1].DownloadURL); err != nil || len(res.Torrent) == 0 || f.logins != 3 {
		t.Fatal(res, err, f.logins)
	}
}

// The searches are those of RuTrackerRequestGenerator.
func TestRuTrackerRequests(t *testing.T) {
	ix, f := newRuTracker(t, nil)
	cats := rutrackerCategories()
	films, series := cats.trackers([]int{2000}), cats.trackers([]int{5000})
	if len(films) != 72 || len(series) != 292 {
		t.Fatalf("%d categories of films, %d of series", len(films), len(series))
	}
	for _, c := range []struct {
		q     cardigann.Query
		terms string
		f     [][]string
	}{
		{cardigann.Query{Keywords: "L'Irlandais: Ёлки 2019", Categories: []int{2000}}, "L%Irlandais%Ёлки%2019", [][]string{films}},
		// the site takes 200 categories in a search; the season, never the episode
		{cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}}, "Twin%Peaks ТВ | Сезон: 2", [][]string{series[:200], series[200:]}},
		{ix.TestQuery(), "", [][]string{films}},
	} {
		f.queries = nil
		if _, err := ix.Search(context.Background(), c.q); err != nil {
			t.Fatal(err)
		}
		if len(f.queries) != len(c.f) {
			t.Fatalf("%d requests for %+v", len(f.queries), c.q)
		}
		for i, raw := range f.queries {
			v, err := url.ParseQuery(raw)
			if err != nil || !strings.HasPrefix(raw, "nm=") || v.Get("nm") != c.terms || v.Get("f") != strings.Join(c.f[i], ",") {
				t.Errorf("%s: %v", raw, err)
			}
		}
	}
}

func TestRuTrackerMagnet(t *testing.T) {
	ctx := context.Background()
	ix, f := newRuTracker(t, map[string]string{"useMagnetLinks": "true", "russianLetters": "true"})
	rels, err := ix.Search(ctx, cardigann.Query{Keywords: "x", Categories: []int{2000}})
	if err != nil || len(rels) != 2 || rels[1].DownloadURL != f.base+"/forum/viewtopic.php?t=101" || rels[1].Title != "The Irishman [2019, WEB-DL 1080p] Dub + AVO + Original Eng" {
		t.Fatalf("%+v %v", rels, err)
	}
	res, err := ix.Download(ctx, rels[1].DownloadURL)
	if err != nil || res.Magnet != "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&tr=http%3A%2F%2Fbt.t-ru.org%2Fann" {
		t.Fatal(res, err)
	}
	if _, err := ix.Download(ctx, rels[0].DownloadURL); err == nil || !strings.Contains(err.Error(), "no download link") {
		t.Fatal(err)
	}
}

func TestRuTrackerErrors(t *testing.T) {
	ctx := context.Background()
	q := cardigann.Query{Keywords: "x", Categories: []int{2000}}
	// the message of the site: wrong password, captcha
	ix, f := newRuTracker(t, map[string]string{"password": "wrong-secret"})
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "неверный пароль") || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatal(err)
	}
	f.captcha = true
	if _, err := ix.Search(ctx, q); err == nil || !strings.HasSuffix(err.Error(), "Введите код подтверждения") {
		t.Fatal(err)
	}
	// a missing setting
	ix, _ = newRuTracker(t, map[string]string{"password": ""})
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "Password") {
		t.Fatal(err)
	}
	// a site that is down is not a refused login: no other attempt
	ix, f = newRuTracker(t, nil)
	if _, err := ix.Search(ctx, q); err != nil {
		t.Fatal(err)
	}
	f.status = http.StatusServiceUnavailable
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "HTTP answer 503") || f.logins != 1 {
		t.Fatal(err, f.logins)
	}
}
