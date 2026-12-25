package native

// Knaben. knaben.json is written for these tests after the format read by
// Knaben.cs: the API cannot be recorded without a network.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

func newKnaben(t *testing.T, f *fakeSite) *Indexer {
	t.Helper()
	srv := httptest.NewServer(f)
	saved := knabenAPI
	knabenAPI = srv.URL + "/v1"
	t.Cleanup(func() { knabenAPI = saved; srv.Close() })
	return New(Get("knaben"), "knaben-1", "", nil, "")
}

func TestKnaben(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "knaben.json", ctype: "application/json; charset=utf-8"}
	ix := newKnaben(t, f)
	if ix.Private() || ix.Def.Type() != "public" {
		t.Fatal("Knaben is public")
	}
	rels, err := ix.Search(ctx, cardigann.Query{Keywords: "Night of the Living Dead 1968", Categories: []int{2000}})
	if err != nil || len(rels) != 3 { // neither the one without a link nor the one without a seeder
		t.Fatal(len(rels), err)
	}
	want := []model.Release{{
		// the magnet comes before the link to another site
		GUID: "https://site-a.example/torrent/1", InfoURL: "https://site-a.example/torrent/1",
		Title:     "Night.of.the.Living.Dead.1968.1080p.BluRay.x264-GRP",
		MagnetURL: "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&dn=Night", InfoHash: "0123456789ABCDEF0123456789ABCDEF01234567",
		PublishDate: time.Date(2026, 12, 1, 9, 20, 30, 0, time.UTC), // no time zone: +01:00
		Size:        8589934592, Seeders: 42, Peers: 47, Categories: []int{catMovies, catMoviesHD}, UploadVolumeFactor: 1,
		Indexer: "Knaben", IndexerID: "knaben-1",
	}, {
		GUID: "https://site-b.example/2", InfoURL: "https://site-b.example/2", Title: "Night of the Living Dead 1968 720p WEB-DL",
		DownloadURL: "https://site-b.example/2.torrent", PublishDate: time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC),
		Size: 1500000000, Seeders: 7, Peers: 7, Categories: []int{catMoviesHD}, UploadVolumeFactor: 1,
		Indexer: "Knaben", IndexerID: "knaben-1",
	}, {
		GUID: "https://site-c.example/3", InfoURL: "https://site-c.example/3", Title: "Night of the Living Dead 1968 DVDRip",
		MagnetURL: "magnet:?xt=urn:btih:89ABCDEF0123456789ABCDEF0123456789ABCDEF&dn=Night", InfoHash: "89ABCDEF0123456789ABCDEF0123456789ABCDEF",
		PublishDate: time.Date(2026, 11, 29, 7, 0, 0, 0, time.UTC),
		Size:        700000000, Seeders: 3, Peers: 4, Categories: []int{catMoviesSD}, UploadVolumeFactor: 1,
		Indexer: "Knaben", IndexerID: "knaben-1",
	}}
	for i := range want {
		if !equalRelease(rels[i], want[i]) {
			t.Errorf("\ngot  %+v\nwant %+v", rels[i], want[i])
		}
	}
	req, _ := f.last()
	if req.Method != http.MethodPost || req.URL.Path != "/v1" || req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Accept") != "application/json" {
		t.Fatalf("%s %s %v", req.Method, req.URL.Path, req.Header)
	}
}

// The requests are those of KnabenRequestGenerator.
func TestKnabenRequests(t *testing.T) {
	const (
		films  = `"categories":[3000000,3001000,3002000,3003000,3004000,3005000,3006000,3007000,3008000]}`
		series = `"categories":[2000000,2001000,2002000,2003000,2004000,2005000,2006000,2007000,2008000,6000000,6001000,6002000,6003000,6004000,6008000]}`
		first  = `{"order_by":"date","order_direction":"desc","from":0,"size":100,"hide_unsafe":true,`
		title  = first + `"search_type":"100%","search_field":"title","query":`
	)
	f := &fakeSite{body: `{"hits":[]}`, ctype: "application/json"}
	ix := newKnaben(t, f)
	for want, q := range map[string]cardigann.Query{
		title + `"Le Fabuleux Destin d'Amélie Poulain 2001",` + films: {Keywords: "Le Fabuleux Destin d’Amélie Poulain: 2001", Categories: []int{2000}},
		title + `"Twin Peaks S02E05",` + series:                       {TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}},
		title + `"Twin Peaks S02",` + series:                          {TV: true, Keywords: "Twin Peaks", Season: 2, Categories: []int{5000}},
		first + films:                                                 ix.TestQuery(),
	} {
		if rels, err := ix.Search(context.Background(), q); err != nil || len(rels) != 0 {
			t.Fatal(rels, err)
		}
		if _, got := f.last(); got != want {
			t.Errorf("\n got  %s\n want %s", got, want)
		}
	}
}

func TestKnabenErrors(t *testing.T) {
	q := cardigann.Query{Keywords: "x", Categories: []int{2000}}
	for _, c := range []struct {
		site  *fakeSite
		error string
	}{
		{&fakeSite{status: http.StatusServiceUnavailable, body: "down", ctype: "application/json"}, "HTTP answer 503"},
		{&fakeSite{body: "<html>Just a moment...</html>", ctype: "text/html"}, "invalid JSON answer"},
		{&fakeSite{body: "<html>", ctype: "application/json"}, "invalid JSON answer"},
	} {
		if _, err := newKnaben(t, c.site).Search(context.Background(), q); err == nil || !strings.Contains(err.Error(), c.error) {
			t.Errorf("%v, want %q", err, c.error)
		}
	}
	// a link that answers with a page is refused, never taken for a .torrent
	page := httptest.NewServer(&fakeSite{body: "<html>Just a moment...</html>", ctype: "text/html"})
	defer page.Close()
	if _, err := newKnaben(t, &fakeSite{}).Download(context.Background(), page.URL+"/2.torrent"); err == nil {
		t.Error("a page was taken for a .torrent")
	}
}

// Every category kept is one of a film or a series.
func TestKnabenCategories(t *testing.T) {
	f := &fakeSite{body: `{"hits":[{"title":"x","seeders":1,"categoryId":[6001000,1000000,2003000],"hash":"0123456789ABCDEF0123456789ABCDEF01234567"}]}`, ctype: "application/json"}
	rels, err := newKnaben(t, f).Search(context.Background(), cardigann.Query{TV: true, Keywords: "x", Categories: []int{5000}})
	if err != nil || len(rels) != 1 || !slices.Equal(rels[0].Categories, []int{catTVAnime, catTVUHD}) {
		t.Fatalf("%+v %v", rels, err)
	}
}
