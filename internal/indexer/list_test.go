package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/indexer/native"
)

// sites are the definitions of the fake server of definitions. Each of them
// lets in those who have what it asks.
var sites = map[string]string{
	"open":    "type: public\nsettings: []",
	"account": "type: private\nsettings:\n  - {name: username, type: text, label: Username}\n  - {name: password, type: password, label: Password}\nlogin:\n  path: login\n  method: post\n  inputs: {username: \"{{ .Config.username }}\", password: \"{{ .Config.password }}\"}\n  test: {path: home, selector: a.member}",
	"key":     "type: private\nsettings:\n  - {name: apikey, type: text, label: API key}",
	"cookie":  "type: private\nsettings:\n  - {name: cookie, type: text, label: Cookie}\nlogin:\n  method: cookie\n  inputs: {cookie: \"{{ .Config.cookie }}\"}\n  test: {path: home, selector: a.member}",
}

const siteSearch = `
search:
  paths: [{path: search}]
  inputs: {q: "{{ .Keywords }}", key: "{{ .Config.apikey }}"}
  rows: {selector: tr}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    seeders: {text: 5}
caps:
  categorymappings: [{id: 1, cat: Movies/HD, desc: Films}]
  modes: {search: [q], movie-search: [q]}
`

// fakeSites serves the definitions and the sites. offline makes the server of
// definitions unreachable.
type fakeSites struct {
	*httptest.Server
	offline bool
}

func newFakeSites(t *testing.T) *fakeSites {
	f := &fakeSites{}
	f.Server = httptest.NewServer(f)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeSites) definition(id string) string {
	return fmt.Sprintf("id: %s\nname: The %s site\nlanguage: en-US\nencoding: UTF-8\nlinks: [%s/%s/]\n%s%s", id, id, f.URL, id, sites[id], siteSearch)
}

func (f *fakeSites) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	site, page, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	const film = "The.Matrix.1999.1080p.BluRay.x264-"
	q := r.URL.Query()
	cookie, _ := r.Cookie("session")
	member := cookie != nil && cookie.Value == "secret-"+site
	switch {
	case site == "definitions" && page == "":
		var list []Meta
		for id := range sites {
			list = append(list, Meta{ID: id, Name: id})
		}
		_ = json.NewEncoder(w).Encode(list)
	case site == "definitions" && sites[page] != "":
		fmt.Fprint(w, f.definition(page))
	case site == "torznab":
		if q.Get("apikey") != "secret-torznab" {
			http.Error(w, "wrong key", http.StatusForbidden)
		} else if q.Get("t") != "caps" {
			fmt.Fprintf(w, `<rss><channel><item><title>%s%s</title><link>%s/x.torrent</link><size>9000000000</size></item></channel></rss>`, film, site, f.URL)
		}
	case site == "native":
		if q.Get("passkey") != "secret-native" {
			http.Error(w, "wrong key", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"error":{"code":0},"torrents":[{"id":1,"category":4,"seeders":5,"name":"%s%s","size":9000000000,"added":1734000000,"download_link":"%s/x.torrent"}]}`, film, site, f.URL)
	case page == "login" && r.FormValue("username") == "member" && r.FormValue("password") == "secret-password":
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "secret-" + site, Path: "/"})
	case page == "home" && member:
		fmt.Fprint(w, `<a class="member">member</a>`)
	case page == "search" && (site == "open" || member || q.Get("key") == "secret-key" && site == "key"):
		fmt.Fprintf(w, `<table><tr><td><a href="%s/x.torrent">%s%s</a></td></tr></table>`, f.URL, film, site)
	default:
		fmt.Fprint(w, "<p>members only</p>")
	}
}

// manager is that of an installation with nothing configured yet.
func (f *fakeSites) manager(t *testing.T) *Manager {
	r := NewRepository(t.TempDir())
	r.client = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if f.offline {
			return nil, fmt.Errorf("offline")
		}
		id := strings.Trim(strings.TrimPrefix(req.URL.String(), r.baseURL()), "/")
		return http.Get(f.URL + "/definitions/" + id)
	})}
	return NewManager(r)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// found are the indexers that find the film, once those disabled are enabled.
func found(t *testing.T, m *Manager, cfgs []Config) []string {
	t.Helper()
	cfgs = slices.Clone(cfgs)
	for i := range cfgs {
		cfgs[i].Enabled = true
	}
	rels, results := m.SearchMovie(context.Background(), cfgs, MovieQuery{Title: "The Matrix", Year: 1999}, nil)
	var names []string
	for _, r := range results {
		if r.Error != "" {
			t.Errorf("%s: %s", r.Name, r.Error)
		}
	}
	for _, r := range rels {
		names = append(names, r.Indexer)
	}
	slices.Sort(names)
	return names
}

// every is an indexer of each kind, as the interface saves them.
func (f *fakeSites) every() []Config {
	return []Config{
		{ID: "a", Kind: "cardigann", DefinitionID: "open", Name: "Open", Enabled: true, Priority: 25},
		{ID: "b", DefinitionID: "account", Name: "Account", Priority: 10, BaseURL: f.URL + "/account/", NoProxy: true,
			Settings: map[string]string{"username": "member", "password": "secret-password"}},
		{ID: "c", Kind: "cardigann", DefinitionID: "key", Name: "Key", Enabled: true, Priority: 1, Settings: map[string]string{"apikey": "secret-key"}},
		{ID: "d", Kind: "cardigann", DefinitionID: "cookie", Name: "Cookie", Enabled: true, Priority: 50, Settings: map[string]string{"cookie": "session=secret-cookie"}},
		{ID: "e", Kind: "torznab", Name: "Feed", Enabled: true, Priority: 25, BaseURL: f.URL + "/torznab/", APIKey: "secret-torznab", Private: true},
		{ID: "f", Kind: "native", DefinitionID: "xthor", Name: "Built-in", Enabled: true, Priority: 25, BaseURL: f.URL + "/native/", Settings: map[string]string{"passkey": "secret-native"}},
	}
}

// file is the content of the file that holds indexers.
func file(t *testing.T, m *Manager, cfgs []Config) []byte {
	t.Helper()
	data, err := json.MarshalIndent(m.Export(context.Background(), cfgs, "Cinearr test", time.Now()), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// merge imports a file among the indexers there are.
func merge(t *testing.T, m *Manager, data []byte, have []Config, replace bool) ([]ListItem, []Config) {
	t.Helper()
	l, err := ReadList(data)
	if err != nil {
		t.Fatal(err)
	}
	items, err := m.CheckList(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	CompareList(items, have)
	return items, MergeList(items, have, replace)
}

// The indexers of a file work on an installation that had none, whatever they
// ask to their members.
func TestListElsewhere(t *testing.T) {
	def := native.Get("xthor")
	saved := def.RateLimit
	def.RateLimit = 0
	t.Cleanup(func() { def.RateLimit = saved })

	f := newFakeSites(t)
	here, there := f.manager(t), f.manager(t)
	cfgs := f.every()
	names := []string{"Account", "Built-in", "Cookie", "Feed", "Key", "Open"}
	if got := found(t, here, cfgs); !slices.Equal(got, names) {
		t.Fatalf("before the export: %v", got)
	}
	data := file(t, here, cfgs)
	items, got := merge(t, there, data, nil, true)
	if len(items) != len(cfgs) || slices.ContainsFunc(items, func(it ListItem) bool { return it.State != ListAdded }) {
		t.Fatalf("%+v", items)
	}
	if got := found(t, there, got); !slices.Equal(got, names) {
		t.Fatalf("after the import: %v", got)
	}

	// nothing is lost on the way, not even what the file says of a site by itself
	ids := map[string]bool{}
	for i, c := range got {
		want := cfgs[i]
		want.ID, want.Kind = c.ID, c.Kind
		if len(want.Settings) == 0 {
			want.Settings, c.Settings = nil, nil
		}
		if ids[c.ID] = true; c.ID == "" || !reflect.DeepEqual(c, want) {
			t.Errorf("%+v\ninstead of %+v", c, want)
		}
	}
	if len(ids) != len(cfgs) {
		t.Errorf("ids: %v", ids)
	}
	var l List
	if err := json.Unmarshal(data, &l); err != nil {
		t.Fatal(err)
	}
	for i, private := range []bool{false, true, true, true, true, true} {
		if l.Indexers[i].Private != private {
			t.Errorf("%s: private = %v", l.Indexers[i].Name, !private)
		}
	}
}

// The example of the documentation is a file that Cinearr reads, and that it
// would write.
func TestListExample(t *testing.T) {
	data, err := os.ReadFile("testdata/indexer-list.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../../docs/indexer-list.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ReplaceAll(string(doc), "\r\n", "\n"), "```json\n"+strings.ReplaceAll(string(data), "\r\n", "\n")+"```\n") {
		t.Error("docs/indexer-list.md does not show testdata/indexer-list.json")
	}
	l, err := ReadList(data)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := json.MarshalIndent(l, "", "  ")
	if strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")) != string(again) {
		t.Errorf("written again:\n%s", again)
	}
	m := newFakeSites(t).manager(t)
	m.Repo.list, m.Repo.listAt = []Meta{{ID: "example"}, {ID: "example-tracker"}}, time.Now()
	items, err := m.CheckList(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.State != ListNew {
			t.Errorf("%+v", it)
		}
	}
}

// What a file does not say, and what this version does not know.
func TestListTolerant(t *testing.T) {
	m := newFakeSites(t).manager(t)
	read := func(entries string) ([]ListItem, []Config) {
		return merge(t, m, []byte("\ufeff"+`{"format":"indexer-list","version":1,"later":[1],"indexers":[`+entries+`]}`), nil, true)
	}
	items, got := read(`{"kind":"cardigann","definitionId":"open","colour":"red"}`)
	if len(got) != 1 || !got[0].Enabled || got[0].Priority != 25 || got[0].Name != "open" || got[0].BaseURL != "" || items[0].State != ListAdded {
		t.Errorf("%+v %+v", items, got)
	}
	items, got = read(`{"kind":"newznab","name":"A"}, {"name":"B"}, {"kind":"cardigann","definitionId":"none","name":"C"}, {"kind":"native","definitionId":"none","name":"D"},
		{"kind":"cardigann","name":"E"}, {"kind":"torznab","name":"F"}, {"kind":"torznab","name":"G","baseUrl":"ftp://site.org/"}, {"kind":"cardigann","definitionId":"open","name":"H","baseUrl":"site.org"},
		{"kind":"cardigann","definitionId":"xthor","name":"I"}, {"kind":"torznab","name":"J","baseUrl":"javascript:alert(1)"},
		{"kind":"cardigann","definitionId":"open","name":"Z","baseUrl":" https://site.org/a ","priority":80}`)
	for _, it := range items[:len(items)-1] {
		if it.State != ListIgnored || it.Reason == "" {
			t.Errorf("%+v", it)
		}
	}
	if len(got) != 1 || got[0].Name != "Z" || got[0].BaseURL != "https://site.org/a/" || got[0].Priority != 50 {
		t.Errorf("%+v", got)
	}
}

// Without the list of the sites, nothing says which ones are known: the
// import waits for it, unless the file needs none.
func TestListOffline(t *testing.T) {
	f := newFakeSites(t)
	f.offline = true
	m := f.manager(t)
	cfgs := f.every()
	l, err := ReadList(file(t, m, cfgs))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CheckList(context.Background(), l); err == nil {
		t.Error("no error")
	}
	if _, got := merge(t, m, file(t, m, cfgs[4:]), nil, true); len(got) != 2 {
		t.Errorf("%+v", got)
	}
}

// A file imported among indexers there already.
func TestListMerge(t *testing.T) {
	f := newFakeSites(t)
	m := f.manager(t)
	account := func(id, name, user string) Config {
		return Config{ID: id, Kind: "cardigann", DefinitionID: "account", Name: name, Enabled: true, Priority: 25, Settings: map[string]string{"username": user}}
	}
	feed := func(id, name, address string) Config {
		return Config{ID: id, Kind: "torznab", Name: name, Enabled: true, Priority: 25, BaseURL: address}
	}
	have := []Config{
		{ID: "1", DefinitionID: "open", Name: "Mine", Enabled: true, Priority: 5}, // saved by the first versions, without a kind
		account("2", "Account", "old"),
		feed("3", "Feed", "http://NAS.local:9696/1/api"),
		{ID: "4", Kind: "cardigann", DefinitionID: "key", Name: "Only here", Enabled: true, Priority: 25},
	}
	data := file(t, m, []Config{
		{Kind: "cardigann", DefinitionID: "open", Name: "Open", Priority: 25},
		account("", "Second account", "second"), account("", "Account", "new"),
		feed("", "The same feed", "http://nas.local:9696/1/"), feed("", "Feed", "http://nas.local:9696/2/"),
	})
	states := func(items []ListItem) (out []string) {
		for _, it := range items {
			out = append(out, it.State)
		}
		return out
	}
	describe := func(cfgs []Config) string {
		var b strings.Builder
		for i, c := range cfgs {
			if i >= len(have) { // the id of the new ones is drawn
				c.ID = "new"
			}
			fmt.Fprintf(&b, "%s:%s:%v:%s ", c.ID, c.Name, c.Enabled, c.Settings["username"])
		}
		return strings.TrimSpace(b.String())
	}

	items, got := merge(t, m, data, have, true)
	if s := states(items); !slices.Equal(s, []string{ListReplaced, ListAdded, ListReplaced, ListReplaced, ListAdded}) {
		t.Errorf("replaced: %v", s)
	}
	if s := describe(got); s != "1:Open:false: 2:Account:true:new 3:The same feed:true: 4:Only here:true: new:Second account:true:second new:Feed:true:" {
		t.Errorf("replaced: %s", s)
	}
	items, got = merge(t, m, data, have, false)
	if s := states(items); !slices.Equal(s, []string{ListIgnored, ListAdded, ListIgnored, ListIgnored, ListAdded}) {
		t.Errorf("kept: %v", s)
	}
	if s := describe(got); s != "1:Mine:true: 2:Account:true:old 3:Feed:true: 4:Only here:true: new:Second account:true:second new:Feed:true:" {
		t.Errorf("kept: %s", s)
	}

	// two accounts on the same site come back to their own place, whatever their order
	two := []Config{account("x", "A", "a"), account("y", "B", "b")}
	if _, got := merge(t, m, file(t, m, []Config{account("", "B", "b2"), account("", "A", "a2")}), two, true); got[0].Settings["username"] != "a2" || got[1].Settings["username"] != "b2" || len(got) != 2 {
		t.Errorf("%+v", got)
	}
	// and in their order when their names have changed
	if _, got := merge(t, m, file(t, m, []Config{account("", "C", "c"), account("", "D", "d")}), two, true); got[0].Settings["username"] != "c" || got[0].ID != "x" || got[1].ID != "y" || len(got) != 2 {
		t.Errorf("%+v", got)
	}
}

// A file that is not a list, that is damaged or too recent is refused as a
// whole, without quoting it.
func TestListRefused(t *testing.T) {
	good, err := os.ReadFile("testdata/indexer-list.json")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "1234567890"
	for name, x := range map[string]struct{ data, reason string }{
		"empty":           {"", "not a list"},
		"text":            {"password " + secret, "not a list"},
		"array":           {`["` + secret + `"]`, "not a list"},
		"another program": {`{"format":"` + secret + `","version":1,"indexers":[]}`, "not a list"},
		"no format":       {`{"version":1,"indexers":[{"kind":"cardigann","definitionId":"open"}]}`, "not a list"},
		"cut":             {string(good[:len(good)/2]), "damaged"},
		"no version":      {`{"format":"indexer-list","indexers":[{"kind":"cardigann","definitionId":"open"}]}`, "damaged"},
		"wrong version":   {`{"format":"indexer-list","version":"` + secret + `","indexers":[]}`, "damaged"},
		"wrong list":      {`{"format":"indexer-list","version":1,"indexers":` + secret + `}`, "damaged"},
		"wrong key":       {`{"format":"indexer-list","version":1,"indexers":[{"kind":"torznab","apiKey":` + secret + `}]}`, "damaged"},
		"wrong setting":   {`{"format":"indexer-list","version":1,"indexers":[{"kind":"cardigann","settings":{"password":` + secret + `}}]}`, "damaged"},
		"newer":           {`{"format":"indexer-list","version":2,"indexers":{"password":"` + secret + `"}}`, "version 2"},
		"no indexer":      {`{"format":"indexer-list","version":1,"indexers":[]}`, "no indexer"},
		"too large":       {`{"format":"indexer-list","version":1,"later":"` + strings.Repeat("x", MaxList) + `"}`, "too large"},
	} {
		_, err := ReadList([]byte(x.data))
		if err == nil || !strings.Contains(err.Error(), x.reason) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzReadList(f *testing.F) {
	good, err := os.ReadFile("testdata/indexer-list.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	f.Add([]byte(`{"format":"indexer-list","version":1,"indexers":[null,{}]}`))
	m := NewManager(&Repository{dir: f.TempDir(), list: []Meta{{ID: "example"}}, listAt: time.Now()})
	f.Fuzz(func(t *testing.T, data []byte) {
		l, err := ReadList(data)
		if err != nil {
			return
		}
		items, err := m.CheckList(context.Background(), l)
		if err != nil {
			t.Fatal(err)
		}
		have := []Config{{ID: "1", Kind: "cardigann", DefinitionID: "example"}}
		CompareList(items, have)
		if got := MergeList(items, have, true); len(got) < 1 || got[0].ID != "1" {
			t.Fatalf("%+v", got)
		}
	})
}
