package api

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/indexer"
	"cinearr/internal/lists"
	"cinearr/internal/model"
	"cinearr/internal/proxy"
	"cinearr/internal/store"
	"cinearr/internal/subtitles"
)

// Every fake secret of these tests holds this word.
const fake = "f4k3"

const (
	fakeKey = "0a1b2c3df4k35e6f7a8b9c0d1e2f3a4b" // 32 letters and digits
	fakeMix = "Zx9f4k3QwE7rTy2U"
)

// leaky are addresses that hold a secret in each of its parts.
var leaky = []string{
	"https://f4k3user:f4k3pass@tracker.site.org/rss",
	"https://f4k3user@tracker.site.org/rss",
	"https://f4k3user:f4k3/pass@tracker.site.org/rss",
	"https://tracker.site.org/rss?t=search&apikey=f4k3&q=film",
	"https://tracker.site.org/t.rss?u=f4k3;tp=f4k3;download",
	"https://tracker.site.org/rss?t=" + fakeKey,
	"https://tracker.site.org/rss?unknown=" + fakeMix + "&x=1",
	"https://tracker.site.org/rss/" + fakeKey + "/feed",
	"https://tracker.site.org/rss/" + fakeKey,
	"https://tracker.site.org/get/42/" + fakeMix + ".torrent",
	"https://tracker.site.org/passkey/f4k3/feed",
	"https://tracker.site.org/users/f4k3user/lists/seen",
	"https://tracker.site.org/f4k3account/rutorrent", // the name of an account of the settings
	"https://tracker.site.org/go?to=https%3A%2F%2Fother.org%2F" + fakeKey + "%2Ffeed",
	"https://tracker.site.org/login#token=f4k3",
	"magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&tr=https%3A%2F%2Ftracker.site.org%2F" + fakeKey + "%2Fannounce",
}

// plainAddresses are ordinary ones: they stay as they are.
var plainAddresses = []string{
	"http://127.0.0.1:9117/api/v2.0/indexers/nom/results/torznab/",
	"http://127.0.0.1:9117/api/v2.0/indexers/g3minitr4ck3r-api/results/torznab/",
	"http://192.168.1.20:9696/12/api",
	"http://192.168.1.5:8080",
	"http://nas.local:9091/transmission/rpc",
	"https://seedbox.example.com/qbittorrent/",
}

// export returns the files of the diagnostic.
func export(t *testing.T, base string) map[string]string {
	t.Helper()
	resp, err := http.Get(base + "/api/diagnostic")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		r.Close()
		files[f.Name] = string(b)
	}
	return files
}

// No key, no password and no name of account in the diagnostic, wherever
// they are written; the sites and the ordinary addresses stay readable.
func TestDiagnosticSecrets(t *testing.T) {
	srv, st := newServer(t, false)
	s := st.Settings()
	s.SetupDone, s.TMDBKey, s.LibraryPath, s.SeriesPath = true, fakeKey, "/home/f4k3home/Films", `C:\Users\F4k3 Home\Series`
	s.Client = dlclient.Settings{Kind: dlclient.QBittorrent, URL: "http://f4k3user:f4k3pass@seedbox.site.org/f4k3account/qbittorrent", Username: "f4k3account", Password: "f4k3 pass"}
	s.OtherClients = map[string]dlclient.Settings{dlclient.Transmission: {Kind: dlclient.Transmission, URL: "seedbox.site.org:9091/f4k3account/rpc", Username: "transmission"},
		dlclient.Deluge: {Kind: dlclient.Deluge, URL: "f4k3user:f4k3pass@seedbox.site.org:8112", Password: "deluge"}}
	s.Proxy = proxy.Settings{Type: "socks5", Host: "proxy.site.org", Port: 1080, Username: "f4k3proxy", Password: "f4k3proxypass"}
	s.Player.ExtraArgs = "--http-proxy=http://f4k3user:f4k3pass@proxy.site.org:3128 --title=x"
	s.Player.Path = "/home/f4k3home/bin/mpv"
	s.Indexers = nil
	for _, a := range append(append([]string{}, leaky...), plainAddresses...) {
		s.Indexers = append(s.Indexers, indexer.Config{ID: "0a1b2c3d4e5f", Kind: "torznab", Name: "Feed", BaseURL: a, APIKey: fakeKey})
	}
	s.Indexers = append(s.Indexers, indexer.Config{ID: "1a1b2c3d4e5f", Kind: "cardigann", DefinitionID: "g3minitr4ck3r-api", Name: "Site",
		Settings: map[string]string{"username": "f4k3account", "cookie": "uid=1; pass=f4k3", "mam_id": fakeMix, "sort": "created", "feed": leaky[0]}})
	s.Subtitles.Providers = []subtitles.Config{{ID: "custom-link", Enabled: true, Settings: map[string]string{"name": "Mine", "url": "https://subs.site.org/search?q={title}&k=" + fakeMix}},
		{ID: "opensubtitles", Settings: map[string]string{"apiKey": fakeMix, "username": "F4k3 Name"}}}
	s.ImportLists = []lists.Config{{ID: "a", Kind: "letterboxd", Settings: map[string]string{"url": "f4k3member"}},
		{ID: "b", Kind: "letterboxd", Settings: map[string]string{"url": "letterboxd.com/f4k3member/watchlist"}},
		{ID: "c", Kind: "trakt", Settings: map[string]string{"apiKey": fakeKey, "user": "f4k3member", "list": "https://trakt.tv/users/f4k3member/lists/seen"}},
		{ID: "d", Kind: "rss", Settings: map[string]string{"url": "https://rss.plex.tv/01f4b3c2-0f4e-4a3b-8c7d-1234567890ab"}},
		{ID: "e", Kind: "custom", Settings: map[string]string{"url": "https://mdblist.com/lists/f4k3member/my-list/json"}}}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	const hash = "0123456789ABCDEF0123456789ABCDEF01234567"
	message := "refused: " + strings.Join(leaky, " , ") + " Cookie: a=f4k3"
	_ = st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception", Year: 2010, Status: model.StatusFailed, StatusMessage: message,
		File:     &model.MovieFile{Path: "/home/f4k3home/Films/Inception (2010)/Inception.mkv", QualityName: "Bluray-1080p"},
		Download: &model.Download{Hash: hash, ReleaseTitle: "Inception.2010.1080p.BluRay.x264-GRP", Indexer: "Site"}})
	_ = st.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks", PosterPath: "/8QVDXDiOGHRcAD4oM6MXjE0osSj.jpg",
		Seasons:   []model.Season{{Number: 2, Episodes: []model.Episode{{Season: 2, Number: 1, Status: model.StatusFailed, StatusMessage: message}}}},
		Downloads: []model.SeriesDownload{{Label: "S02E02", Download: model.Download{Hash: hash, ReleaseTitle: "Twin.Peaks.S02E02.1080p"}}}})
	st.AddHistory(model.HistoryEvent{Date: time.Now(), TmdbID: 27205, Kind: "failed", Message: message})
	_ = st.AddBlocklist(model.BlocklistEntry{TmdbID: 27205, Title: "Inception.2010.1080p.BluRay.x264-GRP", Hash: hash, Reason: message, Date: time.Now()})
	// the logs of an older version, that cleaned less
	log := strings.Join(append(append([]string{message}, leaky...), plainAddresses...), "\n") + "\n" + `{"url":"https:\/\/tracker.site.org\/rss\/` + fakeKey + `\/x"}` + "\n"
	for _, f := range []string{diag.LogFile, diag.PrevLogFile, diag.CrashFile, "crash-20260101-000000.log"} {
		if err := os.WriteFile(filepath.Join(st.Dir(), f), []byte(log), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	before, _ := os.ReadFile(filepath.Join(st.Dir(), "settings.json"))
	kept := st.Settings()
	files := export(t, srv.URL)
	for _, name := range []string{"info.txt", diag.LogFile, diag.PrevLogFile, diag.CrashFile, "crash-20260101-000000.log", "settings.json", "library.json", "series.json", "history.json", "blocklist.json"} {
		text, ok := files[name]
		if !ok || len(text) < 100 {
			t.Errorf("%s: missing or empty", name)
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(strings.ToLower(line), fake) || strings.Contains(line, "01f4b3c2") {
				t.Errorf("%s: secret in %s", name, strings.TrimSpace(line))
			}
		}
		if name != "info.txt" && !strings.Contains(text, "tracker.site.org") && !strings.Contains(text, "seedbox.site.org") {
			t.Errorf("%s: the sites are no longer readable", name)
		}
	}
	for _, name := range []string{"settings.json", "info.txt", diag.LogFile} {
		for _, a := range plainAddresses {
			if !strings.Contains(files[name], a) {
				t.Errorf("%s: %s is no longer readable", name, a)
			}
		}
	}
	for name, texts := range map[string][]string{
		"settings.json":  {`"definitionId": "g3minitr4ck3r-api"`, `"id": "0a1b2c3d4e5f"`, `"sort": "created"`, "q={title}", "proxy.site.org", `"kind": "transmission"`},
		"library.json":   {`"downloadRelease": "Inception.2010.1080p.BluRay.x264-GRP"`, "/Films/Inception (2010)/Inception.mkv"},
		"series.json":    {hash, `"/8QVDXDiOGHRcAD4oM6MXjE0osSj.jpg"`, `"releaseTitle": "Twin.Peaks.S02E02.1080p"`},
		"blocklist.json": {hash},
		"history.json":   {hash}, // of the magnet link
	} {
		for _, x := range texts {
			if !strings.Contains(files[name], x) {
				t.Errorf("%s: no %s", name, x)
			}
		}
	}

	// the settings of the user do not change
	after, _ := os.ReadFile(filepath.Join(st.Dir(), "settings.json"))
	if !bytes.Equal(before, after) || !reflect.DeepEqual(kept, st.Settings()) {
		t.Error("the settings changed")
	}
	if _, err := store.Open(st.Dir()); err != nil {
		t.Error(err)
	}
}
