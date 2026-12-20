package native

// BeyondHD, FileList, IPTorrents and TorrentDay. filelist.json comes from
// the test files of Prowlarr (src/NzbDrone.Core.Test/Files/Indexers/
// FileList/recentfeed.json, GPL-3.0); beyondhd.json, iptorrents.html and
// torrentday.json are written for these tests after the formats read by
// BeyondHD.cs, IPTorrents.cs and TorrentDay.cs.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

func TestBeyondHD(t *testing.T) {
	ctx := context.Background()
	key := strings.Repeat("a", 32)
	f := &fakeSite{file: "beyondhd.json", ctype: "application/json"}
	ix := newSite(t, "beyondhd", f, map[string]string{"apiKey": key, "rssKey": strings.Repeat("b", 32), "searchTypes": "6,3"})
	rels, err := ix.Search(ctx, cardigann.Query{ImdbID: "tt1375666", TmdbID: 27205, Categories: []int{2000}})
	if err != nil || len(rels) != 3 {
		t.Fatal(len(rels), err)
	}
	// newest first
	if rels[0].Title != "Inception 2010 2160p UHD BluRay REMUX HDR HEVC-FraMeSToR" || rels[0].DownloadVolumeFactor != 0 || rels[0].TmdbID != 0 {
		t.Fatalf("%+v", rels[0])
	}
	r := rels[1]
	want := model.Release{
		Title: "Inception 2010 1080p BluRay DTS-HD MA 5.1 AVC REMUX-FraMeSToR", DownloadURL: "https://beyond-hd.me/torrent/download/inception.1.KEY",
		InfoHash: "ABCDEF0123456789ABCDEF0123456789ABCDEF01", InfoURL: "https://beyond-hd.me/torrents/inception.1", GUID: "https://beyond-hd.me/torrents/inception.1",
		Categories: []int{catMovies}, PublishDate: time.Date(2023, 5, 1, 10, 0, 0, 0, time.UTC), Size: 31138725376, Grabs: 540, Seeders: 120,
		ImdbID: "tt1375666", TmdbID: 27205, Peers: 123, DownloadVolumeFactor: 0.5, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 172800,
		Indexer: "BeyondHD", IndexerID: "beyondhd-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("\ngot  %+v\nwant %+v", r, want)
	}
	if rels[2].DownloadVolumeFactor != 0.75 {
		t.Fatal(rels[2].DownloadVolumeFactor)
	}
	req, body := f.last()
	if req.URL.Path != "/api/torrents/"+key || body != `{"action":"search","rsskey":"`+strings.Repeat("b", 32)+`","imdb_id":"tt1375666","categories":[1],"types":["BD Remux","UHD Remux"]}` {
		t.Fatalf("%s %s", req.URL.Path, body)
	}
	// a series by title; a title search keeps the releases that hold its words
	ix.Settings["searchTypes"], ix.Settings["freeleechOnly"] = "", "true"
	rels, err = ix.Search(ctx, cardigann.Query{Keywords: "Interstellar 2014", Categories: []int{2000}})
	if err != nil || len(rels) != 0 { // the only Interstellar is not freeleech
		t.Fatal(rels, err)
	}
	if _, body := f.last(); body != `{"action":"search","rsskey":"`+strings.Repeat("b", 32)+`","freeleech":1,"search":"Interstellar 2014","categories":[1]}` {
		t.Fatal(body)
	}
	ix.Settings["freeleechOnly"] = "false"
	if rels, _ := ix.Search(ctx, cardigann.Query{Keywords: "Interstellar 2014", Categories: []int{2000}}); len(rels) != 1 || rels[0].Title != "Interstellar 2014 1080p BluRay x264-SPARKS" {
		t.Fatalf("filter by query: %v", rels)
	}
	if _, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}}); err != nil {
		t.Fatal(err)
	}
	if _, body := f.last(); body != `{"action":"search","rsskey":"`+strings.Repeat("b", 32)+`","search":"Twin Peaks S02E05","categories":[2]}` {
		t.Fatal(body)
	}
	// errors
	for answer, msg := range map[string]string{
		`{"status_code":0,"status_message":"Invalid API Key"}`: "check the API key",
		`{"status_code":0,"status_message":"Rate limited"}`:    "Rate limited",
	} {
		f.body = answer
		if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v", answer, err)
		}
	}
	f.ctype, f.body = "text/html", "<html>Site Maintenance</html>"
	if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "maintenance") {
		t.Fatal(err)
	}
}

func TestFileList(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "filelist.json", ctype: "application/json"}
	ix := newSite(t, "filelist", f, map[string]string{"username": "someuser", "passkey": "somepass"})
	rels, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}})
	if err != nil || len(rels) != 4 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	want := model.Release{
		GUID: "FileList-665873", Title: "Storming.Juno.2010.1080p.BluRay.x264-GUACAMOLE", Size: 8300512414, Categories: []int{catMoviesHD},
		DownloadURL: ix.base() + "download.php?id=665873&passkey=somepass", InfoURL: ix.base() + "details.php?id=665873",
		Seeders: 12, Peers: 14, Files: 3, Grabs: 11, PublishDate: time.Date(2020, 1, 25, 20, 20, 19, 0, time.UTC), ImdbID: "tt1776305",
		DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 172800,
		Indexer: "FileList.io", IndexerID: "filelist-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("\ngot  %+v\nwant %+v", r, want)
	}
	if rels[2].DownloadVolumeFactor != 0 {
		t.Fatal("freeleech")
	}
	req, _ := f.last()
	if user, pass, ok := req.BasicAuth(); !ok || user != "someuser" || pass != "somepass" {
		t.Fatal("basic authentication", user, pass)
	}
	// FileListRequestGeneratorFixture, and the series
	cases := []struct {
		q    cardigann.Query
		want string
	}{
		{cardigann.Query{Categories: []int{2000}}, "action=latest-torrents&category=25,6,26,20,2,3,4,19,1,28"},
		{cardigann.Query{Categories: []int{2030, 2070}}, "action=latest-torrents&category=2,1"},
		{cardigann.Query{ImdbID: "0076759", Categories: []int{2000}}, "action=search-torrents&type=imdb&query=tt0076759&category=25,6,26,20,2,3,4,19,1,28"},
		{cardigann.Query{Keywords: "Star Wars", Categories: []int{2000}}, "action=search-torrents&type=name&query=Star+Wars&category=25,6,26,20,2,3,4,19,1,28"},
		{cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}}, "action=search-torrents&season=2&episode=5&type=name&query=Twin+Peaks&category=24,15,31,28,27,21,23,13"},
		{cardigann.Query{TV: true, ImdbID: "tt0098936", Season: 2, Categories: []int{5000}}, "action=search-torrents&season=2&type=imdb&query=tt0098936&category=24,15,31,28,27,21,23,13"},
	}
	ix.Settings["freeleechOnly"] = "false"
	for _, c := range cases {
		if _, err := ix.Search(ctx, c.q); err != nil {
			t.Fatal(err)
		}
		if req, _ := f.last(); req.URL.RawQuery != strings.ReplaceAll(c.want, ",", "%2C") {
			t.Errorf("%+v:\n got  %s\n want %s", c.q, req.URL.RawQuery, c.want)
		}
	}
	// the title filter
	if rels, _ := ix.Search(ctx, cardigann.Query{Keywords: "Summer Holiday", Categories: []int{2000}}); len(rels) != 1 {
		t.Fatalf("filter by query: %d", len(rels))
	}
	f.body = `{"error":"Invalid passkey"}`
	if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "Invalid passkey") {
		t.Fatal(err)
	}
}

func TestIPTorrents(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "iptorrents.html", ctype: "text/html"}
	ix := newSite(t, "iptorrents", f, map[string]string{"cookie": "uid=1; pass=abc", "userAgent": "Mozilla/5.0 Test", "searchSortBy": "1"})
	rels, err := ix.Search(ctx, cardigann.Query{ImdbID: "tt1375666", Categories: []int{2000}})
	if err != nil || len(rels) != 2 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	if r.Title != "Inception.2010.1080p.BluRay.x264-SPARKS" || r.GUID != ix.base()+"details.php?id=4801234" ||
		r.DownloadURL != ix.base()+"download.php/4801234/Inception.2010.1080p.BluRay.x264-SPARKS.torrent" ||
		!slices.Equal(r.Categories, []int{catMoviesBluRay}) || r.Size != 11274289152 || r.Files != 3 || r.Grabs != 1204 ||
		r.Seeders != 88 || r.Peers != 91 || r.DownloadVolumeFactor != 0 || r.MinimumSeedTime != 1209600 {
		t.Fatalf("%+v", r)
	}
	if d := time.Since(r.PublishDate); d < 2*time.Hour || d > 3*time.Hour {
		t.Fatalf("date %s", r.PublishDate)
	}
	// [FR] before the name of a release with a group is dropped
	if rels[1].Title != "Twin.Peaks.S02E05.720p.BluRay.x264-NOTAG" || rels[1].DownloadVolumeFactor != 1 {
		t.Fatalf("%+v", rels[1])
	}
	req, _ := f.last()
	if req.Header.Get("Cookie") != "uid=1; pass=abc" || req.Header.Get("User-Agent") != "Mozilla/5.0 Test" ||
		req.URL.RawQuery != "72=&87=&77=&101=&89=&90=&96=&6=&48=&54=&62=&38=&68=&20=&7=&100=&o=seeders&q=%2B%28tt1375666%29&qf=all" {
		t.Fatalf("%v %s", req.Header, req.URL.RawQuery)
	}
	// a season: the episodes with a wildcard
	if _, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Categories: []int{5040}}); err != nil {
		t.Fatal(err)
	}
	if req, _ := f.last(); req.URL.RawQuery != "23=&5=&99=&o=seeders&q=%2B%28Twin+Peaks+S02%2A%29" {
		t.Fatal(req.URL.RawQuery)
	}
	// a refused cookie: the page has no sign-out link
	f.body = "<html><form action=\"/take_login.php\"></form></html>"
	if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "cookie") {
		t.Fatal(err)
	}
	if got := iptCleanTitle("[REQUESTED] Ŧitle.2001-GRP :"); got != "itle.2001-GRP" {
		t.Fatalf("clean title: %q", got)
	}
}

func TestTorrentDay(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "torrentday.json", ctype: "application/json"}
	ix := newSite(t, "torrentday", f, map[string]string{"cookie": "uid=1; pass=abc", "freeleechOnly": "true"})
	rels, err := ix.Search(ctx, cardigann.Query{ImdbID: "1375666", Categories: []int{2030}})
	if err != nil || len(rels) != 2 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	want := model.Release{
		Title: "Inception.2010.1080p.BluRay.x264-SPARKS", GUID: ix.base() + "details.php?id=5551234", InfoURL: ix.base() + "details.php?id=5551234",
		DownloadURL: ix.base() + "download.php/5551234/5551234.torrent", PublishDate: time.Unix(1700000000, 0).UTC(),
		Categories: []int{catMoviesSD}, Size: 10737418240, Files: 2, Grabs: 901, Seeders: 44, Peers: 46, ImdbID: "tt1375666",
		DownloadVolumeFactor: 0, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 259200,
		Indexer: "TorrentDay", IndexerID: "torrentday-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("\ngot  %+v\nwant %+v", r, want)
	}
	if rels[1].DownloadVolumeFactor != 1 {
		t.Fatal(rels[1].DownloadVolumeFactor)
	}
	req, _ := f.last()
	if req.URL.Path != "/t.json" || req.URL.RawQuery != "25;103;21;44;1;free;q=tt1375666+" || req.Header.Get("Cookie") != "uid=1; pass=abc" {
		t.Fatalf("%s %s", req.URL.Path, req.URL.RawQuery)
	}
	if _, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5040}}); err != nil {
		t.Fatal(err)
	}
	if req, _ := f.last(); req.URL.RawQuery != "32;7;free;q=Twin+Peaks+S02E05" {
		t.Fatal(req.URL.RawQuery)
	}
	// the session has expired: redirection to the login page, not followed
	f.status, f.location, f.body = http.StatusFound, "/login.php?returnto=%2Ft.json", "x"
	if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "login page") {
		t.Fatal(err)
	}
}
