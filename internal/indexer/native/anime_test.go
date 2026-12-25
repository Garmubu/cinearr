package native

// SubsPlease and Anidex. subsplease.json and anidex.html are written for
// these tests after the format read by SubsPlease.cs and Anidex.cs: the
// sites cannot be recorded without a network.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

func TestSubsPlease(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "subsplease.json", ctype: "application/json"}
	ix := newSite(t, "subsplease", f, nil)
	rels, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "Spy x Family", Season: 2, Episode: 5, Categories: []int{5000}})
	if err != nil || len(rels) != 3 { // neither the download without a magnet
		t.Fatal(len(rels), err)
	}
	const (
		small = "magnet:?xt=urn:btih:YBNOIOJ2KMFRRLWXR6KZ4KXHQZB4VPHR&dn=%5BSubsPlease%5D%20Spy%20x%20Family%20S2%20-%2005%20%28480p%29.mkv&xl=366477312&tr=http%3A%2F%2Ftracker.example%2Fannounce"
		large = "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&dn=%5BSubsPlease%5D%20Spy%20x%20Family%20S2%20-%2005%20%281080p%29.mkv"
		film  = "magnet:?xt=urn:btih:89ABCDEF0123456789ABCDEF0123456789ABCDEF&dn=Suzume"
	)
	base := model.Release{Files: 1, Seeders: 1, Peers: 2, MinimumRatio: 1, MinimumSeedTime: 172800, UploadVolumeFactor: 1,
		Categories: []int{catTVAnime}, Indexer: "SubsPlease", IndexerID: "subsplease-1",
		InfoURL: ix.base() + "shows/spy-x-family-s2/", PublishDate: time.Date(2023, 11, 4, 15, 31, 8, 0, time.UTC)}
	want := []model.Release{base, base, base}
	want[0].Title, want[0].GUID, want[0].MagnetURL, want[0].InfoHash, want[0].Size = "[SubsPlease] Spy x Family S2 - 05 (480p)", small, small, rels[0].InfoHash, 366477312
	want[1].Title, want[1].GUID, want[1].MagnetURL, want[1].InfoHash, want[1].Size = "[SubsPlease] Spy x Family S2 - 05 (1080p)", large, large, "0123456789ABCDEF0123456789ABCDEF01234567", 1395864371
	want[2].Title, want[2].GUID, want[2].MagnetURL, want[2].InfoHash, want[2].Size = "[SubsPlease] Suzume no Tojimari - Movie (720p)", film, film, "89ABCDEF0123456789ABCDEF0123456789ABCDEF", 700<<20
	want[2].Categories, want[2].InfoURL, want[2].PublishDate = []int{catTVAnime, catMoviesOther}, ix.base()+"shows/suzume-no-tojimari/", time.Date(2023, 11, 1, 20, 0, 0, 0, time.UTC)
	for i := range want {
		if !equalRelease(rels[i], want[i]) {
			t.Errorf("\ngot  %+v\nwant %+v", rels[i], want[i])
		}
	}
	if len(rels[0].InfoHash) != 40 { // written in base 32 by the site
		t.Errorf("hash %q", rels[0].InfoHash)
	}
	// a search of films keeps the films
	if rels, err := ix.Search(ctx, cardigann.Query{Keywords: "Suzume 2022", Categories: []int{2000}}); err != nil || len(rels) != 1 || rels[0].Title != want[2].Title {
		t.Errorf("%+v %v", rels, err)
	}
}

// The searches are those of SubsPleaseRequestGenerator.
func TestSubsPleaseRequests(t *testing.T) {
	f := &fakeSite{body: "[]", ctype: "application/json"}
	ix := newSite(t, "subsplease", f, nil)
	for want, q := range map[string]cardigann.Query{
		"tz=UTC&f=search&s=Spy+x+Family+05":         {TV: true, Keywords: "Spy x Family", Season: 1, Episode: 5},
		"tz=UTC&f=search&s=Spy+x+Family+S2+05":      {TV: true, Keywords: "Spy x Family", Season: 2, Episode: 5},
		"tz=UTC&f=search&s=Spy+x+Family+S3":         {TV: true, Keywords: "Spy x Family", Season: 3},
		"tz=UTC&f=search&s=Shingeki+no+Kyojin+42":   {TV: true, Keywords: "Shingeki no Kyojin 42"}, // by number: no season
		"tz=UTC&f=search&s=Suzume+no+Tojimari+2022": {Keywords: "Suzume no Tojimari 2022"},
		"tz=UTC&f=search&s=Title":                   {Keywords: "[SubsPlease] Title 1080p"},
		"tz=UTC&f=latest":                           ix.TestQuery(),
	} {
		if rels, err := ix.Search(context.Background(), q); err != nil || len(rels) != 0 {
			t.Fatal(rels, err)
		}
		if req, _ := f.last(); req.URL.RawQuery != want || req.URL.Path != "/api/" {
			t.Errorf("%s?%s, want %s", req.URL.Path, req.URL.RawQuery, want)
		}
	}
}

func TestSubsPleaseAnswers(t *testing.T) {
	q := cardigann.Query{TV: true, Keywords: "x"}
	for _, body := range []string{"[]", " ", "{}"} {
		if rels, err := newSite(t, "subsplease", &fakeSite{body: body}, nil).Search(context.Background(), q); err != nil || len(rels) != 0 {
			t.Errorf("%q: %v %v", body, rels, err)
		}
	}
	for error, f := range map[string]*fakeSite{
		"HTTP answer 503":     {status: http.StatusServiceUnavailable, body: "down"},
		"invalid JSON answer": {body: "<html>Just a moment...</html>"},
	} {
		if _, err := newSite(t, "subsplease", f, nil).Search(context.Background(), q); err == nil || !strings.Contains(err.Error(), error) {
			t.Errorf("%v, want %q", err, error)
		}
	}
}

func TestAnidex(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "anidex.html", ctype: "text/html"}
	ix := newSite(t, "anidex", f, nil)
	rels, err := ix.Search(ctx, cardigann.Query{TV: true, Keywords: "Shingeki no Kyojin", Season: 3, Episode: 5, Categories: []int{5000}})
	if err != nil || len(rels) != 2 {
		t.Fatal(len(rels), err)
	}
	want := []model.Release{{
		GUID: ix.base() + "torrent/101", InfoURL: ix.base() + "torrent/101", DownloadURL: ix.base() + "dl/101",
		MagnetURL: "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&dn=Shingeki", InfoHash: "0123456789ABCDEF0123456789ABCDEF01234567",
		Title: "[Group] Shingeki no Kyojin - 42 (1080p) [ABCD1234].mkv [English]", Size: 1503238553, Seeders: 12, Peers: 15, Grabs: 1234,
		PublishDate: time.Date(2018, 7, 29, 18, 2, 3, 0, time.UTC), Categories: []int{catTVAnime}, UploadVolumeFactor: 1,
		Indexer: "Anidex", IndexerID: "anidex-1",
	}, {
		GUID: ix.base() + "torrent/102", InfoURL: ix.base() + "torrent/102", DownloadURL: ix.base() + "dl/102",
		Title: "Shingeki no Kyojin S03E05 VF 720p [French]", Size: 367525888, Grabs: 5,
		PublishDate: time.Date(2018, 7, 30, 8, 0, 0, 0, time.UTC), Categories: []int{catTVAnime}, UploadVolumeFactor: 1,
		Indexer: "Anidex", IndexerID: "anidex-1",
	}}
	for i := range want {
		if !equalRelease(rels[i], want[i]) {
			t.Errorf("\ngot  %+v\nwant %+v", rels[i], want[i])
		}
	}
	// animes only: no search of films
	n := len(f.requests)
	if rels, err := ix.Search(ctx, cardigann.Query{Keywords: "Suzume 2022", Categories: []int{2000}}); err != nil || len(rels) != 0 || len(f.requests) != n {
		t.Error(rels, err)
	}
}

// The searches are those of AnidexRequestGenerator.
func TestAnidexRequests(t *testing.T) {
	const start = "page=search&s=upload_timestamp&o=desc&group_id=0&q="
	f := &fakeSite{body: "<html></html>", ctype: "text/html"}
	for _, c := range []struct {
		settings map[string]string
		q        cardigann.Query
		want     string
	}{
		{nil, cardigann.Query{TV: true, Keywords: "Spy x Family", Season: 1, Episode: 5, Categories: []int{5000}}, start + "Spy+x+Family+S01E05&id=1,2,3,4,5"},
		{nil, cardigann.Query{TV: true, Keywords: "Spy x Family", Season: 2, Episode: 5, Categories: []int{5000}}, start + "Spy+x+Family+S02E05&id=1,2,3,4,5"},
		{nil, cardigann.Query{TV: true, Keywords: "Shingeki no Kyojin 42", Categories: []int{5000}}, start + "Shingeki+no+Kyojin+42&id=1,2,3,4,5"},
		{map[string]string{"authorisedOnly": "true", "languagesOnly": "1,10"}, New(Get("anidex"), "", "", nil, "").TestQuery(), start + "&a=1&id=1,2,3,4,5&lang_id=1,10"},
	} {
		if rels, err := newSite(t, "anidex", f, c.settings).Search(context.Background(), c.q); err != nil || len(rels) != 0 { // nothing found
			t.Fatal(rels, err)
		}
		if req, _ := f.last(); req.URL.RawQuery != c.want {
			t.Errorf("\n got  %s\n want %s", req.URL.RawQuery, c.want)
		}
	}
	bad := &fakeSite{status: http.StatusForbidden, body: "<html>DDoS-Guard</html>"}
	if _, err := newSite(t, "anidex", bad, nil).Search(context.Background(), cardigann.Query{TV: true, Keywords: "x", Categories: []int{5000}}); err == nil || !strings.Contains(err.Error(), "HTTP answer 403") {
		t.Error(err)
	}
}
