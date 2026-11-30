package lists

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"cinearr/internal/tmdb"
)

func labels(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		s := it.Media + ":"
		switch {
		case it.TmdbID > 0:
			s += fmt.Sprint(it.TmdbID)
		case it.ImdbID != "":
			s += it.ImdbID
		case it.TvdbID > 0:
			s += fmt.Sprintf("tvdb%d", it.TvdbID)
		default:
			s += fmt.Sprintf("%s/%d", it.Title, it.Year)
		}
		out = append(out, s)
	}
	return out
}

func check(t *testing.T, what string, got []Item, want ...string) {
	t.Helper()
	if g := labels(got); !reflect.DeepEqual(g, want) {
		t.Errorf("%s: %q, want %q", what, g, want)
	}
}

func TestLetterboxdURL(t *testing.T) {
	for in, want := range map[string]string{
		"Garmubu":                                         letterboxdBase + " /garmubu/watchlist/",
		"https://letterboxd.com/name/watchlist/":          "https://letterboxd.com /name/watchlist/",
		"letterboxd.com/name/list/best-of-2020/page/3/":   "https://letterboxd.com /name/list/best-of-2020/",
		"https://letterboxd.com/name/list/x/by/rating":    "https://letterboxd.com /name/list/x/by/rating/",
		"https://letterboxd.com/name/films/?sort=release": "https://letterboxd.com /name/films/",
	} {
		base, path, err := letterboxdURL(in)
		if err != nil || base+" "+path != want {
			t.Errorf("%q: %q %q %v", in, base, path, err)
		}
	}
	for _, bad := range []string{"https://letterboxd.com/film/inception/", "https://letterboxd.com/", "a b c"} {
		if _, _, err := letterboxdURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A Letterboxd watchlist: the pages of posters, then the page of each film
// for its TMDB id, kept for the next sync.
func TestLetterboxd(t *testing.T) {
	var filmPages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/name/watchlist/":
			fmt.Fprint(w, `<ul class="poster-list"><li><div class="react-component" data-target-link="/film/inception/"></div></li>
				<li><div data-film-slug="twin-peaks-the-return"></div></li><li><div data-target-link="/film/inception/"></div></li></ul>`)
		case "/name/watchlist/page/2/":
			fmt.Fprint(w, `<div data-item-slug="obscure-film"></div><div data-item-link="/film/imdb-only/"></div>`)
		case "/name/watchlist/page/3/":
			fmt.Fprint(w, `<p>No films</p>`)
		case "/film/inception/":
			filmPages.Add(1)
			fmt.Fprint(w, `<body class="film" data-tmdb-type="movie" data-tmdb-id="27205">`)
		case "/film/twin-peaks-the-return/":
			filmPages.Add(1)
			fmt.Fprint(w, `<body data-tmdb-type="tv" data-tmdb-id="70523">`)
		case "/film/obscure-film/":
			filmPages.Add(1)
			fmt.Fprint(w, `<meta property="og:title" content="Obscure &amp; Rare (1999)">`)
		case "/film/imdb-only/":
			filmPages.Add(1)
			fmt.Fprint(w, `<a href="http://www.imdb.com/title/tt0111161/maindetails">IMDb</a>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	memo := map[string]string{}
	cfg := Config{Kind: "letterboxd", Settings: map[string]string{"url": srv.URL + "/name/watchlist/"}}
	items, err := Fetch(context.Background(), cfg, Env{Memo: memo})
	if err != nil {
		t.Fatal(err)
	}
	check(t, "watchlist", items, "movie:27205", "tv:70523", "movie:Obscure & Rare/1999", "movie:tt0111161")
	if filmPages.Load() != 4 || memo["letterboxd:inception"] != "movie:27205" || memo["letterboxd:twin-peaks-the-return"] != "tv:70523" {
		t.Fatalf("film pages %d, memo %v", filmPages.Load(), memo)
	}
	// the next sync reads the film pages without a TMDB id only
	if _, err := Fetch(context.Background(), cfg, Env{Memo: memo}); err != nil || filmPages.Load() != 6 {
		t.Fatalf("second sync: %d film pages, %v", filmPages.Load(), err)
	}
	// Test reads the first page only
	if items, err := Fetch(context.Background(), cfg, Env{Quick: true}); err != nil || len(items) != 1 || filmPages.Load() != 6 {
		t.Fatalf("quick: %v %v", items, err)
	}
	// a private or wrong list
	cfg.Settings["url"] = srv.URL + "/other/watchlist/"
	if _, err := Fetch(context.Background(), cfg, Env{}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing list: %v", err)
	}
}

func TestTrakt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("trakt-api-key") != "client" || r.Header.Get("trakt-api-version") != "2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		page := r.URL.Query().Get("page")
		switch r.URL.Path {
		case "/users/sean/watchlist/movies":
			w.Header().Set("X-Pagination-Page-Count", "2")
			if page == "1" {
				fmt.Fprint(w, `[{"type":"movie","movie":{"title":"Inception","year":2010,"ids":{"trakt":1,"imdb":"tt1375666","tmdb":27205}}}]`)
			} else {
				fmt.Fprint(w, `[{"type":"movie","movie":{"title":"Old","year":1950,"ids":{"imdb":"tt0042192"}}}]`)
			}
		case "/users/sean/watchlist/shows":
			fmt.Fprint(w, `[{"type":"show","show":{"title":"Twin Peaks","year":1990,"ids":{"tvdb":70533,"tmdb":1920}}},{"type":"season","season":{}}]`)
		case "/users/sean/lists/my-best-films/items/movies":
			fmt.Fprint(w, `[{"type":"movie","movie":{"title":"Inception","year":2010,"ids":{"tmdb":27205}}}]`)
		case "/shows/popular":
			fmt.Fprint(w, `[{"title":"Twin Peaks","year":1990,"ids":{"tmdb":1920}}]`)
		case "/movies/trending":
			fmt.Fprint(w, `[{"watchers":10,"movie":{"title":"Inception","year":2010,"ids":{"tmdb":27205}}}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := traktBase
	traktBase = srv.URL
	defer func() { traktBase = old }()
	fetch := func(s map[string]string) ([]Item, error) {
		s["apiKey"] = "client"
		return Fetch(context.Background(), Config{Kind: "trakt", Settings: s}, Env{})
	}
	items, err := fetch(map[string]string{"source": "watchlist", "user": "sean", "media": "both"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, "watchlist", items, "movie:27205", "movie:tt0042192", "tv:1920")
	items, err = fetch(map[string]string{"source": "list", "list": "https://trakt.tv/users/sean/lists/my-best-films"})
	check(t, "list by address", items, "movie:27205")
	if err != nil {
		t.Error(err)
	}
	items, _ = fetch(map[string]string{"source": "list", "user": "sean", "list": "My  Best Films!"})
	check(t, "list by name", items, "movie:27205")
	items, _ = fetch(map[string]string{"source": "popular", "media": "shows"})
	check(t, "popular", items, "tv:1920")
	items, _ = fetch(map[string]string{"source": "trending"})
	check(t, "trending", items, "movie:27205")
	if _, err := fetch(map[string]string{"source": "watchlist"}); err == nil {
		t.Error("watchlist without a user accepted")
	}
	_, err = Fetch(context.Background(), Config{Kind: "trakt", Settings: map[string]string{"apiKey": "wrong", "source": "trending"}}, Env{})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := Fetch(context.Background(), Config{Kind: "trakt", Settings: map[string]string{"source": "trending"}}, Env{}); err == nil {
		t.Error("missing Client ID accepted")
	}
}

// fakeTMDB answers the TMDB requests of the lists and of Resolve.
func fakeTMDB(t *testing.T) *tmdb.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/list/42":
			if q.Get("page") == "2" {
				fmt.Fprint(w, `{"items":[{"id":603,"media_type":"movie","title":"The Matrix","release_date":"1999-03-30"}],"page":2,"total_pages":2}`)
				return
			}
			fmt.Fprint(w, `{"items":[{"id":27205,"media_type":"movie","title":"Inception","release_date":"2010-07-15"},
				{"id":1920,"media_type":"tv","name":"Twin Peaks","first_air_date":"1990-04-08"},{"id":5,"media_type":"person","name":"X"}],"page":1,"total_pages":2}`)
		case "/collection/10":
			fmt.Fprint(w, `{"parts":[{"id":11,"title":"Star Wars","release_date":"1977-05-25"},{"id":1891,"title":"The Empire Strikes Back"}]}`)
		case "/person/525/movie_credits":
			fmt.Fprint(w, `{"cast":[{"id":1,"title":"Cameo"}],"crew":[{"id":27205,"title":"Inception","job":"Director"},{"id":2,"title":"Produced","job":"Producer"}]}`)
		case "/discover/movie":
			if q.Get("with_companies") != "420" {
				t.Errorf("discover: %v", q)
			}
			fmt.Fprint(w, `{"results":[{"id":299534,"title":"Avengers: Endgame"}],"total_pages":1}`)
		case "/tv/popular":
			fmt.Fprint(w, `{"results":[{"id":1920,"name":"Twin Peaks"}],"total_pages":1}`)
		case "/find/tt1375666":
			fmt.Fprint(w, `{"movie_results":[{"id":27205,"title":"Inception","release_date":"2010-07-15"}],"tv_results":[]}`)
		case "/find/tt0098936":
			fmt.Fprint(w, `{"movie_results":[],"tv_results":[{"id":1920,"name":"Twin Peaks","first_air_date":"1990-04-08"}]}`)
		case "/find/70533":
			fmt.Fprint(w, `{"movie_results":[],"tv_results":[{"id":1920,"name":"Twin Peaks"}]}`)
		case "/find/tt0000000":
			fmt.Fprint(w, `{"movie_results":[],"tv_results":[]}`)
		case "/search/movie":
			switch {
			case q.Get("query") == "Inception" && q.Get("year") == "2010":
				fmt.Fprint(w, `{"results":[{"id":99,"title":"Inception: The Cobol Job","release_date":"2010-12-07"},{"id":27205,"title":"Inception","release_date":"2010-07-15"}]}`)
			case q.Get("query") == "Le Fabuleux Destin" && q.Get("year") == "2002":
				fmt.Fprint(w, `{"results":[]}`)
			case q.Get("query") == "Le Fabuleux Destin":
				fmt.Fprint(w, `{"results":[{"id":194,"title":"Amélie","original_title":"Le Fabuleux Destin d'Amélie Poulain","release_date":"2001-04-25"}]}`)
			default:
				fmt.Fprint(w, `{"results":[]}`)
			}
		case "/search/tv":
			fmt.Fprint(w, `{"results":[{"id":1920,"name":"Twin Peaks","first_air_date":"1990-04-08"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := tmdb.APIBase
	tmdb.APIBase = srv.URL
	t.Cleanup(func() { tmdb.APIBase = old })
	return tmdb.New("key", "en-US")
}

func TestTMDBLists(t *testing.T) {
	env := Env{TMDB: fakeTMDB(t)}
	fetch := func(source, id string) []Item {
		items, err := Fetch(context.Background(), Config{Kind: "tmdb", Settings: map[string]string{"source": source, "id": id}}, env)
		if err != nil {
			t.Errorf("%s %s: %v", source, id, err)
		}
		return items
	}
	check(t, "list", fetch("list", "https://www.themoviedb.org/list/42-my-list"), "movie:27205", "tv:1920", "movie:603")
	check(t, "collection", fetch("collection", "10"), "movie:11", "movie:1891")
	check(t, "person", fetch("person", "https://www.themoviedb.org/person/525-christopher-nolan"), "movie:1", "movie:27205")
	check(t, "company", fetch("company", "420"), "movie:299534")
	check(t, "popular series", fetch("tv_popular", ""), "tv:1920")
	if _, err := Fetch(context.Background(), Config{Kind: "tmdb", Settings: map[string]string{"source": "list"}}, env); err == nil {
		t.Error("list without a number accepted")
	}
}

func TestResolve(t *testing.T) {
	tm := fakeTMDB(t)
	memo := map[string]string{}
	for _, c := range []struct {
		in   Item
		want string
	}{
		{Item{TmdbID: 27205}, "movie:27205"},
		{Item{ImdbID: "tt1375666"}, "movie:27205"},
		{Item{ImdbID: "tt0098936"}, "tv:1920"},
		{Item{Media: TV, TvdbID: 70533}, "tv:1920"},
		{Item{Title: "Inception", Year: 2010}, "movie:27205"},
		// another year on TMDB, found by its original title
		{Item{Title: "Le Fabuleux Destin", Year: 2002}, "movie:194"},
		{Item{Media: TV, Title: "Twin Peaks", Year: 1990}, "tv:1920"},
	} {
		got, err := Resolve(context.Background(), tm, c.in, memo)
		if err != nil || got.Key() != c.want {
			t.Errorf("%+v: %s %v", c.in, got.Key(), err)
		}
	}
	if memo["imdb:tt1375666"] != "movie:27205" || memo["title::inception:2010"] != "movie:27205" {
		t.Errorf("memo = %v", memo)
	}
	for _, it := range []Item{{ImdbID: "tt0000000"}, {Title: "Nothing Like It", Year: 2000}, {Title: "Le Fabuleux Destin", Year: 1980}} {
		if _, err := Resolve(context.Background(), tm, it, memo); !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v: %v", it, err)
		}
	}
	// a known answer needs no TMDB
	if got, err := Resolve(context.Background(), nil, Item{ImdbID: "tt1375666"}, memo); err != nil || got.TmdbID != 27205 {
		t.Errorf("from memo: %+v %v", got, err)
	}
}

func TestParseFeed(t *testing.T) {
	plex := `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Watchlist</title>
		<item><title>Inception</title><guid isPermaLink="false">imdb://tt1375666</guid><category>movie</category></item>
		<item><title>Twin Peaks</title><guid>tvdb://70533</guid><category>show</category></item>
		<item><title>Dune</title><guid>tmdb://438631</guid><category>movie</category></item></channel></rss>`
	items, err := parseFeed([]byte(plex))
	if err != nil {
		t.Fatal(err)
	}
	check(t, "plex", items, "movie:tt1375666", "tv:tvdb70533", "movie:438631")

	letterboxd := `<rss xmlns:letterboxd="https://letterboxd.com" xmlns:tmdb="https://themoviedb.org" version="2.0"><channel>
		<item><title>Inception, 2010 - ★★★★</title><link>https://letterboxd.com/name/film/inception/</link>
		<letterboxd:filmTitle>Inception</letterboxd:filmTitle><letterboxd:filmYear>2010</letterboxd:filmYear><tmdb:movieId>27205</tmdb:movieId>
		<description><![CDATA[<p>Watched &eacute;</p>]]></description></item>
		<item><title>Old film, 1950 - ★★</title><letterboxd:filmTitle>Old film</letterboxd:filmTitle><letterboxd:filmYear>1950</letterboxd:filmYear></item>
		<item><title>A list I made</title><link>https://letterboxd.com/name/list/x/</link></item></channel></rss>`
	items, err = parseFeed([]byte(letterboxd))
	if err != nil {
		t.Fatal(err)
	}
	check(t, "letterboxd", items, "movie:27205", ":Old film/1950")

	other := `<rss><channel><item><title>The Matrix (1999)</title><guid>603</guid></item>
		<item><title>Some Show (TV Series)</title><link>https://www.imdb.com/title/tt0098936/</link></item>
		<item><title>An episode (TV Episode)</title><link>https://www.imdb.com/title/tt1/</link></item>
		<item><title>Fargo (1996)</title><link>https://www.themoviedb.org/movie/275</link></item></channel></rss>`
	items, _ = parseFeed([]byte(other))
	check(t, "other feeds", items, "movie:603", "tv:tt0098936", "movie:275")

	if _, err := parseFeed([]byte(`<html><body>Login</body></html>`)); err == nil {
		t.Error("web page accepted as a feed")
	}
}

func TestParseJSONList(t *testing.T) {
	for _, c := range []struct {
		name, body, media string
		want              []string
	}{
		{"radarr custom list", `[{"id":27205,"title":"Inception"},{"id":603}]`, "", []string{"movie:27205", "movie:603"}},
		{"sonarr custom list", `[{"title":"Twin Peaks","tvdbId":70533},{"tmdbId":1920,"type":"show"}]`, "", []string{":tvdb70533", "tv:1920"}},
		{"radarr api", `[{"id":3,"title":"Inception","year":2010,"tmdbId":27205,"imdbId":"tt1375666"}]`, Movie, []string{"movie:27205"}},
		{"sonarr api", `[{"id":3,"title":"Twin Peaks","year":1990,"tvdbId":70533,"imdbId":"tt0098936"}]`, TV, []string{"tv:tt0098936"}},
		{"stevenlu", `[{"title":"Dune","imdb_id":"tt1160419","poster_url":"x"}]`, Movie, []string{"movie:tt1160419"}},
		{"wrapped", `{"results":[{"title":"Fargo","release_date":"1996-03-08"},{"ids":{"tmdb":275}}]}`, "", []string{":Fargo/1996", "movie:275"}},
	} {
		items, err := parseJSONList([]byte(c.body), c.media)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		check(t, c.name, items, c.want...)
	}
	if _, err := parseJSONList([]byte(`<html>`), ""); err == nil {
		t.Error("HTML accepted as a JSON list")
	}
}

func TestParseCSV(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"letterboxd watchlist", "\ufeffDate,Name,Year,Letterboxd URI\n2024-01-02,Inception,2010,https://boxd.it/1skk\n2024-01-03,\"Crouching Tiger, Hidden Dragon\",2000,https://boxd.it/2\n",
			[]string{":Inception/2010", ":Crouching Tiger, Hidden Dragon/2000"}},
		{"letterboxd list", "Letterboxd list export v7\nDate,Name,Tags,URL,Description\n2024-01-01,Best,,https://letterboxd.com/name/list/best/,\n\nPosition,Name,Year,URL,Description\n1,Inception,2010,https://letterboxd.com/film/inception/,\n",
			[]string{":Inception/2010"}},
		{"imdb", "Position,Const,Created,Modified,Description,Title,Original Title,URL,Title Type,IMDb Rating,Runtime (mins),Year\n1,tt1375666,2024,,,Inception,Inception,https://www.imdb.com/title/tt1375666/,Movie,8.8,148,2010\n2,tt0098936,,,,Twin Peaks,,,TV Series,8.8,47,1990\n3,tt1,,,,An episode,,,TV Episode,8,40,2000\n",
			[]string{"movie:tt1375666", "tv:tt0098936"}},
		{"ids with semicolons", "tmdb_id;title\n27205;Inception\n1920;\n", []string{"movie:27205", "movie:1920"}},
		{"titles only", "Title\nInception\nThe Matrix\n", []string{":Inception/0", ":The Matrix/0"}},
	} {
		items, err := ParseCSV([]byte(c.body))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		check(t, c.name, items, c.want...)
	}
	if _, err := ParseCSV([]byte("a,b,c\n1,2,3\n")); err == nil {
		t.Error("table without a title column accepted")
	}
}

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `[{"tmdbId":27205,"title":"Inception"},{"tmdbId":27205,"title":"Inception"},{"tmdbId":603}]`)
	}))
	defer srv.Close()
	items, err := Fetch(context.Background(), Config{Kind: "radarr", Settings: map[string]string{"url": srv.URL + "/", "apiKey": "secret"}}, Env{})
	if err != nil {
		t.Fatal(err)
	}
	check(t, "radarr without duplicates", items, "movie:27205", "movie:603")
	if _, err := Fetch(context.Background(), Config{Kind: "radarr", Settings: map[string]string{"url": srv.URL}}, Env{}); err == nil {
		t.Error("missing key accepted")
	}
	if _, err := Fetch(context.Background(), Config{Kind: "radarr", Settings: map[string]string{"url": srv.URL, "apiKey": "x"}}, Env{}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("refused key: %v", err)
	}
	if _, err := Fetch(context.Background(), Config{Kind: "nothing"}, Env{}); err == nil {
		t.Error("unknown kind accepted")
	}
	if _, err := Fetch(context.Background(), Config{Kind: "custom", Settings: map[string]string{"url": "file:///etc/passwd"}}, Env{}); err == nil {
		t.Error("file address accepted")
	}
}

func TestSplitTitle(t *testing.T) {
	for in, want := range map[string]string{"Inception (2010)": "Inception/2010", "Inception, 2010": "Inception/2010", "1917": "1917/0",
		"Blade Runner 2049": "Blade Runner 2049/0", "2001: A Space Odyssey (1968)": "2001: A Space Odyssey/1968"} {
		ti, y := splitTitle(in)
		if got := fmt.Sprintf("%s/%d", ti, y); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
