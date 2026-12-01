package indexer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/model"
)

// fakeFeed is a Torznab feed answering every search with items "title:hash"
// after a delay.
func fakeFeed(t *testing.T, delay time.Duration, items ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("t") == "caps" {
			fmt.Fprint(w, `<caps><searching><search available="yes"/></searching></caps>`)
			return
		}
		time.Sleep(delay)
		var b strings.Builder
		for _, it := range items {
			title, hash, _ := strings.Cut(it, ":")
			fmt.Fprintf(&b, `<item><title>%s</title><guid>%s</guid><link>http://x/%s.torrent</link><size>1000</size>
				<torznab:attr name="infohash" value="%s"/><torznab:attr name="seeders" value="5"/></item>`, title, hash, hash, hash)
		}
		fmt.Fprintf(w, `<?xml version="1.0"?><rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>%s</channel></rss>`, b.String())
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The progress of a search comes before the first answer, then after each
// one, with every release so far; the releases of a private feed are
// marked, and a torrent found on a public site and on a private tracker is
// kept from the public one.
func TestSearchProgress(t *testing.T) {
	public := fakeFeed(t, 0, "Inception.2010.1080p:AAAA", "Inception.2010.720p:BBBB")
	private := fakeFeed(t, 300*time.Millisecond, "Inception.2010.1080p:AAAA", "Inception.2010.2160p:CCCC")
	cfgs := []Config{
		{ID: "pub", Kind: "torznab", Name: "Public", Enabled: true, BaseURL: public.URL, APIKey: "k"},
		{ID: "priv", Kind: "torznab", Name: "Private", Enabled: true, BaseURL: private.URL, APIKey: "k", Private: true},
		{ID: "off", Kind: "torznab", Name: "Off", Enabled: false, BaseURL: public.URL},
	}
	type step struct {
		titles  []string
		indexer int
		pending int
	}
	var mu sync.Mutex
	var steps []step
	progress := func(rels []model.Release, results []IndexerResult, pending int) {
		mu.Lock()
		defer mu.Unlock()
		var ts []string
		for _, r := range rels {
			ts = append(ts, fmt.Sprintf("%s@%s", r.InfoHash, r.IndexerID))
		}
		steps = append(steps, step{ts, len(results), pending})
	}
	m := NewManager(nil)
	rels, results := m.SearchMovie(context.Background(), cfgs, MovieQuery{Title: "Inception", Year: 2010}, progress)

	if len(steps) != 3 {
		t.Fatalf("steps = %+v", steps)
	}
	if s := steps[0]; len(s.titles) != 0 || s.pending != 2 || s.indexer != 0 {
		t.Errorf("before the answers: %+v", s)
	}
	if s := steps[1]; strings.Join(s.titles, ",") != "AAAA@pub,BBBB@pub" || s.pending != 1 {
		t.Errorf("after the public feed: %+v", s)
	}
	if s := steps[2]; strings.Join(s.titles, ",") != "AAAA@pub,BBBB@pub,CCCC@priv" || s.pending != 0 || s.indexer != 2 {
		t.Errorf("after the private feed: %+v", s)
	}
	if len(rels) != 3 || len(results) != 2 {
		t.Fatalf("final: %d releases, %d answers", len(rels), len(results))
	}
	for _, r := range rels {
		if r.Private != (r.InfoHash == "CCCC") {
			t.Errorf("%s: private %v", r.InfoHash, r.Private)
		}
	}
	for _, res := range results {
		if res.Private != (res.ID == "priv") {
			t.Errorf("%s: private %v", res.ID, res.Private)
		}
	}

	// the private copy is replaced by a public one found later
	got := dedupe([]model.Release{{InfoHash: "aaaa", IndexerID: "priv", Private: true}, {InfoHash: "AAAA", IndexerID: "pub"}})
	if len(got) != 1 || got[0].IndexerID != "pub" {
		t.Errorf("dedupe = %+v", got)
	}
}

// The indexers are listed from the most preferred (priority 1) to the
// least, then by name.
func TestSorted(t *testing.T) {
	got := Sorted([]Config{{Name: "b", Priority: 25}, {Name: "Z", Priority: 1}, {Name: "a", Priority: 25}, {Name: "last", Priority: 50}})
	var names []string
	for _, c := range got {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "Z,a,b,last" {
		t.Errorf("order = %v", names)
	}
	m := NewManager(nil)
	if !m.IsPrivate(context.Background(), Config{Kind: "torznab", Private: true}) || m.IsPrivate(context.Background(), Config{Kind: "torznab"}) {
		t.Error("private Torznab feed")
	}
}
