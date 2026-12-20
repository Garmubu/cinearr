package native

// HDBits, PassThePopcorn and BroadcasTheNet. hdbits.json,
// hdbits-string-ids.json and ptp.json come from the test files of Prowlarr
// (src/NzbDrone.Core.Test/Files/Indexers/{HdBits,PTP}, GPL-3.0), ptp.json
// shortened to two films; btn.json is written for these tests after the
// format of BroadcastheNetTorrent.cs.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
)

// fakeSite answers every request with a file of testdata (or a forced
// status) and records the requests.
type fakeSite struct {
	mu       sync.Mutex
	file     string
	ctype    string
	status   int
	location string // Location header
	body     string // forced body
	requests []*http.Request
	bodies   []string
}

func (f *fakeSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, string(b))
	if f.ctype != "" {
		w.Header().Set("Content-Type", f.ctype)
	}
	if f.location != "" {
		w.Header().Set("Location", f.location)
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
	}
	if f.body != "" {
		w.Write([]byte(f.body))
		return
	}
	if strings.Contains(r.URL.RawQuery, "action=download") {
		w.Write([]byte("d4:infod4:name1:aee"))
		return
	}
	data, _ := os.ReadFile("testdata/" + f.file)
	w.Write(data)
}

func (f *fakeSite) last() (*http.Request, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil, ""
	}
	return f.requests[len(f.requests)-1], f.bodies[len(f.bodies)-1]
}

func newSite(t *testing.T, id string, f *fakeSite, settings map[string]string) *Indexer {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return New(Get(id), id+"-1", "", settings, srv.URL+"/")
}

func TestHDBits(t *testing.T) {
	ctx := context.Background()
	for _, file := range []string{"hdbits.json", "hdbits-string-ids.json"} {
		f := &fakeSite{file: file, ctype: "application/json"}
		ix := newSite(t, "hdbits", f, map[string]string{"username": "somename", "passkey": "fakekey"})
		rels, err := ix.Search(ctx, cardigann.Query{ImdbID: "0076759", Categories: []int{2000}})
		if err != nil || len(rels) != 2 {
			t.Fatal(file, len(rels), err)
		}
		r := rels[0]
		want := model.Release{
			GUID: "HDBits-257142", Title: "Supernatural.S10E17.1080p.WEB-DL.DD5.1.H.264-ECI",
			DownloadURL: ix.base() + "download.php?id=257142&passkey=fakekey", InfoURL: ix.base() + "details.php?id=257142",
			PublishDate: time.Date(2015, 4, 4, 20, 30, 46, 0, time.UTC), Size: 1718009717,
			InfoHash: "EABC50AEF9F53CEDED84ADF14144D3368E586F3A", Peers: 47, Seeders: 46, Grabs: 49, Files: 1,
			Categories: []int{catTV}, ImdbID: "tt0078901", DownloadVolumeFactor: 0.5, UploadVolumeFactor: 1,
			Indexer: "HDBits", IndexerID: "hdbits-1", Private: true,
		}
		if !equalRelease(r, want) {
			t.Fatalf("%s:\ngot  %+v\nwant %+v", file, r, want)
		}
		req, body := f.last()
		if req.Method != http.MethodPost || req.URL.Path != "/api/torrents" || req.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("%s %s %s", req.Method, req.URL.Path, req.Header.Get("Content-Type"))
		}
		if body != `{"username":"somename","passkey":"fakekey","category":[1],"imdb":{"id":76759},"limit":100}` {
			t.Fatalf("movie by IMDb id: %s", body)
		}
	}

	f := &fakeSite{file: "hdbits.json"}
	ix := newSite(t, "hdbits", f, map[string]string{"username": "somename", "passkey": "fakekey", "codecs": "1,5", "freeleechOnly": "true"})
	bodies := map[string]cardigann.Query{
		// HDBitsRequestGeneratorFixture
		`{"username":"somename","passkey":"fakekey","category":[2,3,5],"codec":[1,5],"tvdb":{"id":392256,"season":1,"episode":"3"},"limit":100}`:   {TV: true, TvdbID: 392256, Season: 1, Episode: 3, Categories: []int{5000}},
		`{"username":"somename","passkey":"fakekey","category":[2,3,5],"codec":[1,5],"tvdb":{"id":392256,"season":2},"limit":100}`:                 {TV: true, TvdbID: 392256, Season: 2, Categories: []int{5000}},
		`{"username":"somename","passkey":"fakekey","search":"Twin Peaks S02E05","category":[2,3,5],"codec":[1,5],"limit":100}`:                    {TV: true, Keywords: "Twin Peaks", Season: 2, Episode: 5, Categories: []int{5000}},
		`{"username":"somename","passkey":"fakekey","search":"Le Fabuleux Destin d Amélie Poulain 2001","category":[1],"codec":[1,5],"limit":100}`: {Keywords: "Le Fabuleux Destin d'Amélie Poulain 2001", Categories: []int{2000}},
	}
	for want, q := range bodies {
		rels, err := ix.Search(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(rels) != 0 { // freeleech only: nothing in the answer is freeleech
			t.Fatalf("freeleech only: %d releases", len(rels))
		}
		if _, got := f.last(); got != want {
			t.Errorf("\n got  %s\n want %s", got, want)
		}
	}
	// no IMDb search for series
	n := len(f.requests)
	if rels, err := ix.Search(ctx, cardigann.Query{TV: true, ImdbID: "tt0098936", Categories: []int{5000}}); rels != nil || err != nil || len(f.requests) != n {
		t.Fatal(rels, err)
	}

	// HDBitsFixture.should_warn_on_wrong_passkey, and the query limit
	f.body = `{"status":5,"message":"Invalid authentication credentials"}`
	if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "Invalid authentication credentials") {
		t.Fatalf("wrong passkey: %v", err)
	}
	f.status, f.body = http.StatusForbidden, "x"
	if _, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "too many requests") {
		t.Fatalf("limit: %v", err)
	}
}

func TestHDBitsFactors(t *testing.T) {
	cases := []struct {
		row        hdbitsRow
		down, up   float64
		useName    bool
		wantedName string
	}{
		{hdbitsRow{FreeLeech: "yes", TypeCategory: 1, TypeMedium: 3}, 0, 1, true, "a.b"},
		{hdbitsRow{TypeCategory: 7, TypeMedium: 3}, 0, 0, true, "name"}, // XXX: the name
		{hdbitsRow{TypeCategory: 1, TypeMedium: 5}, 0.5, 1, true, "a.b"},
		{hdbitsRow{TypeCategory: 1, TypeMedium: 1}, 0.5, 1, true, "name"}, // full disc: the name
		{hdbitsRow{TypeCategory: 1, TypeMedium: 3, TypeOrigin: 1}, 0.5, 1, false, "name"},
		{hdbitsRow{TypeCategory: 1, TypeMedium: 3}, 1, 1, true, "a.b"},
	}
	for i, c := range cases {
		c.row.Name, c.row.FileName = "name", "a.b.TORRENT"
		body, _ := json.Marshal(map[string]any{"status": 0, "data": []any{map[string]any{
			"id": "1", "name": c.row.Name, "filename": c.row.FileName, "freeleech": c.row.FreeLeech,
			"type_category": c.row.TypeCategory, "type_medium": c.row.TypeMedium, "type_origin": c.row.TypeOrigin}}})
		f := &fakeSite{body: string(body)}
		ix := newSite(t, "hdbits", f, map[string]string{"username": "u", "passkey": "k", "useFilenames": map[bool]string{true: "true", false: "false"}[c.useName]})
		rels, err := ix.Search(context.Background(), cardigann.Query{Categories: []int{2000}})
		if err != nil || len(rels) != 1 {
			t.Fatal(i, rels, err)
		}
		if rels[0].DownloadVolumeFactor != c.down || rels[0].UploadVolumeFactor != c.up || rels[0].Title != c.wantedName {
			t.Errorf("case %d: %v/%v %q", i, rels[0].DownloadVolumeFactor, rels[0].UploadVolumeFactor, rels[0].Title)
		}
	}
}

func TestPassThePopcorn(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "ptp.json", ctype: "application/json"}
	ix := newSite(t, "passthepopcorn", f, map[string]string{"apiUser": "user", "apiKey": "sad"})
	rels, err := ix.Search(ctx, cardigann.Query{ImdbID: "tt2401256", TmdbID: 66276, Categories: []int{2000}})
	if err != nil || len(rels) != 9 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	base := strings.TrimRight(ix.base(), "/")
	want := model.Release{
		GUID: "PassThePopcorn-452135", Title: "The.Night.Of.S01.BluRay.AAC2.0.x264-DEPTH",
		DownloadURL: base + "/torrents.php?action=download&id=452135", InfoURL: base + "/torrents.php?id=148131&torrentid=452135",
		PublishDate: time.Date(2016, 10, 18, 23, 40, 59, 0, time.UTC), Size: 2466170624, Peers: 28, Seeders: 26, Grabs: 83,
		Categories: []int{catMovies}, ImdbID: "tt2401256", DownloadVolumeFactor: 1, UploadVolumeFactor: 1,
		MinimumRatio: 1, MinimumSeedTime: 345600, Indexer: "PassThePopcorn", IndexerID: "passthepopcorn-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("\ngot  %+v\nwant %+v", r, want)
	}
	req, _ := f.last()
	if req.Header.Get("ApiUser") != "user" || req.Header.Get("ApiKey") != "sad" ||
		req.URL.RawQuery != "action=advanced&json=noredirect&grouping=0&order_by=time&order_way=desc&searchstr=tt2401256" {
		t.Fatalf("%v %s", req.Header, req.URL.RawQuery)
	}
	// the latest releases: the categories; the options
	ix.Settings["freeleechOnly"], ix.Settings["goldenPopcornOnly"] = "true", "true"
	if rels, err := ix.Search(ctx, cardigann.Query{Categories: []int{2000}}); err != nil || len(rels) != 0 {
		t.Fatal(len(rels), err)
	}
	if req, _ := f.last(); req.URL.RawQuery != "action=advanced&json=noredirect&grouping=0&order_by=time&order_way=desc&searchstr=&freetorrent=1&scene=2&filter_cat[1]=1&filter_cat[2]=1&filter_cat[3]=1&filter_cat[4]=1&filter_cat[5]=1&filter_cat[6]=1" {
		t.Fatalf("latest: %s", req.URL.RawQuery)
	}
	// no series, no TMDB search
	n := len(f.requests)
	for _, q := range []cardigann.Query{{TV: true, Keywords: "Twin Peaks", Season: 1, Categories: []int{5000}}, {TmdbID: 66276, Categories: []int{2000}}} {
		if rels, err := ix.Search(ctx, q); rels != nil || err != nil {
			t.Fatal(q, rels, err)
		}
	}
	if len(f.requests) != n {
		t.Fatal("searched")
	}
	// the download carries the API keys
	res, err := ix.Download(ctx, base+"/torrents.php?action=download&id=452135")
	if err != nil || len(res.Torrent) == 0 {
		t.Fatal(res, err)
	}
	if req, _ := f.last(); req.Header.Get("ApiKey") != "sad" {
		t.Fatal("download without the key")
	}
	// the limits of the API
	f.status, f.body = http.StatusTooManyRequests, "We are not a TV indexer"
	if _, err := ix.Search(ctx, cardigann.Query{Keywords: "x", Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "no series") {
		t.Fatal(err)
	}
	f.status, f.body = http.StatusForbidden, "x"
	if _, err := ix.Search(ctx, cardigann.Query{Keywords: "x", Categories: []int{2000}}); err == nil || !strings.Contains(err.Error(), "too many requests") {
		t.Fatal(err)
	}
}

func TestPassThePopcornFreeleech(t *testing.T) {
	f := &fakeSite{ctype: "application/json", body: `{"TotalResults":"1","Movies":[{"GroupId":"1","CategoryId":"1","ImdbId":"","Torrents":[
		{"Id":1,"Size":"10","UploadTime":"2020-01-01 00:00:00","Snatched":"0","Seeders":"1","Leechers":"0","ReleaseName":"A","FreeleechType":"Freeleech"},
		{"Id":2,"Size":"10","UploadTime":"2020-01-01 00:00:00","Snatched":"0","Seeders":"1","Leechers":"0","ReleaseName":"B","FreeleechType":"Neutral Leech"},
		{"Id":3,"Size":"10","UploadTime":"2020-01-01 00:00:00","Snatched":"0","Seeders":"1","Leechers":"0","ReleaseName":"C","FreeleechType":"Half Leech"}]}]}`}
	ix := newSite(t, "passthepopcorn", f, map[string]string{"apiUser": "u", "apiKey": "k"})
	rels, err := ix.Search(context.Background(), cardigann.Query{Keywords: "x", Categories: []int{2000}})
	if err != nil || len(rels) != 3 {
		t.Fatal(rels, err)
	}
	got := [][2]float64{}
	for _, r := range rels {
		got = append(got, [2]float64{r.DownloadVolumeFactor, r.UploadVolumeFactor})
	}
	if !slices.Equal(got, [][2]float64{{0, 1}, {0, 0}, {0.5, 1}}) {
		t.Fatal(got)
	}
}

func TestBroadcasTheNetQueries(t *testing.T) {
	// BroadcastheNetRequestGeneratorFixture
	enc := func(qs []btnQuery) string { b, _ := json.Marshal(qs); return string(b) }
	cases := []struct {
		q    cardigann.Query
		want string
	}{
		{cardigann.Query{TV: true}, `[{}]`},
		{cardigann.Query{TV: true, TvdbID: 371980, Season: 1}, `[{"category":"Season","name":"Season 1%","tvdb":"371980"},{"category":"Episode","name":"S01E%","tvdb":"371980"}]`},
		{cardigann.Query{TV: true, TvdbID: 371980, Season: 1, Episode: 3}, `[{"category":"Episode","name":"S01E%03%","tvdb":"371980"}]`},
		{cardigann.Query{TV: true, TvdbID: 371980, Season: 1, Episode: 100}, `[{"category":"Episode","name":"S01E100%","tvdb":"371980"}]`},
		{cardigann.Query{TV: true, TvdbID: 371980, ImdbID: "tt0098936"}, `[{"tvdb":"371980"}]`},
		{cardigann.Query{TV: true, ImdbID: "0098936", Season: 2, Episode: 5}, `[{"category":"Episode","name":"S02E%05%","imdb":"tt0098936"}]`},
		{cardigann.Query{TV: true, Keywords: "Malcolm in the Middle"}, `[{"search":"Malcolm%in%the%Middle"}]`},
		{cardigann.Query{TV: true, Keywords: "Malcolm in the Middle", Season: 2}, `[{"category":"Season","name":"Season 2%","search":"Malcolm%in%the%Middle"},{"category":"Episode","name":"S02E%","search":"Malcolm%in%the%Middle"}]`},
		{cardigann.Query{TV: true, Keywords: "Malcolm in the Middle", Season: 2, Episode: 5}, `[{"category":"Episode","name":"S02E%05%","search":"Malcolm%in%the%Middle"}]`},
		{cardigann.Query{TV: true, Keywords: "1071", TvdbID: 81797}, `null`},
	}
	for _, c := range cases {
		if got := enc(btnQueries(c.q)); got != c.want {
			t.Errorf("%+v:\n got  %s\n want %s", c.q, got, c.want)
		}
	}
}

func TestBroadcasTheNet(t *testing.T) {
	ctx := context.Background()
	f := &fakeSite{file: "btn.json", ctype: "application/json"}
	ix := newSite(t, "broadcasthenet", f, map[string]string{"apiKey": "KEY"})
	rels, err := ix.Search(ctx, cardigann.Query{TV: true, TvdbID: 70533, Season: 2, Episode: 5, Categories: []int{5000}})
	if err != nil || len(rels) != 2 {
		t.Fatal(len(rels), err)
	}
	r := rels[0]
	want := model.Release{
		GUID: "BTN-900002", InfoURL: "http://broadcasthe.net/torrents.php?id=400002&torrentid=900002",
		DownloadURL: "http://broadcasthe.net/torrents.php?action=download&id=900002&authkey=AUTH&torrent_pass=PASS",
		Title:       "Twin.Peaks.S02E05.1080p.BluRay.x264-NOTAG", Categories: []int{catTVHD},
		InfoHash: "0123456789ABCDEF0123456789ABCDEF01234567", Size: 4294967296, Grabs: 31, Seeders: 25, Peers: 27,
		PublishDate: time.Unix(1733000000, 0).UTC(), ImdbID: "tt0098936",
		DownloadVolumeFactor: 0, UploadVolumeFactor: 1, MinimumRatio: 1, MinimumSeedTime: 86400,
		Indexer: "BroadcasTheNet", IndexerID: "broadcasthenet-1", Private: true,
	}
	if !equalRelease(r, want) {
		t.Fatalf("\ngot  %+v\nwant %+v", r, want)
	}
	// a season pack on a full disc: codec names, unknown resolution
	if s := rels[1]; s.Title != "Twin.Peaks.S02.COMPLETE.BluRay.AVC-NOTAG" || !slices.Equal(s.Categories, []int{catTV}) || s.MinimumSeedTime != 432000 || s.ImdbID != "" {
		t.Fatalf("%+v", s)
	}
	req, body := f.last()
	var msg struct {
		JSONRPC string          `json:"jsonrpc"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		ID      string          `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &msg); err != nil || req.Method != http.MethodPost || msg.JSONRPC != "2.0" || msg.Method != "getTorrents" || len(msg.ID) != 8 ||
		string(msg.Params) != `["KEY",{"category":"Episode","name":"S02E%05%","tvdb":"70533"},100,0]` {
		t.Fatalf("%s %v", body, err)
	}
	// the test of the settings reads the latest episodes; no film search
	if q := ix.TestQuery(); !q.TV {
		t.Fatal("test query of a site for series only")
	}
	n := len(f.requests)
	if rels, err := ix.Search(ctx, cardigann.Query{Keywords: "Inception 2010", Categories: []int{2000}}); rels != nil || err != nil || len(f.requests) != n {
		t.Fatal("film search on BTN", rels, err)
	}
	// errors
	for status, body := range map[int]string{
		http.StatusUnauthorized:       "check the API key",
		http.StatusServiceUnavailable: "150 API requests",
	} {
		f.status, f.body = status, "x"
		if _, err := ix.Search(ctx, cardigann.Query{TV: true, Categories: []int{5000}}); err == nil || !strings.Contains(err.Error(), body) {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
	f.status = 0
	for answer, msg := range map[string]string{
		`{"result":null,"error":{"code":-32001,"message":"Invalid API Key"}}`: "Invalid API Key",
		`Call Limit Exceeded`: "150 API requests",
		`{"result":{"results":"0","torrents":[]},"error":null}`: "",
	} {
		f.body = answer
		rels, err := ix.Search(ctx, cardigann.Query{TV: true, Categories: []int{5000}})
		if msg == "" && (err != nil || len(rels) != 0) || msg != "" && (err == nil || !strings.Contains(err.Error(), msg)) {
			t.Errorf("%s: %v %v", answer, rels, err)
		}
	}
}
