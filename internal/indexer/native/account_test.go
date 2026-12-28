package native

// UniOtaku, Toloka and Anidub: sites read with an account. Their pages are
// written for these tests after the selectors of Prowlarr, which has no
// recorded one. toloka-titles.json holds what the expressions of
// TolokaTitleParser give when they run on .NET.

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

// memberSite is a site for the signed-in members only.
type memberSite struct {
	t  *testing.T
	id string
	// what changes between the sites
	loginPath string
	form      string                                                     // the login expected, without its password
	open      func(w http.ResponseWriter, r *http.Request, value string) // answer to a login accepted
	refused   string                                                     // page of a login refused
	outside   func(w http.ResponseWriter, r *http.Request)               // answer to a visitor
	member    func(w http.ResponseWriter, r *http.Request)               // and to a member

	base    string
	mu      sync.Mutex
	status  int
	logins  int
	session string
	asked   []string // requests of the members, with their form
}

const memberPassword = "mot de passe & 1"

func (s *memberSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	c, _ := r.Cookie("pass")
	if r.URL.Path == s.loginPath && r.URL.RawQuery == "" && r.Method == http.MethodGet {
		fmt.Fprint(w, `<html><form method="post"></form></html>`)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == s.loginPath && r.URL.RawQuery == "" {
		switch {
		case r.Header.Get("Content-Type") != "application/x-www-form-urlencoded":
			s.t.Errorf("login with the header %v", r.Header)
		case string(body) != strings.Replace(s.form, "PASSWORD", url.QueryEscape(memberPassword), 1):
			fmt.Fprint(w, s.refused)
			return
		}
		s.logins++
		s.session = fmt.Sprintf("s3cret%d", s.logins)
		s.open(w, r, s.session)
		return
	}
	switch {
	case s.status != 0:
		w.WriteHeader(s.status)
	case c == nil || s.session == "" || c.Value != s.session:
		s.outside(w, r)
	default:
		s.asked = append(s.asked, strings.TrimSuffix(r.Method+" "+r.URL.String()+" "+string(body), " "))
		s.member(w, r)
	}
}

func (s *memberSite) expire() { s.mu.Lock(); defer s.mu.Unlock(); s.session = "" }

// page sends a file of testdata, with the address of the site.
func (s *memberSite) page(w io.Writer, name string) {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		s.t.Error(err)
	}
	fmt.Fprint(w, strings.ReplaceAll(string(data), "BASE", s.base))
}

func torrentFile(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/x-bittorrent")
	fmt.Fprint(w, "d4:infod4:name1:aee")
}

func memberSites(t *testing.T) map[string]*memberSite {
	uni := &memberSite{id: "uniotaku", loginPath: "/account-login.php", form: "username=jean&password=PASSWORD&manter=1",
		open: func(w http.ResponseWriter, r *http.Request, v string) {
			http.SetCookie(w, &http.Cookie{Name: "uid", Value: "12", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "pass", Value: v, Path: "/"})
			http.Redirect(w, r, "/index.php", http.StatusFound)
		},
		refused: `<div class="login-content"><span class="text-red"> Nome de usuário ou
			senha incorretos </span></div>`,
		outside: func(w http.ResponseWriter, r *http.Request) { // it takes its cookies back
			for _, n := range []string{"uid", "pass"} {
				http.SetCookie(w, &http.Cookie{Name: n, Path: "/", MaxAge: -1})
			}
			http.Redirect(w, r, "/account-login.php", http.StatusFound)
		}}
	uni.member = func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torrents_.php":
			uni.page(w, "uniotaku.json")
		case "/torrents-details.php":
			if r.URL.Query().Get("id") == "501" {
				fmt.Fprint(w, `<html><a href="download.php?id=501&amp;name=x.torrent">Baixar</a></html>`)
			}
		case "/download.php":
			torrentFile(w)
		}
	}
	const out = `<html><a href="login.php">Вхід</a></html>`
	tol := &memberSite{id: "toloka", loginPath: "/login.php", form: "username=jean&password=PASSWORD&autologin=on&ssl=on&redirect=&login=" + url.QueryEscape("Вхід"),
		open: func(w http.ResponseWriter, r *http.Request, v string) {
			http.SetCookie(w, &http.Cookie{Name: "pass", Value: v, Path: "/"})
			fmt.Fprint(w, `<a href="login.php?logout=true&amp;sid=1">Вихід</a>`)
		},
		refused: `<table class="forumline"><tr><td><table><tr><td><span class="gen">Ви вказали невірний псевдонім або пароль<br><br>Натисніть <a href="login.php">тут</a></span></td></tr></table></td></tr></table>`,
		outside: func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, out) }}
	tol.member = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download.php" {
			torrentFile(w)
			return
		}
		tol.page(w, "toloka.html")
	}
	ani := &memberSite{id: "anidub", loginPath: "/index.php", form: "login_name=jean&login_password=PASSWORD&login=submit",
		open: func(w http.ResponseWriter, r *http.Request, v string) {
			if c, _ := r.Cookie("PHPSESSID"); c == nil {
				t.Error("login without the cookie of the home page")
			}
			http.SetCookie(w, &http.Cookie{Name: "pass", Value: v, Path: "/"})
			fmt.Fprint(w, `<a href="/index.php?action=logout">Выход</a>`)
		},
		refused: `<div id="content"><div class="berror"><div class="berror_c">Ошибка авторизации: неверный логин</div></div></div>`}
	ani.outside = func(w http.ResponseWriter, r *http.Request) {
		// the pages of the animes are read without the session, as in Prowlarr
		switch {
		case strings.HasPrefix(r.URL.Path, "/anime_tv/"):
			ani.page(w, "anidub-series.html")
		case strings.HasPrefix(r.URL.Path, "/anime_movie/"):
			ani.page(w, "anidub-film.html")
		case strings.HasPrefix(r.URL.Path, "/manga/"):
			t.Error("the page of a manga is read")
		default:
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "x", Path: "/"})
			fmt.Fprint(w, `<html>Войти</html>`)
		}
	}
	ani.member = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/engine/download.php" {
			torrentFile(w)
			return
		}
		ani.page(w, "anidub-search.html")
	}
	return map[string]*memberSite{"uniotaku": uni, "toloka": tol, "anidub": ani}
}

func newMember(t *testing.T, id string, settings map[string]string) (*Indexer, *memberSite) {
	t.Helper()
	s := memberSites(t)[id]
	s.t = t
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.base = srv.URL
	all := map[string]string{"username": "jean", "password": memberPassword}
	for k, v := range settings {
		all[k] = v
	}
	return New(Get(id), id+"-1", "", all, srv.URL), s
}

func TestMemberSites(t *testing.T) {
	yesterday := time.Now().In(time.FixedZone("MSK", 3*3600)).AddDate(0, 0, -1)
	for id, c := range map[string]struct {
		want []model.Release // BASE is the address of the site
		file string          // requests of a download
	}{
		"uniotaku": {[]model.Release{
			{GUID: "BASE/torrents-details.php?id=501", InfoURL: "BASE/torrents-details.php?id=501", DownloadURL: "BASE/torrents-details.php?id=501",
				Title: "Sousou no Frieren - 01~28 [BD 1080p] [Fansub X]", Size: 32749125632, Seeders: 42, Peers: 47, Grabs: 1234, Categories: []int{catTVAnime}, UploadVolumeFactor: 1, MinimumRatio: 0.7},
			{GUID: "BASE/torrents-details.php?id=502", InfoURL: "BASE/torrents-details.php?id=502", DownloadURL: "BASE/torrents-details.php?id=502",
				Title: "Kimi no Na wa. (2016) [1080p]", Size: 4509715660, Seeders: 7, Peers: 8, Grabs: 300, Categories: []int{catMoviesOther}, DownloadVolumeFactor: 0.5, UploadVolumeFactor: 1, MinimumRatio: 0.7},
			{GUID: "BASE/torrents-details.php?id=504", InfoURL: "BASE/torrents-details.php?id=504", DownloadURL: "BASE/torrents-details.php?id=504",
				Title: "One Piece - 1100 [720p]", Size: 734003200, Seeders: 9, Peers: 11, Grabs: 80, Categories: []int{catTVAnime}, DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 0.7},
		}, "GET /torrents-details.php?id=501|GET /download.php?id=501&name=x.torrent"},
		"toloka": {[]model.Release{
			{GUID: "BASE/t101", InfoURL: "BASE/t101", DownloadURL: "BASE/download.php?id=1101", Title: "Dune: Part Two (2024) WEB-DL 1080p H.265 Ukr/Eng | Sub Ukr/Eng",
				Size: 9126805504, Seeders: 42, Peers: 47, Grabs: 1234, Categories: []int{catMoviesHD}, PublishDate: time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC), UploadVolumeFactor: 1, MinimumRatio: 1},
			{GUID: "BASE/t102", InfoURL: "BASE/t102", DownloadURL: "BASE/download.php?id=1102", Title: "Chernobyl (S1E1-5 of 5) (2019) WEB-DL 1080p Ukr/Eng (S1E1-5 of 5)",
				Size: 21474836480, Seeders: 7, Peers: 9, Grabs: 50, Categories: []int{catTV}, PublishDate: time.Date(2019, 6, 4, 0, 0, 0, 0, time.UTC), DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1},
		}, "GET /download.php?id=1101"},
		"anidub": {[]model.Release{
			{GUID: "BASE/anime_tv/full/11111-frieren.htmltorrent_14001_info", InfoURL: "BASE/anime_tv/full/11111-frieren.html", DownloadURL: "BASE/engine/download.php?id=14001",
				Title: "Провожающая в последний путь Фрирен / Sousou no Frieren [28 из 28] [HDTV 720p]", Size: 13421772800, Seeders: 42, Peers: 47, Grabs: 1234, Categories: []int{catTVAnime},
				PublishDate: time.Date(2024, 3, 22, 18, 30, 0, 0, time.UTC), UploadVolumeFactor: 1},
			{GUID: "BASE/anime_tv/full/11111-frieren.htmltorrent_14002_info", InfoURL: "BASE/anime_tv/full/11111-frieren.html", DownloadURL: "BASE/engine/download.php?id=14002",
				Title: "Провожающая в последний путь Фрирен / Sousou no Frieren [28 из 28] [BDRip 1080p]", Size: 64424509440, Seeders: 7, Peers: 7, Grabs: 20, Categories: []int{catTVAnime},
				PublishDate: time.Date(2024, 3, 22, 18, 30, 0, 0, time.UTC), UploadVolumeFactor: 1},
			{GUID: "BASE/anime_movie/33333-suzume.htmltorrent_15000_info", InfoURL: "BASE/anime_movie/33333-suzume.html", DownloadURL: "BASE/engine/download.php?id=15000",
				Title: "Судзумэ, закрывающая двери / Suzume no Tojimari [Movie]", Size: 4402341478, Seeders: 3, Peers: 4, Grabs: 9, Categories: []int{catMovies},
				PublishDate: time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 20, 10, 0, 0, time.UTC), UploadVolumeFactor: 1},
		}, "GET /engine/download.php?id=14001"},
	} {
		t.Run(id, func(t *testing.T) {
			ctx := context.Background()
			ix, s := newMember(t, id, nil)
			if ix.Private() || ix.Def.Type() != "semi-private" {
				t.Error("not semi-private")
			}
			start := time.Now()
			rels, err := ix.Search(ctx, cardigann.Query{Keywords: "Film", Categories: []int{2000}})
			if err != nil || len(rels) != len(c.want) {
				t.Fatalf("%+v %v", rels, err)
			}
			for i, w := range c.want {
				w.Indexer, w.IndexerID = ix.Def.Name, id+"-1"
				for _, p := range []*string{&w.GUID, &w.InfoURL, &w.DownloadURL} {
					*p = strings.Replace(*p, "BASE", s.base, 1)
				}
				got := rels[i]
				if id == "uniotaku" { // no date: the order of the site
					if d := start.Sub(got.PublishDate); d < 30*time.Second || i > 0 && !got.PublishDate.Before(rels[i-1].PublishDate) {
						t.Errorf("release %d: %s ago", i, d)
					}
					got.PublishDate = time.Time{}
				}
				if !equalRelease(got, w) {
					t.Errorf("\ngot  %+v\nwant %+v", got, w)
				}
			}
			// the session is kept for the other requests
			s.asked = nil
			if res, err := ix.Download(ctx, rels[0].DownloadURL); err != nil || len(res.Torrent) == 0 || strings.Join(s.asked, "|") != c.file {
				t.Error(res, err, s.asked)
			}
			if _, err := ix.Search(ctx, ix.TestQuery()); err != nil || s.logins != 1 {
				t.Errorf("%d logins, %v", s.logins, err)
			}
			// it is opened again once it has expired, once for all the searches in progress
			s.expire()
			var wg sync.WaitGroup
			for range 3 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if rels, err := ix.Search(ctx, cardigann.Query{Keywords: "Film", Categories: []int{2000}}); err != nil || len(rels) != len(c.want) {
						t.Error(len(rels), err)
					}
				}()
			}
			wg.Wait()
			if s.logins != 2 {
				t.Errorf("%d logins", s.logins)
			}
			s.expire()
			if res, err := ix.Download(ctx, rels[0].DownloadURL); err != nil || len(res.Torrent) == 0 || s.logins != 3 {
				t.Error(res, err, s.logins)
			}
			// a site that is down is not a refused login
			s.status = http.StatusServiceUnavailable
			if _, err := ix.Search(ctx, cardigann.Query{Keywords: "Film", Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "HTTP answer 503") || s.logins != 3 {
				t.Error(err, s.logins)
			}
		})
	}
}

// The message of the site, never the password.
func TestMemberRefused(t *testing.T) {
	for id, want := range map[string]string{
		"uniotaku": "login refused: Nome de usuário ou senha incorretos",
		"toloka":   "login refused: Ви вказали невірний псевдонім або пароль",
		"anidub":   "login refused: Ошибка авторизации: неверный логин",
	} {
		ix, s := newMember(t, id, map[string]string{"password": "wr0ng"})
		_, err := ix.Search(context.Background(), cardigann.Query{Keywords: "x", Categories: []int{2000}})
		if err == nil || !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "wr0ng") || s.logins != 0 {
			t.Errorf("%s: %v", id, err)
		}
		ix, _ = newMember(t, id, map[string]string{"password": ""})
		if _, err := ix.Search(context.Background(), cardigann.Query{Keywords: "x"}); err == nil || !strings.Contains(err.Error(), "Password") {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// An answer without a result, or that is not one.
func TestMemberNoResult(t *testing.T) {
	for id, pages := range map[string]map[string]bool{ // page → error
		"uniotaku": {`{"data":[]}`: false, `<html>erro</html>`: true},
		"toloka":   {`<a href="login.php?logout=true">x</a><table class="forumline"><tbody></tbody></table>`: false},
		"anidub":   {`<a href="index.php?action=logout">x</a><div id="dle-content"></div>`: false},
	} {
		for page, fails := range pages {
			ix, s := newMember(t, id, nil)
			s.member = func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, page) }
			if rels, err := ix.Search(context.Background(), cardigann.Query{Keywords: "x", Categories: []int{2000}}); len(rels) != 0 || (err != nil) != fails {
				t.Errorf("%s: %s: %v %v", id, page, rels, err)
			}
		}
	}
}

// The searches are those of Prowlarr.
func TestMemberRequests(t *testing.T) {
	enc := func(kv ...string) string {
		var out []string
		for i := 0; i < len(kv); i += 2 {
			out = append(out, kv[i]+"="+url.QueryEscape(kv[i+1]))
		}
		return strings.Join(out, "&")
	}
	film := cardigann.Query{Keywords: "Your Name: l'été – 2016", Categories: []int{2000}}
	episode := cardigann.Query{TV: true, Keywords: "One-Punch Man", Season: 2, Episode: 5, Categories: []int{5000}}
	uni := func(category, status, term string) string {
		return "GET /torrents_.php?" + enc("categoria", category, "grupo", "0", "status", status, "ordenar", "0", "start", "0", "length", "100", "search[value]", term, "search[regex]", "false")
	}
	cats := tolokaCategories()
	tol := func(term string, freeleech bool, category int) string {
		link := "GET /tracker.php?" + enc("o", "1", "s", "2", "nm", term)
		if freeleech {
			link += "&sds=1"
		}
		for _, c := range cats.trackers([]int{category}) {
			link += "&f[]=" + c
		}
		return link
	}
	ani := func(term string) string {
		return "POST /index.php?do=search " + enc("do", "search", "subaction", "search", "search_start", "1", "full_search", "1", "result_from", "1", "story", term, "titleonly", "3",
			"searchuser", "", "replyless", "0", "replylimit", "0", "searchdate", "0", "beforeafter", "after", "sortby", "", "resorder", "desc", "showposts", "1", "catlist[]", "0")
	}
	free := map[string]string{"freeleechOnly": "true"}
	for _, c := range []struct {
		id       string
		settings map[string]string
		q        cardigann.Query
		want     string
	}{
		{"uniotaku", nil, film, uni("47", "0", "%Your%Name%l%été%2016%")},
		{"uniotaku", free, episode, uni("0", "1", "%One%Punch%Man%")},
		{"uniotaku", nil, cardigann.Query{Categories: []int{2000}}, uni("47", "0", "")},
		{"toloka", nil, film, tol("Your Name l'été   2016", false, 2000)},
		{"toloka", free, episode, tol("One Punch Man Сезон 2", true, 5000)},
		{"toloka", nil, cardigann.Query{Categories: []int{2000}}, tol("", false, 2000)},
		{"anidub", nil, film, ani("Your Name l'été -")},
		{"anidub", nil, episode, ani("One-Punch Man")},
		{"anidub", nil, cardigann.Query{Categories: []int{2000}}, "GET /"},
	} {
		ix, s := newMember(t, c.id, c.settings)
		if _, err := ix.Search(context.Background(), c.q); err != nil || strings.Join(s.asked, "|") != c.want {
			t.Errorf("%s %+v: %v\n got  %s\n want %s", c.id, c.q, err, strings.Join(s.asked, "|"), c.want)
		}
	}
}

func TestTolokaTitles(t *testing.T) {
	data, err := os.ReadFile("testdata/toloka-titles.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]string
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) < 25 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		cat := []int{map[string]int{"movie": catMoviesHD, "tv": catTVAnime}[c["kind"]]}
		for name, strip := range map[string]bool{"strip": true, "keep": false} {
			if got := tolokaTitle(c["title"], cat, strip); got != c[name] {
				t.Errorf("%s, %s:\n got  %s\n want %s", c["title"], name, got, c[name])
			}
		}
	}
	m := parser.ParseMovieTitle(tolokaTitle("Дюна: Частина друга / Dune: Part Two (2024) WEB-DL 1080p H.265 Ukr/Eng | Sub Ukr/Eng", []int{catMoviesHD}, true), false)
	if m == nil || m.Year != 2024 || m.Quality.Quality.Name != "WEBDL-1080p" || parser.CleanMovieTitle(m.MovieTitles[0]) != parser.CleanMovieTitle("Dune: Part Two") {
		t.Errorf("%+v", m)
	}
	e := parser.ParseEpisodeTitle(tolokaTitle("Гра престолів (Сезон 1) / Game of Thrones (Season 1) (2011) BDRip 1080p Ukr/Eng", []int{catTV}, true))
	if e == nil || e.Season != 1 || !e.FullSeason || !strings.Contains(e.SeriesTitle, "Game of Thrones") {
		t.Errorf("%+v", e)
	}
}
