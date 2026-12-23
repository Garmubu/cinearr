package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cinearr/internal/bt"
	"cinearr/internal/crossseed"
	"cinearr/internal/indexer"
	"cinearr/internal/model"
	"cinearr/internal/store"
	"cinearr/internal/torrent"
)

const passkey = "0123456789abcdef0123456789abcdef"

func torznabConfig(id, name, url string) indexer.Config {
	return indexer.Config{ID: id, Name: name, Kind: "torznab", BaseURL: url, Enabled: true}
}

func setIndexers(a *App, cfgs ...indexer.Config) {
	s := a.Store.Settings()
	s.Indexers = cfgs
	s.CrossSeed.Indexers = nil
	for _, c := range cfgs {
		s.CrossSeed.Indexers = append(s.CrossSeed.Indexers, c.ID)
	}
	_ = a.Store.SaveSettings(s)
}

// dangerous adds an executable to the file list of a .torrent.
func dangerous(t *testing.T, data []byte) []byte {
	t.Helper()
	v, err := torrent.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	root := v.(map[string]any)
	delete(root, "\x00info-raw")
	info := root["info"].(map[string]any)
	info["files"] = append(info["files"].([]any), map[string]any{"length": int64(10), "path": []any{[]byte("Codec.exe")}})
	return torrent.Encode(root)
}

// Every ticked tracker has its result in the report, whatever it gave.
func TestCrossSeedReport(t *testing.T) {
	f := newCSFixture(t, nil, &store.CrossSeedSettings{Enabled: true})
	a := f.a
	size := int64(filmSize + 3300)
	const name = "Film.2010.1080p.BluRay-GRP"
	other := renamed(t, f, name)
	om, _ := bt.ParseTorrent(other)
	for i := range om.Files {
		if strings.HasSuffix(om.Files[i].Path, "fr.srt") {
			other = renameFile(t, other, "fr.srt", "en.srt")
		}
	}
	feeds := []struct {
		id, want string
		items    []fakeItem
	}{
		{"added", crossseed.Added, []fakeItem{{name, size + 9, nil}, {name, size, withSource(t, f.data, "A")}}},
		{"present", crossseed.Present, []fakeItem{{name, size, f.data}}},
		{"none", crossseed.NoResult, nil},
		{"size", crossseed.Sizes, []fakeItem{{name, size + 1, nil}, {name, size - 1, nil}}},
		{"files", crossseed.Files, []fakeItem{{name, size, other}}},
		{"unsafe", crossseed.Unsafe, []fakeItem{{name, size, dangerous(t, f.data)}}},
		{"fetch", crossseed.Fetch, []fakeItem{{name, size, []byte("<html>login</html>")}}},
		{"links", crossseed.NoLinks, []fakeItem{{"Other name", size, renamed(t, f, "Other name")}}},
		{"data", crossseed.Data, []fakeItem{{name, size, changed(t, f)}}},
	}
	var cfgs []indexer.Config
	want := map[string]string{}
	for _, x := range feeds {
		cfgs = append(cfgs, torznabConfig(x.id, x.id, newTorznab(t, x.items...).srv.URL))
		want[x.id] = x.want
	}
	// a site that answers an error naming the passkey, its origin, an
	// indexer turned off, one searched ten days ago
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<rss><error code="100" description="Invalid passkey ` + "https://tracker.org/dl/" + passkey + `/x?passkey=` + passkey + `"/></rss>`))
	}))
	defer bad.Close()
	off := torznabConfig("disabled", "disabled", "http://127.0.0.1:1")
	off.Enabled = false
	cfgs = append(cfgs, torznabConfig("error", "error", bad.URL), torznabConfig("origin", "Origin", "http://127.0.0.1:1"),
		torznabConfig("recent", "recent", "http://127.0.0.1:1"), off)
	want["error"], want["origin"], want["recent"], want["disabled"] = crossseed.Failed, crossseed.Origin, crossseed.Recent, crossseed.Disabled
	setIndexers(a, cfgs...)
	ago := time.Now().Add(-10 * 24 * time.Hour)
	a.crossState().MarkSearched(f.source, "recent", ago)
	// the folder of the hard links cannot be made: a file has its name
	if err := os.WriteFile(filepath.Join(f.dl, "cross-seed"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	history := len(a.Store.History())
	a.crossSeedJob(context.Background(), csJob{ref: MovieRef(27205), source: f.source, origin: "Origin"})

	act := a.CrossSeedActivity()
	if len(act.Reports) != 1 {
		t.Fatalf("%d reports", len(act.Reports))
	}
	rep := act.Reports[0]
	if rep.Kind != crossseed.KindImport || rep.Movie != 27205 || rep.Title != "Film (2010)" || rep.Reason != "" || time.Since(rep.Date) > time.Minute {
		t.Errorf("report %+v", rep)
	}
	if len(rep.Trackers) != len(cfgs) {
		t.Errorf("%d results for %d trackers", len(rep.Trackers), len(cfgs))
	}
	got := map[string]crossseed.TrackerReport{}
	for _, x := range rep.Trackers {
		got[x.IndexerID] = x
		if x.Outcome != want[x.IndexerID] {
			t.Errorf("%s: %q (%s), want %q", x.IndexerID, x.Outcome, x.Detail, want[x.IndexerID])
		}
	}
	if got["size"].Count != 2 || got["none"].Count != 0 {
		t.Errorf("counts %+v %+v", got["size"], got["none"])
	}
	if !got["recent"].Searched.Equal(ago) {
		t.Errorf("last search %v", got["recent"].Searched)
	}
	for _, id := range []string{"unsafe", "fetch", "links", "error"} {
		if got[id].Detail == "" {
			t.Errorf("%s: no detail", id)
		}
	}
	// the history only tells what was added and abandoned
	if h := a.Store.History(); len(h) != history+2 {
		t.Errorf("history %v", historyOf(a, "cross-seed"))
	}
	// no secret, no link, neither for the interface nor in the file
	js, _ := json.Marshal(act)
	raw, err := os.ReadFile(filepath.Join(a.Store.Dir(), crossseed.ReportsFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{string(js), string(raw)} {
		if strings.Contains(text, passkey) || strings.Contains(text, "/dl/") {
			t.Errorf("secret in the reports: %s", text)
		}
	}
	if strings.Contains(string(raw), passkey[:12]) {
		t.Error("part of the passkey in the file")
	}
}

// renameFile renames a file in the list of a .torrent.
func renameFile(t *testing.T, data []byte, from, to string) []byte {
	t.Helper()
	v, err := torrent.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	root := v.(map[string]any)
	delete(root, "\x00info-raw")
	for _, f := range root["info"].(map[string]any)["files"].([]any) {
		p := f.(map[string]any)["path"].([]any)
		if string(p[len(p)-1].([]byte)) == from {
			p[len(p)-1] = []byte(to)
		}
	}
	return torrent.Encode(root)
}

// A source that cannot be searched says why.
func TestCrossSeedNothingSearched(t *testing.T) {
	f := newCSFixture(t, nil, &store.CrossSeedSettings{Enabled: true})
	a := f.a
	ctx := context.Background()
	last := func() crossseed.Report { return a.CrossSeedActivity().Reports[0] }
	job := csJob{ref: MovieRef(27205), source: f.source}

	a.crossSeedJob(ctx, job)
	if r := last(); r.Reason != crossseed.NoTracker {
		t.Errorf("no tracker ticked: %+v", r)
	}
	feed := newTorznab(t)
	setIndexers(a, torznabConfig("a", "A", feed.srv.URL))
	a.crossSeedJob(ctx, csJob{ref: MovieRef(27205), source: strings.Repeat("AB", 20)})
	if r := last(); r.Reason != crossseed.Absent {
		t.Errorf("source not in the client: %+v", r)
	}
	if err := a.Engine().StopSeeding(f.source); err != nil {
		t.Fatal(err)
	}
	a.crossSeedJob(ctx, job)
	if r := last(); r.Reason != crossseed.Stopped {
		t.Errorf("source stopped: %+v", r)
	}
	// another client, stopped, or with the source half downloaded
	client := func(state string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v2/auth/login":
				w.Write([]byte("Ok."))
			case "/api/v2/app/webapiVersion":
				w.Write([]byte("2.9.3"))
			case "/api/v2/torrents/info":
				json.NewEncoder(w).Encode([]map[string]any{{"hash": strings.ToLower(f.source), "state": state, "progress": 0.5}})
			}
		}))
	}
	srv := client("downloading")
	s := a.Store.Settings()
	s.Client.Kind, s.Client.URL = "qbittorrent", srv.URL
	a.Store.SaveSettings(s)
	a.crossSeedJob(ctx, job)
	if r := last(); r.Reason != crossseed.Incomplete {
		t.Errorf("source incomplete: %+v", r)
	}
	srv.Close()
	a.crossSeedJob(ctx, job)
	if r := last(); r.Reason != crossseed.Unreachable || r.Detail == "" {
		t.Errorf("client stopped: %+v", r)
	}
	if n, _ := feed.counts(); n != 0 {
		t.Errorf("%d searches", n)
	}
}

// A tracker that fails is not recorded as searched: it is asked again once
// its pause is over, without waiting for 30 days and without a tight loop,
// and the report of the source is completed.
func TestCrossSeedRetry(t *testing.T) {
	f := newCSFixture(t, nil, &store.CrossSeedSettings{Enabled: true})
	a := f.a
	down, asked := true, 0
	good := newTorznab(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			http.NotFound(w, r)
			return
		}
		asked++
		if down {
			http.Error(w, "maintenance", http.StatusBadGateway)
			return
		}
		w.Write([]byte(`<?xml version="1.0"?><rss><channel></channel></rss>`))
	}))
	defer site.Close()
	setIndexers(a, torznabConfig("bad", "Bad", site.URL), torznabConfig("good", "Good", good.srv.URL))
	now := time.Now()
	a.Indexer.Status.Now = func() time.Time { return now }
	a.crossSeedJob(context.Background(), csJob{ref: MovieRef(27205), source: f.source, origin: "Origin"})
	st, reports := a.crossState(), a.crossReports()
	if st.Searched(f.source, "bad", now) || !st.Searched(f.source, "good", now) {
		t.Fatal("the tracker that failed is recorded as searched")
	}
	rt := reports.Retries()
	if len(rt) != 1 || rt[0].IndexerID != "bad" || rt[0].At.Before(now.Add(50*time.Minute)) || rt[0].At.After(now.Add(24*time.Hour)) {
		t.Fatalf("retries %+v", rt)
	}
	if r := a.CrossSeedActivity().Reports[0]; r.Trackers[0].NextTry.IsZero() {
		t.Errorf("no next attempt in %+v", r.Trackers[0])
	}
	round := func() { // a round of the loop, whose turn has come
		a.cs.mu.Lock()
		a.cs.retryAt = time.Time{}
		a.cs.mu.Unlock()
		a.retryCrossSeeds()
		waitUntil(t, "queue empty", func() bool { a.cs.mu.Lock(); defer a.cs.mu.Unlock(); return !a.cs.running })
	}
	due := func() { // its time has come
		r := reports.Retries()[0]
		reports.Forget(r.Source, r.IndexerID)
		r.At, r.Failures = time.Time{}, r.Failures-1
		for range r.Failures {
			reports.Retry(r, now.Add(-240*time.Hour), time.Time{})
		}
		reports.Retry(r, now.Add(-240*time.Hour), time.Time{})
	}
	n := asked
	for range 5 {
		round()
	}
	if asked != n {
		t.Fatalf("asked %d times before its time", asked-n)
	}
	due()
	round()
	if asked != n {
		t.Fatal("asked while the site is paused")
	}
	now = now.Add(2 * time.Minute) // the pause of the site is over, not the failure
	round()
	if asked == n {
		t.Fatal("not asked again")
	}
	if rt = reports.Retries(); len(rt) != 1 || rt[0].Failures != 2 || rt[0].At.Before(time.Now().Add(2*time.Hour)) {
		t.Fatalf("second failure: %+v", rt)
	}
	down = false
	due()
	now = now.Add(time.Hour)
	round()
	if !st.Searched(f.source, "bad", time.Now()) || len(reports.Retries()) != 0 {
		t.Fatal("not searched once the site is back")
	}
	list := a.CrossSeedActivity().Reports
	if len(list) != 1 || len(list[0].Trackers) != 2 || list[0].Trackers[0].Outcome != crossseed.NoResult || list[0].Kind != crossseed.KindImport {
		t.Fatalf("report not completed: %+v", list)
	}
	if n, _ := good.counts(); n != 1 {
		t.Errorf("the other tracker asked %d times", n)
	}
}

// The catch-up does not spend its quota on a tracker that keeps failing,
// on torrents that left the client, nor while the client does not answer.
func TestCrossSeedCatchUp(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer site.Close()
	f := newCSFixture(t, []indexer.Config{torznabConfig("bad", "Bad", site.URL)},
		&store.CrossSeedSettings{Enabled: true, Indexers: []string{"bad"}, Backfill: true})
	a := f.a
	_ = a.Store.PutMovie(model.Movie{TmdbID: 2, Title: "Gone", File: &model.MovieFile{Path: "/x/Gone.mkv", TorrentHash: strings.Repeat("CD", 20), Imported: time.Now()}})
	_ = a.Store.PutMovie(model.Movie{TmdbID: 3, Title: "By hand", File: &model.MovieFile{Path: "/x/Hand.mkv"}})

	quota := func() int {
		var saved struct{ BackfillCount int }
		raw, _ := os.ReadFile(filepath.Join(a.Store.Dir(), crossseed.FileName))
		_ = json.Unmarshal(raw, &saved)
		return saved.BackfillCount
	}
	for range 4 {
		a.cs.mu.Lock()
		a.cs.backAt = time.Time{}
		a.cs.mu.Unlock()
		a.backfillCrossSeeds()
		waitUntil(t, "queue empty", func() bool { a.cs.mu.Lock(); defer a.cs.mu.Unlock(); return !a.cs.running })
	}
	if q := quota(); q != 1 {
		t.Errorf("%d of the quota of the day spent", q)
	}
	r := a.CrossSeedActivity().Reports
	if len(r) != 1 || r[0].Kind != crossseed.KindCatchUp || r[0].Movie != 27205 {
		t.Errorf("reports %+v", r)
	}
	scope, err := a.CrossSeedScope(context.Background())
	if err != nil || scope != (CrossSeedScope{Movies: 1, OtherMovies: 2}) {
		t.Errorf("scope %+v %v", scope, err)
	}
}

// The option off: no file of reports, no search made again.
func TestCrossSeedReportsOff(t *testing.T) {
	f := newCSFixture(t, nil, nil)
	a := f.a
	a.crossSeedJob(context.Background(), csJob{ref: MovieRef(27205), source: f.source})
	a.retryCrossSeeds()
	if len(a.CrossSeedActivity().Reports) != 0 {
		t.Error("a report")
	}
	for _, name := range []string{crossseed.FileName, crossseed.ReportsFile} {
		if _, err := os.Stat(filepath.Join(a.Store.Dir(), name)); err == nil {
			t.Error(name + " written")
		}
	}
}
