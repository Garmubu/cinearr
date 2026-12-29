package diag

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func TestRedaction(t *testing.T) {
	u := RedactURL("https://user:pw@site.org/rss/0123456789abcdef0123456789abcdef/feed?apikey=SECRET&q=film&passkey=XYZ")
	for _, leak := range []string{"SECRET", "XYZ", "pw@", "0123456789abcdef0123456789abcdef"} {
		if strings.Contains(u, leak) {
			t.Fatalf("leak %q in %s", leak, u)
		}
	}
	if !strings.Contains(u, "q=film") {
		t.Fatalf("over-redacted: %s", u)
	}
	if s := RedactText(`GET /api?api_key=abc123&x=1 password=hunter2`); strings.Contains(s, "abc123") || strings.Contains(s, "hunter2") {
		t.Fatalf("text leak: %s", s)
	}
}

// The secrets of an address are hidden wherever they are written; the rest
// stays as it is.
func TestRedactAddress(t *testing.T) {
	const key = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	known := Redactor{Known: map[string]bool{"jean42": true}}
	for in, want := range map[string]string{
		// before the site
		"https://jean:pw@site.org/rss":        "https://***@site.org/rss",
		"https://jean@site.org/rss":           "https://***@site.org/rss",
		"https://jean:p@w@site.org:8443/rss":  "https://***@site.org:8443/rss",
		"https://jean:p/w?#x@site.org/rss":    "https://***@site.org/rss",
		"socks5://jean:pw@[2001:db8::1]:1080": "socks5://***@[2001:db8::1]:1080",
		// parameters, whatever their name when the value looks like a key
		"https://site.org/api?t=search&apikey=a&q=film":                            "https://site.org/api?t=search&apikey=***&q=film",
		"https://site.org/t.rss?u=12345;tp=ab;download":                            "https://site.org/t.rss?u=***;tp=***;download",
		"https://site.org/rss?x=" + key + "&y=2":                                   "https://site.org/rss?x=***&y=2",
		"https://site.org/rss?" + key:                                              "https://site.org/rss?***",
		"https://site.org/#/home?token=a":                                          "https://site.org/#/home?token=***",
		"https://site.org/go?to=" + url.QueryEscape("https://other.org/"+key+"/x"): "https://site.org/go?to=https%3A%2F%2Fother.org%2F***%2Fx",
		// path
		"https://site.org/rss/" + key + "/feed":                         "https://site.org/rss/***/feed",
		"https://site.org/rss/" + strings.ToUpper(key):                  "https://site.org/rss/***",
		"https://site.org/rss/0a1b2c3d4e5f6071/feed":                    "https://site.org/rss/***/feed",
		"https://site.org/rss/Zx9QwE7rTy2UaB/feed":                      "https://site.org/rss/***/feed",
		"https://site.org/rss/AbC1-dEf2_GhI3-jKl4/feed":                 "https://site.org/rss/***/feed",
		"https://site.org/dl/01f4b3c2-0f4e-4a3b-8c7d-1234567890ab":      "https://site.org/dl/***",
		"https://site.org/dl/42/" + key + ".torrent":                    "https://site.org/dl/42/***",
		"https://site.org/dl%2F" + key + "%2Fx":                         "https://site.org/***",
		"https://site.org/passkey/ab/users/jean/lists/seen":             "https://site.org/passkey/***/users/***/lists/seen",
		"https://jean42.srv1.box.org/rutorrent":                         "https://***.srv1.box.org/rutorrent",
		"https://site.org/jean42/rutorrent":                             "https://site.org/***/rutorrent",
		"https://letterboxd.com/jean/list/seen/":                        "https://letterboxd.com/***/list/seen/",
		"https://letterboxd.com/jean":                                   "https://letterboxd.com/***",
		`https:\/\/site.org\/rss\/` + key + `\/feed`:                    `https:\/\/site.org\/rss\/***\/feed`,
		"magnet:?xt=urn:btih:" + key + "01234567&tr=http%3A%2F%2Fa.org": "magnet:?xt=urn:btih:" + key + "01234567&tr=http%3A%2F%2Fa.org",
	} {
		if got := known.URL(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
		if got := known.Text(`Get "` + in + `": EOF`); got != `Get "`+want+`": EOF` {
			t.Errorf("in a text: %s", got)
		}
	}
	// without its scheme, as a user may type it
	for in, want := range map[string]string{
		"jean:pw@nas:8080/gui":            "***@nas:8080/gui",
		"nas:9091/rpc?key=a":              "nas:9091/rpc?key=***",
		"/api/torrents/" + key + "/x?a=1": "/api/torrents/***/x?a=1",
	} {
		if got := RedactURL(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{
		"http://127.0.0.1:9117/api/v2.0/indexers/nom/results/torznab",
		"http://127.0.0.1:9117/api/v2.0/indexers/g3minitr4ck3r-api/results/torznab/api?t=caps",
		"http://localhost:9696/12/api?t=tvsearch&season=2&ep=1&cat=5000,5040",
		"http://192.168.1.5:8080/api/v2/auth/login",
		"http://nas.local:9091/transmission/rpc",
		"http://[::1]:8112/json",
		"https://api.themoviedb.org/3/movie/27205?language=fr-FR&append_to_response=credits%2Cvideos",
		"https://image.tmdb.org/t/p/w342/8QVDXDiOGHRcAD4oM6MXjE0osSj.jpg",
		"https://site.org/download/312001/The.Movie.2010.MULTi.1080p.BluRay.DTS-HD.MA5.1.x264-GRP.torrent",
		"https://site.org/torrents/twin-peaks-s02e01-e02-multi-1080p-web-dl-ddp5-1-h264",
		"https://site.org/recherche?q=Le+Fabuleux+Destin+d%27Am%C3%A9lie&page=2",
		"https://github.com/Garmubu/cinearr/releases/download/v0.9.0/cinearr-0.9.0-windows-x64-setup.exe",
		"https://site.org/torrents/dark-s01e05-e06-720p",
		"https://site.org/search?q=MASH+S02E01E02+1080p",
		"https://medium.com/@name/title",
	} {
		if got := RedactURL(in); got != in {
			t.Errorf("over-redacted: %s\n%s", in, got)
		}
		if got := RedactText("see " + in); got != "see "+in {
			t.Errorf("over-redacted in a text: %s", got)
		}
	}
}

// The value of a field: its name, then its content.
func TestRedactValue(t *testing.T) {
	const hash = "0123456789ABCDEF0123456789ABCDEF01234567"
	for _, c := range [][3]string{
		{"password", "ab", "*** (2 characters)"}, {"username", "jean", "*** (4 characters)"}, {"password", "", ""},
		{"url", "http://a:b@nas:8080", "http://***@nas:8080"}, {"url", "a:b@nas:8080", "***@nas:8080"}, {"url", "jean42", "*** (6 characters)"},
		{"host", "proxy.org", "proxy.org"}, {"path", "/home/jean/Films", "/home/***/Films"},
		{"hash", hash, hash}, {"torrentHash", hash, hash}, {"hash", "Zx9QwE7r", "*** (8 characters)"},
		{"settings.mam_id", hash, "*** (40 characters)"}, {"settings.sort", "created", "created"}, {"definitionId", "g3minitr4ck3r-api", "g3minitr4ck3r-api"},
		{"settings.feed", "https://site.org/" + hash, "https://site.org/***"},
		{"message", "refused by https://site.org/rss/" + hash + "/x", "refused by https://site.org/rss/***/x"},
	} {
		if got := (Redactor{}).Value(c[0], c[1]); got != c[2] {
			t.Errorf("%s = %s: %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

// A message shown out of the log only keeps the site of a link.
func TestRedactLinks(t *testing.T) {
	for in, want := range map[string]string{
		`Get "https://tracker.org/dl/42/AbC-dEf_123/film.torrent?x=1": EOF`: `Get "https://tracker.org": EOF`,
		`https://jean:secret@tracker.org:8443/rss`:                          `https://tracker.org:8443`,
		`udp://tracker.org:1337/announce, then timeout`:                     `udp://tracker.org:1337 then timeout`,
		`bad passkey=0123456789 for the site`:                               `bad passkey=*** for the site`,
		`no link here`:                                                      `no link here`,
	} {
		if got := RedactLinks(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// The log keeps what helps a diagnosis and loses secrets and personal data
// (Sonarr's CleanseLogMessage cases).
func TestRedactText(t *testing.T) {
	leaks := map[string]string{
		`GET https://tracker.org/rss?uid=12345&torrent_pass=abcdefgh&q=x`:           "abcdefgh",
		`GET https://tracker.org/rss?authkey=SECRETKEY`:                             "SECRETKEY",
		`qbit login: username=admin&password=hunter2`:                               "hunter2",
		`Cookie: SID=0123456789; lang=fr`:                                           "0123456789",
		`Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghijkl`:   "eyJhbGciOiJIUzI1NiJ9",
		`token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghijkl in body`:           "eyJzdWIiOiIxIn0",
		`{"username":"jean","password":"hunter2","tmdbKey":"0f0f0f"}`:               "hunter2",
		`http://tracker.example.org/announce/0123456789abcdefXYZ`:                   "0123456789abcdefXYZ",
		`udp://tracker.example.org/0123456789abcdefxyz/announce`:                    "0123456789abcdefxyz",
		`site: refused https://t.org/dl/0123456789abcdef0123456789abcdef/x.torrent`: "0123456789abcdef0123456789abcdef",
		`http://admin:secretpw@192.168.1.5:8080/api/v2`:                             "secretpw",
		`saved C:\Users\Jean Dupont\Videos\Films\Inception.mkv`:                     "Jean Dupont",
		`saved C:\\Users\\Jean\\Videos in JSON`:                                     "Jean",
		`open /home/jean/Films/Inception (2010)`:                                    "jean",
		`open /Users/marie/Movies`:                                                  "marie",
		`OpenSubtitles account jean.dupont@example.com refused`:                     "jean.dupont",
		// import lists: the Client ID of Trakt, the key of a Radarr or Sonarr
		`trakt-api-key: 9f8e7d6c5b4a`:                                      "9f8e7d6c5b4a",
		`X-Api-Key: 0a1b2c3d4e5f`:                                          "0a1b2c3d4e5f",
		`{"kind":"trakt","settings":{"apiKey":"9f8e7d6c5b4a","user":"x"}}`: "9f8e7d6c5b4a",
		// the PID of the AvistaZ family (built-in indexers)
		`POST https://avistaz.to/api/v1/jackett/auth username=jean&password=x&pid=7c1e9f0a2b`: "7c1e9f0a2b",
		`{"kind":"native","settings":{"pid":"7c1e9f0a2b","username":"jean"}}`:                 "7c1e9f0a2b",
	}
	for in, leak := range leaks {
		if out := RedactText(in); strings.Contains(out, leak) {
			t.Errorf("leak %q in %q", leak, out)
		}
	}
	if !IsSecret("pid") {
		t.Error("the PID of a built-in indexer is not a secret")
	}
	keep := []string{
		`[http] GET https://api.themoviedb.org/3/movie/27205?language=fr-FR -> 200 (120ms)`,
		`[import] /data/films/Inception (2010)/Inception (2010) [Bluray-1080p].mkv`,
		`magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&dn=Film&tr=udp%3A%2F%2Ftracker.opentrackr.org%3A1337%2Fannounce`,
		`[scan] Library scan: 3 added, 2 files found, 0 missing, 1 not recognised`,
		`search Twin Peaks season=2&episode=3&imdbid=tt0098936&cat=5000`,
	}
	for _, in := range keep {
		if out := RedactText(in); out != in {
			t.Errorf("over-redacted:\n  %s\n  %s", in, out)
		}
	}
}

// Every line written to the log is cleaned.
func TestLogIsRedacted(t *testing.T) {
	dir := t.TempDir()
	logger, closeFn := Setup(dir, false)
	releaseCrashFile(t)
	logger.Printf("client http://admin:secretpw@127.0.0.1:8080 password=hunter2")
	closeFn()
	b, err := os.ReadFile(filepath.Join(dir, LogFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "secretpw") || strings.Contains(string(b), "hunter2") || !strings.Contains(string(b), "127.0.0.1:8080") {
		t.Fatalf("log = %s", b)
	}
}

func TestPanicCapture(t *testing.T) {
	dir := t.TempDir()
	_, closeFn := Setup(dir, false)
	releaseCrashFile(t)
	defer closeFn()
	done := make(chan struct{})
	Go("test", func() {
		defer close(done)
		panic("boom")
	})
	<-done
	time.Sleep(50 * time.Millisecond)
	report, _ := CrashReport()
	if !strings.Contains(report, "boom") || !strings.Contains(report, "PANIC in test") {
		t.Fatalf("crash report: %q", report)
	}
	if err := AckCrash(); err != nil {
		t.Fatal(err)
	}
	if r, _ := CrashReport(); r != "" {
		t.Fatal("crash not acknowledged")
	}
}

// releaseCrashFile lets the test remove its folder: on Windows an open
// file cannot be deleted, and the runtime keeps crash.log open.
func releaseCrashFile(t *testing.T) {
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
}
