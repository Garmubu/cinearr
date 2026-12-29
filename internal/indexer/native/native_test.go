package native

// The answers in testdata come from the test files of Prowlarr
// (src/NzbDrone.Core.Test/Files/Indexers/{Avistaz,PrivateHD,Exoticaz}/
// recentfeed.json, GPL-3.0), shortened to a few rows; xthor.json is
// written for these tests after the format of XthorResponse.cs.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

func init() { testNoWait = true }

// fakeAvistaz is a site of the AvistaZ family: it logs in with the right
// credentials, answers the searches with a file of testdata and records
// the query strings.
type fakeAvistaz struct {
	t       *testing.T
	file    string
	mu      sync.Mutex
	logins  int
	queries []string
	token   string
	status  int // forced status of the next search
}

func (f *fakeAvistaz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/jackett/auth":
		if r.Method != http.MethodPost || r.FormValue("username") != "jean" || r.FormValue("password") != "secret" || r.FormValue("pid") != "0123abcd" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"message":"Invalid username, password or PID."}`))
			return
		}
		f.logins++
		f.token = "tok" + string(rune('0'+f.logins))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"token":"` + f.token + `","expiry":86400}`))
	case "/api/v1/jackett/torrents":
		if r.Header.Get("Authorization") != "Bearer "+f.token {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"message":"Token expired"}`))
			return
		}
		f.queries = append(f.queries, r.URL.RawQuery)
		if f.status != 0 {
			w.WriteHeader(f.status)
			f.status = 0
			return
		}
		data, err := os.ReadFile("testdata/" + f.file)
		if err != nil {
			f.t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	case "/download/1.torrent":
		if r.Header.Get("Authorization") != "Bearer "+f.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte("d4:infod4:name1:aee"))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAvistaz) lastQuery() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		return ""
	}
	return f.queries[len(f.queries)-1]
}

func newAvistaz(t *testing.T, id, file string, settings map[string]string) (*Indexer, *fakeAvistaz) {
	t.Helper()
	f := &fakeAvistaz{t: t, file: file}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	if settings == nil {
		settings = map[string]string{"username": "jean", "password": "secret", "pid": " 0123abcd "}
	}
	return New(Get(id), id+"-1", "", settings, srv.URL+"/"), f
}

func TestAvistazParse(t *testing.T) {
	ix, _ := newAvistaz(t, "avistaz", "avistaz.json", nil)
	rels, err := ix.Search(context.Background(), cardigann.Query{Categories: []int{2000}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 3 {
		t.Fatalf("%d releases", len(rels))
	}
	r := rels[0]
	want := model.Release{
		GUID:        "https://avistaz.to/torrent/187240-japan-sinks-people-of-hope-2021-s01e05-720p-nf-web-dl-ddp20-x264-seikel",
		InfoURL:     "https://avistaz.to/torrent/187240-japan-sinks-people-of-hope-2021-s01e05-720p-nf-web-dl-ddp20-x264-seikel",
		Title:       "JAPAN SINKS: People of Hope 2021 S01E05 720p NF WEB-DL DDP2.0 x264-SEIKEL",
		DownloadURL: "https://avistaz.to/rss/download/(removed)/(removed).torrent",
		InfoHash:    "a879261d4e6e792402f92401141a21de70d51bf2",
		Size:        935127615, Files: 1, Grabs: 23, Seeders: 20, Peers: 20,
		PublishDate: time.Date(2021, 11, 14, 21, 26, 21, 0, time.UTC),
		Categories:  []int{catTVHD}, ImdbID: "tt15569106", TmdbID: 135144,
		DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1,
		MinimumSeedTime: 259200 + 6270, // 0.87 GB
		Indexer:         "AvistaZ", IndexerID: "avistaz-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("got  %+v\nwant %+v", r, want)
	}
	for i := 1; i < len(rels); i++ {
		if rels[i].PublishDate.After(rels[i-1].PublishDate) {
			t.Fatal("not sorted by date, newest first")
		}
	}
}

func TestPrivateHDParse(t *testing.T) {
	ix, _ := newAvistaz(t, "privatehd", "privatehd.json", nil)
	rels, err := ix.Search(context.Background(), cardigann.Query{Categories: []int{2000}})
	if err != nil || len(rels) != 3 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	if r.Title != "Godzilla 2014 2160p UHD BluRay REMUX HDR HEVC Atmos-TRiToN" || r.Size != 69914591044 || r.Peers != 32 || r.Seeders != 27 ||
		r.ImdbID != "tt0831387" || r.TmdbID != 124905 || !r.PublishDate.Equal(time.Date(2021, 3, 21, 4, 24, 49, 0, time.UTC)) {
		t.Fatalf("%+v", r)
	}
	// freeleech with double upload; more than 50 GB: Prowlarr's longer seeding time
	if r.DownloadVolumeFactor != 0 || r.UploadVolumeFactor != 2 || !slices.Equal(r.Categories, []int{catMoviesUHD}) || r.MinimumSeedTime != 198*3600 {
		t.Fatalf("factors %v/%v, categories %v, seed time %d", r.DownloadVolumeFactor, r.UploadVolumeFactor, r.Categories, r.MinimumSeedTime)
	}
	if !slices.Equal(rels[1].Categories, []int{catMoviesHD}) {
		t.Fatalf("1080p: %v", rels[1].Categories)
	}
}

func TestExoticazCategories(t *testing.T) {
	ix, _ := newAvistaz(t, "exoticaz", "exoticaz.json", nil)
	rels, err := ix.Search(context.Background(), cardigann.Query{Keywords: "SSIS"})
	if err != nil || len(rels) != 2 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	if r.Size != 7085405541 || r.Peers != 33 || r.Seeders != 33 || !slices.Equal(r.Categories, []int{catXXXx264}) ||
		!r.PublishDate.Equal(time.Date(2022, 6, 11, 9, 4, 50, 0, time.UTC)) || rels[1].DownloadVolumeFactor != 0.5 {
		t.Fatalf("%+v", r)
	}
}

// The requests follow AvistazRequestGenerator: ids first, the episode in
// the search, the freeleech filter.
func TestAvistazRequests(t *testing.T) {
	ctx := context.Background()
	ix, f := newAvistaz(t, "avistaz", "avistaz.json", nil)
	cases := []struct {
		q    cardigann.Query
		want string
	}{
		{cardigann.Query{ImdbID: "tt0831387", TmdbID: 124905, Categories: []int{2000}}, "in=1&type=1&limit=50&imdb=tt0831387"},
		{cardigann.Query{TmdbID: 124905, Categories: []int{2000}}, "in=1&type=1&limit=50&tmdb=124905"},
		{cardigann.Query{Keywords: "Amélie: le destin 2001", Categories: []int{2000}}, "in=1&type=1&limit=50&search=Am%C3%A9lie+le+destin+2001"},
		{cardigann.Query{TV: true, TvdbID: 410548, Season: 1, Episode: 5, Categories: []int{5000}}, "in=1&type=2&limit=50&tvdb=410548&search=S01E05"},
		{cardigann.Query{TV: true, ImdbID: "15569106", TvdbID: 410548, Season: 1, Categories: []int{5000}}, "in=1&type=2&limit=50&imdb=tt15569106&search=S01"},
		{cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}}, "in=1&type=2&limit=50&search=Twin+Peaks+S02E05"},
		// AvistaZ: an episode without season
		{cardigann.Query{TV: true, Keywords: "Running Man", Episode: 323, Categories: []int{5000}}, "in=1&type=2&limit=50&search=Running+Man+E323"},
		// a sub-category only: the resolution filter
		{cardigann.Query{Keywords: "x", Categories: []int{2040}}, "in=1&type=1&limit=50&video_quality[]=2&video_quality[]=7&video_quality[]=3&search=x"},
	}
	for _, c := range cases {
		if _, err := ix.Search(ctx, c.q); err != nil {
			t.Fatal(err)
		}
		if got := f.lastQuery(); got != c.want {
			t.Errorf("%+v:\n got  %s\n want %s", c.q, got, c.want)
		}
	}
	if f.logins != 1 {
		t.Fatalf("%d logins for one session", f.logins)
	}

	ix.Settings["freeleechOnly"] = "true"
	if _, err := ix.Search(ctx, cardigann.Query{Keywords: "x", Categories: []int{2000}}); err != nil {
		t.Fatal(err)
	}
	if got := f.lastQuery(); got != "in=1&type=1&limit=50&discount[]=1&search=x" {
		t.Fatalf("freeleech: %s", got)
	}

	// CinemaZ has no TMDB search: Prowlarr skips such a search
	cz, fc := newAvistaz(t, "cinemaz", "privatehd.json", nil)
	if rels, err := cz.Search(ctx, cardigann.Query{TmdbID: 124905, Categories: []int{2000}}); err != nil || rels != nil || fc.lastQuery() != "" {
		t.Fatalf("CinemaZ searched by TMDB id: %v %v %q", rels, err, fc.lastQuery())
	}
}

func TestAnimezRequests(t *testing.T) {
	ix, f := newAvistaz(t, "animez", "avistaz.json", map[string]string{"username": "jean", "password": "secret", "pid": "0123abcd", "freeleechOnly": "true"})
	if _, err := ix.Search(context.Background(), cardigann.Query{TV: true, Keywords: "Frieren", Season: 1, Episode: 3, Categories: []int{5000}}); err != nil {
		t.Fatal(err)
	}
	want := "limit=50&format[]=TV&format[]=TV_SHORT&format[]=SPECIAL&format[]=OVA&format[]=ONA&format[]=MUSIC&freeleech=1&search=Frieren+S01E03"
	if got := f.lastQuery(); got != want {
		t.Fatalf("\n got  %s\n want %s", got, want)
	}
	// the downloads carry the session, renewed when it is refused
	f.mu.Lock()
	f.token = "expired"
	f.mu.Unlock()
	res, err := ix.Download(context.Background(), ix.base()+"download/1.torrent")
	if err != nil || len(res.Torrent) == 0 {
		t.Fatal(res, err)
	}
}

func TestAvistazErrors(t *testing.T) {
	ctx := context.Background()
	q := cardigann.Query{Keywords: "x", Categories: []int{2000}}

	// refused credentials: the message of the site
	ix, _ := newAvistaz(t, "avistaz", "avistaz.json", map[string]string{"username": "jean", "password": "wrong", "pid": "0123abcd"})
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "Invalid username, password or PID.") {
		t.Fatalf("bad credentials: %v", err)
	}
	// a missing setting
	ix, _ = newAvistaz(t, "avistaz", "avistaz.json", map[string]string{"username": "jean", "password": "secret"})
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "PID") {
		t.Fatalf("missing PID: %v", err)
	}

	ix, f := newAvistaz(t, "avistaz", "avistaz.json", nil)
	// the limit of the API
	f.status = http.StatusTooManyRequests
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "too many requests") {
		t.Fatalf("rate limit: %v", err)
	}
	// nothing found
	f.status = http.StatusNotFound
	if rels, err := ix.Search(ctx, q); err != nil || len(rels) != 0 {
		t.Fatal(rels, err)
	}
	// an expired session: logged in again, the search goes on
	f.mu.Lock()
	f.token = "renewed-elsewhere"
	f.mu.Unlock()
	if rels, err := ix.Search(ctx, q); err != nil || len(rels) != 3 || f.logins != 2 {
		t.Fatal(len(rels), err, f.logins)
	}
}

// The Test button logs in once, and the searches that follow keep its
// session (AvistazFixture.should_reuse_token_from_login_when_testing).
func TestAvistazTestKeepsSession(t *testing.T) {
	ix, f := newAvistaz(t, "avistaz", "avistaz.json", nil)
	for i := range 2 {
		q := ix.TestQuery()
		if i == 1 {
			q = cardigann.Query{Keywords: "Japan Sinks", Categories: []int{2000}}
		}
		if rels, err := ix.Search(context.Background(), q); err != nil || len(rels) != 3 {
			t.Fatal(len(rels), err)
		}
		if f.logins != 1 || len(f.queries) != i+1 {
			t.Fatalf("%d logins for %d searches", f.logins, len(f.queries))
		}
	}
}

func newXthor(t *testing.T, settings map[string]string) (*Indexer, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		switch r.URL.Query().Get("passkey") {
		case "good":
			data, _ := os.ReadFile("testdata/xthor.json")
			w.Write(data)
		case "busy":
			w.Write([]byte(`{"error":{"code":8,"descr":"AntiSpam"}}`))
		default:
			w.Write([]byte(`{"error":{"code":1,"descr":"Passkey not found"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return New(Get("xthor"), "xthor-1", "", settings, srv.URL+"/"), &queries
}

func TestXthor(t *testing.T) {
	ctx := context.Background()
	ix, queries := newXthor(t, map[string]string{"passkey": "good", "needMultiReplacement": "true", "multiReplacement": "FRENCH", "subReplacement": "ENGLISH"})
	rels, err := ix.Search(ctx, cardigann.Query{TmdbID: 194, Categories: []int{2000}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 2 {
		t.Fatalf("%d releases (the hidden category 106 is left out)", len(rels))
	}
	r := rels[0]
	want := model.Release{
		GUID: ix.base() + "details.php?id=312001", InfoURL: ix.base() + "details.php?id=312001",
		Title:       "Le.Fabuleux.Destin.d.Amelie.Poulain.2001.FRENCH.1080p.BluRay.x264-NOTAG",
		DownloadURL: "https://xthor.tk/download.php?torrent=312001&torrent_pass=abc",
		Size:        10737418240, Files: 3, Grabs: 310, Seeders: 42, Peers: 45,
		PublishDate: time.Unix(1734000000, 0).UTC(), Categories: []int{catMoviesHD}, TmdbID: 194,
		DownloadVolumeFactor: 0, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 345600,
		Indexer: "Xthor", IndexerID: "xthor-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("got  %+v\nwant %+v", r, want)
	}
	if rels[1].Title != "Twin.Peaks.S02E05.ENGLISH.720p.WEB.H264-NOTAG" || rels[1].DownloadVolumeFactor != 1 {
		t.Fatalf("%+v", rels[1])
	}
	last := func() string { return (*queries)[len(*queries)-1] }
	if got := last(); !strings.HasPrefix(got, "passkey=good&tmdbid=194&category=") {
		t.Fatalf("TMDB search: %s", got)
	}
	// a series: title and episode, anime episodes as EXXX, the accent
	ix.Settings["accent"] = "1"
	ix.Settings["enhancedFrenchAccent"] = "true"
	n := len(*queries)
	if _, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "Twin Peak's", Season: 2, Episode: 5, Categories: []int{5070}}); err != nil {
		t.Fatal(err)
	}
	if got := (*queries)[n:]; len(got) != 2 || got[0] != "passkey=good&search=Twin+Peaks+S02E05&category=101%2B32%2B110&accent=1" || got[1] != "passkey=good&search=Twin+Peaks+S02E05&category=101%2B32%2B110&accent=47" {
		t.Fatalf("series: %v", got)
	}
	if _, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "One Piece 1071", Categories: []int{5070}}); err != nil {
		t.Fatal(err)
	}
	if got := (*queries)[len(*queries)-2]; got != "passkey=good&search=One+Piece+E1071&category=101%2B32%2B110&accent=1" {
		t.Fatalf("anime: %s", got)
	}
	// no IMDb search on Xthor
	if rels, err := ix.Search(ctx, cardigann.Query{ImdbID: "tt0211915", Categories: []int{2000}}); rels != nil || err != nil {
		t.Fatal(rels, err)
	}
}

func TestXthorErrors(t *testing.T) {
	ctx := context.Background()
	q := cardigann.Query{Keywords: "x", Categories: []int{2000}}
	ix, _ := newXthor(t, map[string]string{"passkey": "wrong"})
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "passkey not found") {
		t.Fatalf("bad passkey: %v", err)
	}
	ix, _ = newXthor(t, map[string]string{"passkey": "busy"})
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "anti-spam") {
		t.Fatalf("anti-spam: %v", err)
	}
	ix, _ = newXthor(t, nil)
	if _, err := ix.Search(ctx, q); err == nil || !strings.Contains(err.Error(), "Passkey") {
		t.Fatalf("no passkey: %v", err)
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]string{"tt0831387": "tt0831387", "831387": "tt0831387", "15569106": "tt15569106", "": "", "tt0": "", "abc": ""} {
		if got := fullImdb(in); got != want {
			t.Errorf("fullImdb(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sanitize("L’Été — d’Amélie: 2001!"); got != "L'Été - d'Amélie 2001" {
		t.Errorf("sanitize: %q", got)
	}
	if got := string(windows1252([]byte("Am\xe9lie \x80"))); got != "Amélie €" {
		t.Errorf("windows1252: %q", got)
	}
	if All()[0].Name != "Anidex" || Get("xthor") == nil || Get("none") != nil {
		t.Error("registry")
	}
}

// Every built-in indexer has its entry in UPSTREAM.json, which the weekly
// report of Prowlarr's changes reads (tools/veille-prowlarr).
func TestUpstream(t *testing.T) {
	b, err := os.ReadFile("UPSTREAM.json")
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		Paths      []string `json:"paths"`
		Files      []string `json:"files"`
		PortedFrom string   `json:"ported_from"`
	}
	var up struct {
		Engine   entry             `json:"engine"`
		Indexers map[string]entry  `json:"indexers"`
		Ignored  map[string]string `json:"ignored"`
	}
	if err := json.Unmarshal(b, &up); err != nil {
		t.Fatal(err)
	}
	for _, d := range All() {
		if _, ok := up.Indexers[d.Upstream]; !ok {
			t.Errorf("%s: entry %q of UPSTREAM.json missing", d.ID, d.Upstream)
		}
	}
	for name, why := range up.Ignored {
		if why == "" {
			t.Errorf("%s is ignored without a reason", name)
		}
	}
	sha := regexp.MustCompile(`^[0-9a-f]{40}$`)
	up.Indexers["the engine"] = up.Engine
	for name, e := range up.Indexers {
		if len(e.Paths) == 0 || len(e.Files) == 0 || !sha.MatchString(e.PortedFrom) {
			t.Errorf("%s: incomplete entry", name)
		}
		for _, p := range e.Paths {
			if !strings.HasPrefix(p, "src/NzbDrone.Core/Indexers/Definitions/") {
				t.Errorf("%s: path %s outside the definitions of Prowlarr", name, p)
			}
		}
		for _, f := range e.Files {
			if _, err := os.Stat(filepath.Join("..", "..", "..", filepath.FromSlash(f))); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

// A built-in indexer waits between two requests to a site as Prowlarr does.
func TestRateLimit(t *testing.T) {
	testNoWait = false
	defer func() { testNoWait = true }()
	d := &Definition{ID: "slow", RateLimit: 120 * time.Millisecond}
	ix := &Indexer{Def: d}
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := ix.wait(context.Background(), "example.org"); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 240*time.Millisecond {
		t.Fatalf("three requests in %s", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ix.wait(ctx, "example.org"); err == nil {
		t.Fatal("no error on a cancelled search")
	}
}

func equalRelease(a, b model.Release) bool {
	if !slices.Equal(a.Categories, b.Categories) || !a.PublishDate.Equal(b.PublishDate) {
		return false
	}
	a.Categories, b.Categories = nil, nil
	a.PublishDate, b.PublishDate = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}
