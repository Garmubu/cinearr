package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/store"
)

// feed is a Torznab feed answering every search with one release after a
// delay.
func feed(t *testing.T, delay time.Duration, title, hash string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			fmt.Fprint(w, `<caps><searching><search available="yes"/></searching></caps>`)
			return
		}
		time.Sleep(delay)
		fmt.Fprintf(w, `<?xml version="1.0"?><rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><item><title>%s</title>
			<guid>%s</guid><link>http://x/%s.torrent</link><size>4000000000</size><torznab:attr name="infohash" value="%s"/>
			<torznab:attr name="seeders" value="20"/></item></channel></rss>`, title, hash, hash, hash)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// The manual search comes as a stream: a line before the first answer, a
// line after each indexer, then the final list with "done"; the last
// progress line holds the same releases as the final list.
func TestSearchStream(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception", OriginalTitle: "Inception", EnglishTitle: "Inception",
		OriginalLanguage: "en", Year: 2010, Status: model.StatusWanted})
	srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
	defer srv.Close()
	post := func(path string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, nil)
		req.Header.Set("X-Cinearr", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// no indexer: an ordinary error
	resp := post("/api/movies/27205/search/stream")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "error") {
		t.Fatalf("without indexer: %d %s", resp.StatusCode, b)
	}

	s := st.Settings()
	s.Indexers = []indexer.Config{
		{ID: "fast", Kind: "torznab", Name: "Fast", Enabled: true, BaseURL: feed(t, 0, "Inception.2010.1080p.BluRay.x264-GRP", "AAAA"), APIKey: "k"},
		{ID: "slow", Kind: "torznab", Name: "Slow", Enabled: true, Private: true,
			BaseURL: feed(t, 300*time.Millisecond, "Inception.2010.2160p.UHD.BluRay.x265-GRP", "BBBB"), APIKey: "k"},
	}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	resp = post("/api/movies/27205/search/stream")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var lines []app.SearchProgress
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var p app.SearchProgress
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		lines = append(lines, p)
	}
	if len(lines) != 4 {
		t.Fatalf("%d lines: %+v", len(lines), lines)
	}
	if lines[0].Pending != 2 || len(lines[0].Decisions) != 0 || lines[0].Done {
		t.Errorf("first line: %+v", lines[0])
	}
	if lines[1].Pending != 1 || len(lines[1].Decisions) != 1 || lines[1].Decisions[0].Release.InfoHash != "AAAA" {
		t.Errorf("after the fast indexer: %+v", lines[1])
	}
	last, done := lines[2], lines[3]
	if last.Pending != 0 || !done.Done || len(done.Decisions) != 2 || len(done.Indexers) != 2 {
		t.Fatalf("end: %+v / %+v", last, done)
	}
	for i := range done.Decisions {
		if done.Decisions[i].Release.InfoHash != last.Decisions[i].Release.InfoHash {
			t.Errorf("order of the final list differs from the last progress at %d", i)
		}
		if r := done.Decisions[i].Release; r.Private != (r.InfoHash == "BBBB") {
			t.Errorf("%s: private %v", r.InfoHash, r.Private)
		}
	}
}
