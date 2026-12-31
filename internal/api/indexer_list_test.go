package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"

	"cinearr/internal/diag"
	"cinearr/internal/indexer"
	"cinearr/internal/store"
)

// listItem is an indexer of a file, as the interface receives it.
type listItem struct{ Name, State, Reason string }

func sendList(t *testing.T, c *authClient, path, file string, replace bool) (int, []listItem, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"file": file, "replace": replace})
	resp, answer := c.do("POST", path, string(body), nil)
	var out struct{ Indexers []listItem }
	_ = json.Unmarshal([]byte(answer), &out)
	return resp.StatusCode, out.Indexers, answer
}

// The list goes from an installation to another, whose indexers are replaced
// or kept, and whose choices for the cross-seed stay. Its secrets are in the
// file only.
func TestIndexerList(t *testing.T) {
	logs := t.TempDir()
	_, closeLog := diag.Setup(logs, true)
	t.Cleanup(func() {
		diag.SetDebug(false)
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		closeLog()
	})
	configure := func(st *store.Store, list ...indexer.Config) {
		s := st.Settings()
		s.Indexers = list
		if err := st.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
	}
	feed := indexer.Config{ID: "feed-1", Kind: "torznab", Name: "Feed", Enabled: true, Priority: 25, BaseURL: "http://nas.local:9117/torznab/", APIKey: fakeKey, Private: true}
	xthor := indexer.Config{ID: "xthor-1", Kind: "native", DefinitionID: "xthor", Name: "Xthor", Priority: 5, Settings: map[string]string{"passkey": fakeMix, "accent": "0"}}

	srv, st := newServer(t, false)
	c := client(t, srv)
	configure(st, feed, xthor)
	resp, file := c.do("POST", "/api/indexers/export", "", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(file, fakeKey) || !strings.Contains(file, fakeMix) || strings.Contains(file, "feed-1") {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, file)
	}
	if resp, _ := c.do("GET", "/api/indexers/export", "", nil); resp.StatusCode == http.StatusOK {
		t.Error("the file is given at an address")
	}
	for _, path := range []string{"/api/indexers/export", "/api/indexers/import", "/api/indexers/import/check"} {
		if resp, _ := c.do("POST", path, "{}", map[string]string{"X-Cinearr": ""}); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site: %d", path, resp.StatusCode)
		}
	}

	// another installation, with one of them and an indexer of its own
	srv2, st2 := newServer(t, false)
	c2 := client(t, srv2)
	mine := indexer.Config{ID: "mine", Kind: "torznab", Name: "Mine", Enabled: true, Priority: 1, BaseURL: "http://nas.local:9117/torznab/api", APIKey: "old"}
	other := indexer.Config{ID: "other", Kind: "native", DefinitionID: "knaben", Name: "Knaben", Enabled: true, Priority: 25}
	configure(st2, mine, other)
	s := st2.Settings()
	s.CrossSeed = &store.CrossSeedSettings{Enabled: true, Indexers: []string{"mine", "other"}}
	if err := st2.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	before := st2.Settings()
	code, items, _ := sendList(t, c2, "/api/indexers/import/check", file, false)
	if want := []listItem{{"Feed", "present", ""}, {"Xthor", "new", ""}}; code != http.StatusOK || !reflect.DeepEqual(items, want) {
		t.Fatalf("%d %+v", code, items)
	}

	// a file that cannot be read changes nothing, and its content is not told
	for _, bad := range []string{file[:len(file)-20], `{"password":"` + fakeMix + `"}`, strings.Replace(file, `"version":1`, `"version":9`, 1), strings.Replace(file, `"`+fakeKey+`"`, "1234", 1), fakeMix, ""} {
		for _, path := range []string{"/api/indexers/import/check", "/api/indexers/import"} {
			if code, _, answer := sendList(t, c2, path, bad, true); code != http.StatusBadRequest || strings.Contains(answer, fake) || strings.Contains(answer, "1234") {
				t.Errorf("%s: %d %s", path, code, answer)
			}
		}
	}
	if resp, answer := c2.do("POST", "/api/indexers/import", fakeMix, nil); resp.StatusCode != http.StatusBadRequest || strings.Contains(answer, fake) {
		t.Errorf("%d %s", resp.StatusCode, answer)
	}
	if after := st2.Settings(); !reflect.DeepEqual(after, before) {
		t.Fatalf("changed before the import: %+v", after.Indexers)
	}

	// mine is kept
	code, items, _ = sendList(t, c2, "/api/indexers/import", file, false)
	if code != http.StatusOK || len(items) != 2 || items[0].State != "ignored" || items[0].Reason == "" || items[1].State != "added" {
		t.Fatalf("%d %+v", code, items)
	}
	got := st2.Settings().Indexers
	if len(got) != 3 || !reflect.DeepEqual(got[:2], []indexer.Config{mine, other}) || got[2].ID == "" || got[2].ID == "xthor-1" {
		t.Fatalf("%+v", got)
	}
	added := got[2]

	// then replaced, in its place
	code, items, _ = sendList(t, c2, "/api/indexers/import", file, true)
	if want := []listItem{{"Feed", "replaced", ""}, {"Xthor", "replaced", ""}}; code != http.StatusOK || !reflect.DeepEqual(items, want) {
		t.Fatalf("%d %+v", code, items)
	}
	replaced := feed
	replaced.ID = "mine"
	after := st2.Settings()
	if !reflect.DeepEqual(after.Indexers, []indexer.Config{replaced, other, added}) || !reflect.DeepEqual(after.CrossSeed, before.CrossSeed) {
		t.Fatalf("%+v %+v", after.Indexers, after.CrossSeed)
	}
	if again, err := store.Open(st2.Dir()); err != nil || !reflect.DeepEqual(again.Settings().Indexers, after.Indexers) {
		t.Errorf("not on the disk: %v", err)
	}

	// neither the log nor the diagnostic of each installation has the secrets
	log, err := os.ReadFile(filepath.Join(logs, diag.LogFile))
	if err != nil || !strings.Contains(string(log), "/api/indexers/import") {
		t.Fatalf("the requests are not in the log: %v\n%s", err, log)
	}
	if strings.Contains(string(log), fake) {
		t.Errorf("a secret is in the log:\n%s", log)
	}
	for _, base := range []string{srv.URL, srv2.URL} {
		for name, text := range export(t, base) {
			if strings.Contains(text, fake) {
				t.Errorf("%s: a secret is in the diagnostic", name)
			}
		}
	}
}

// In server mode, the list is given to the account only.
func TestIndexerListServerMode(t *testing.T) {
	srv, _ := newServer(t, true)
	c := client(t, srv)
	for _, path := range []string{"/api/indexers/export", "/api/indexers/import", "/api/indexers/import/check"} {
		if resp, body := c.do("POST", path, "{}", nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
}
