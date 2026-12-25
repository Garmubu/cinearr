package indexer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"

	"cinearr/internal/diag"
	"cinearr/internal/indexer/native"
)

// A built-in indexer is searched like the other kinds: by the ids it
// knows, then by title; it is a private tracker by its definition.
func TestNativeIndexer(t *testing.T) {
	def := native.Get("xthor")
	saved := def.RateLimit
	def.RateLimit = 0
	t.Cleanup(func() { def.RateLimit = saved })

	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Write([]byte(`{"error":{"code":0},"torrents":[{"id":1,"category":4,"seeders":5,"leechers":1,"name":"Amelie.2001.MULTI.1080p.BluRay.x264-NOTAG","size":1000,"added":1734000000,"download_link":"http://x/1.torrent","tmdb_id":194}]}`))
	}))
	t.Cleanup(srv.Close)

	cfg := Config{ID: "xthor-1", Kind: "native", DefinitionID: "xthor", Name: "Xthor", Enabled: true, Priority: 10,
		BaseURL: srv.URL + "/", Settings: map[string]string{"passkey": "good"}}
	m := NewManager(nil)
	if !m.IsPrivate(context.Background(), cfg) {
		t.Fatal("Xthor is a private tracker")
	}
	rels, results := m.SearchMovie(context.Background(), []Config{cfg},
		MovieQuery{Title: "Le Fabuleux Destin d'Amélie Poulain", OriginalTitle: "Le Fabuleux Destin d'Amélie Poulain", Year: 2001, ImdbID: "tt0211915", TmdbID: 194}, nil)
	if len(results) != 1 || results[0].Error != "" || !results[0].Private {
		t.Fatalf("%+v", results)
	}
	if len(rels) != 1 || !rels[0].Private || rels[0].IndexerPriority != 10 || rels[0].IndexerID != "xthor-1" {
		t.Fatalf("%+v", rels)
	}
	// Xthor searches by TMDB id (not IMDb), then by title
	if len(queries) < 2 || !strings.HasPrefix(queries[0], "passkey=good&tmdbid=194&") || !strings.Contains(queries[1], "search=Le+Fabuleux+Destin+d") {
		t.Fatalf("%v", queries)
	}
	if slices.ContainsFunc(queries, func(q string) bool { return strings.Contains(q, "tt0211915") }) {
		t.Fatalf("searched by IMDb id: %v", queries)
	}

	queries = nil
	if _, results := m.SearchTV(context.Background(), []Config{cfg}, TVQuery{Title: "Twin Peaks", ImdbID: "tt0098936", TvdbID: 70533, Season: 2, Episode: 5}, nil); results[0].Error != "" {
		t.Fatal(results[0].Error)
	}
	if len(queries) != 1 || !strings.Contains(queries[0], "search=Twin+Peaks+S02E05") {
		t.Fatalf("%v", queries)
	}

	if _, err := m.Get(context.Background(), Config{ID: "x", Kind: "native", DefinitionID: "none"}); err == nil {
		t.Fatal("no error for an unknown built-in indexer")
	}
}

// Neither the password nor the session of RuTracker goes into the detailed
// log or an error, whether the login is accepted or not.
func TestRuTrackerSecrets(t *testing.T) {
	const password, session = "S3cr3tWord", "0-1-S3ss10nValue"
	def := native.Get("rutracker")
	saved, transport := def.RateLimit, http.DefaultTransport
	def.RateLimit = 0
	dir := t.TempDir()
	_, closeLog := diag.Setup(dir, true)
	t.Cleanup(func() {
		diag.SetDebug(false)
		def.RateLimit, http.DefaultTransport = saved, transport
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		closeLog()
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const member = `<a id="logged-in-username">jean</a>`
		cookie, _ := r.Cookie("bb_session")
		switch {
		case r.Method == http.MethodPost && r.FormValue("login_password") == password:
			http.SetCookie(w, &http.Cookie{Name: "bb_session", Value: session, Path: "/forum/"})
			fmt.Fprint(w, member)
		case r.Method == http.MethodPost:
			fmt.Fprint(w, `<h4 class="warnColor1 tCenter mrg_16">wrong password</h4>`)
		case cookie != nil && cookie.Value == session && !strings.Contains(r.URL.RawQuery, "Broken"):
			fmt.Fprint(w, member)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)

	m := NewManager(nil)
	search := func(pass, title string) string {
		_, results := m.SearchMovie(context.Background(), []Config{{ID: "ru", Kind: "native", DefinitionID: "rutracker", Name: "RuTracker", Enabled: true,
			BaseURL: srv.URL + "/", Settings: map[string]string{"username": "jean", "password": pass}}}, MovieQuery{Title: title, Year: 2019}, nil)
		return results[0].Error
	}
	errs := []string{search(password, "Film"), search(password, "Broken"), search("Wr0ngWord", "Film")}
	if errs[0] != "" || !strings.Contains(errs[1], "500") || !strings.Contains(errs[2], "wrong password") {
		t.Fatalf("%q", errs)
	}
	log, err := os.ReadFile(filepath.Join(dir, diag.LogFile))
	if err != nil || !strings.Contains(string(log), "login.php") {
		t.Fatalf("the requests are not in the detailed log: %v\n%s", err, log)
	}
	for _, secret := range []string{password, session, "Wr0ngWord"} {
		if strings.Contains(string(log)+strings.Join(errs, "\n"), secret) {
			t.Errorf("%q is in the log or the errors:\n%s\n%s", secret, log, errs)
		}
	}
}
