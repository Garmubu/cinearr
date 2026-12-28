package native

// TorrentsCSV. The answer is written for these tests in the format of the
// API: Prowlarr has no recorded one.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/torrent"
)

func TestTorrentsCSV(t *testing.T) {
	answer, err := os.ReadFile("testdata/torrentscsv.json")
	if err != nil {
		t.Fatal(err)
	}
	status := http.StatusOK
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("header %v", r.Header)
		}
		w.WriteHeader(status)
		w.Write(answer)
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	ix := New(Get("torrentscsv"), "csv-1", "", nil, srv.URL)
	if ix.Private() || ix.Def.Type() != "public" {
		t.Error("TorrentsCSV is a public site")
	}
	// the requests of Prowlarr; nothing under 3 characters
	for _, c := range []struct {
		q    cardigann.Query
		want string
	}{
		{cardigann.Query{Keywords: "Night of the Living Dead 1968", Categories: []int{2000}}, "/service/search?size=100&q=Night+of+the+Living+Dead+1968"},
		{cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}}, "/service/search?size=100&q=Twin+Peaks+S02E05"},
		{cardigann.Query{TV: true, Keywords: "Twin Peaks", Season: 2, Categories: []int{5000}}, "/service/search?size=100&q=Twin+Peaks+S02"},
		{cardigann.Query{Keywords: "Up", Categories: []int{2000}}, ""},
		{cardigann.Query{Categories: []int{2000}}, ""},
		{ix.TestQuery(), "/service/search?size=100&q=test"},
	} {
		asked = nil
		rels, err := ix.Search(ctx, c.q)
		if err != nil || strings.Join(asked, " ") != c.want || (len(rels) > 0) != (c.want != "") {
			t.Errorf("%+v: %v, %d releases, %v", c.q, asked, len(rels), err)
		}
	}
	rels, _ := ix.Search(ctx, cardigann.Query{Keywords: "test"})
	magnet := func(hash, title string) string { return torrent.BuildMagnet(strings.ToUpper(hash), title) }
	const hillbillies, night = "The Beverly Hillbillies S01E02 720p WEB-DL [Group] & co", "Night.of.the.Living.Dead.1968.1080p.BluRay.x264-OPEN"
	want := []model.Release{{ // the latest first
		GUID: "magnet:?xt=urn:btih:89abcdef0123456789abcdef0123456789abcdef", InfoURL: srv.URL + "/search?q=The+Beverly+Hillbillies+S01E02+720p+WEB-DL+%5BGroup%5D+%26+co",
		InfoHash: "89ABCDEF0123456789ABCDEF0123456789ABCDEF", MagnetURL: magnet("89abcdef0123456789abcdef0123456789abcdef", hillbillies), Title: hillbillies,
		Size: 734003200, Seeders: 3, Peers: 3, Categories: []int{catOther}, PublishDate: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		UploadVolumeFactor: 1, Indexer: "TorrentsCSV", IndexerID: "csv-1",
	}, {
		GUID: "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567", InfoURL: srv.URL + "/search?q=" + night,
		InfoHash: "0123456789ABCDEF0123456789ABCDEF01234567", MagnetURL: magnet("0123456789abcdef0123456789abcdef01234567", night), Title: night,
		Size: 8589934592, Seeders: 42, Peers: 47, Grabs: 1234, Categories: []int{catOther}, PublishDate: time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC),
		UploadVolumeFactor: 1, Indexer: "TorrentsCSV", IndexerID: "csv-1",
	}}
	if len(rels) != len(want) {
		t.Fatalf("%+v", rels)
	}
	for i := range want {
		if !equalRelease(rels[i], want[i]) {
			t.Errorf("\ngot  %+v\nwant %+v", rels[i], want[i])
		}
	}
	// the magnet link is one the download accepts
	if m, err := torrent.ParseMagnet(rels[1].MagnetURL); err != nil || m.InfoHash != rels[1].InfoHash || m.Name != night || len(m.Trackers) == 0 {
		t.Errorf("%+v %v", m, err)
	}
	// the name is enough to read what they are
	if m := parser.ParseMovieTitle(rels[1].Title, false); m == nil || m.Year != 1968 || m.Quality.Quality.Name != "Bluray-1080p" {
		t.Errorf("%+v", m)
	}
	if e := parser.ParseEpisodeTitle(rels[0].Title); e == nil || e.Season != 1 || len(e.Episodes) != 1 || e.Episodes[0] != 2 {
		t.Errorf("%+v", e)
	}
	// nothing, a page instead of an answer, a site that is down
	for body, fails := range map[string]bool{`{"torrents":[]}`: false, `{}`: false, "<html>": true} {
		answer = []byte(body)
		if rels, err := ix.Search(ctx, cardigann.Query{Keywords: "test"}); len(rels) != 0 || (err != nil) != fails {
			t.Errorf("%s: %v %v", body, rels, err)
		}
	}
	status = http.StatusBadGateway
	if _, err := ix.Search(ctx, cardigann.Query{Keywords: "test"}); err == nil || !strings.Contains(err.Error(), "502") {
		t.Error(err)
	}
}
