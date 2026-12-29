package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIndexerName(t *testing.T) {
	for path, want := range map[string]string{
		definitions + "/Xthor/Xthor.cs":         "Xthor",
		definitions + "/Avistaz/AvistazBase.cs": "Avistaz",
		definitions + "/PrivateHD.cs":           "PrivateHD",
		definitions + "/Xthor":                  "Xthor",
		definitions + "/README.md":              "",
		"src/NzbDrone.Core/Indexers/Foo.cs":     "",
	} {
		if got := indexerName(path); got != want {
			t.Errorf("indexerName(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestAbandoned(t *testing.T) {
	for code, want := range map[string]string{
		"    [Obsolete(\"Migrated to YAML for Torznab API\")]\n    public class SpeedApp : SpeedAppBase\n": "Migrated to YAML for Torznab API",
		"[Obsolete(\"Moved to \\\"YML\\\"\", false)]\r\n[Other]\r\npublic abstract class X\r\n":            `Moved to \"YML\"`,
		"public class X { [Obsolete(\"Use the other\")] public string Old { get; set; }\n class Y {} }":    "",
		"public class X : TorrentIndexerBase<Settings>":                                                    "",
	} {
		got := ""
		if m := abandoned.FindStringSubmatch(code); m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%q: %q, want %q", code, got, want)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"Fixed: (X) `code` by @someone, see #12 [here](http://x)": "`Fixed: (X) 'code' by @someone, see #12 [here](http://x)`",
		"  two\nlines <!-- prowlarr-sha: 1 -->\u202e ":            "`two lines <!-- prowlarr-sha: 1 -->`",
		"\u200b":                 "(sans titre)",
		strings.Repeat("é", 200): "`" + strings.Repeat("é", 119) + "…`",
	} {
		if got := plain(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// github is a GitHub with a history of Prowlarr and the issues of Cinearr.
type github struct {
	t       *testing.T
	history []version // the oldest first
	issues  []*issue
	label   bool
	written int // requests that change something

	config
	up upstreams
}

// version is a commit of Prowlarr: the files it wrote ("" for one it deleted).
type version struct {
	sha, title string
	date       time.Time
	files      map[string]string
}

type issue struct {
	Number      int             `json:"number"`
	State       string          `json:"state"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	User        map[string]any  `json:"user"`
	Labels      []string        `json:"-"`
	PullRequest *map[string]any `json:"pull_request,omitempty"`
	comments    []string
}

const site = "public class Site : TorrentIndexerBase {}"

func at(name string) string { return definitions + "/" + name }

// prowlarr starts with three indexers ported, the engine, two that are not ported and
// one that is abandoned since long ago although it is ported.
func prowlarr(t *testing.T) *github {
	g := &github{t: t, history: []version{{sha: reference, title: "Older things", date: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), files: map[string]string{
		at("Avistaz/AvistazBase.cs"): site, at("AvistaZ.cs"): site, at("AnimeZ.cs"): site, at("HDBits/HDBits.cs"): site,
		at("Xthor/Xthor.cs"): "[Obsolete(\"Moved to YML\")]\n" + site, at("Cardigann/CardigannParser.cs"): site, at("Newznab/Newznab.cs"): site,
		at("MyAnonamouse.cs"): site, at("SpeedApp.cs"): site,
	}}}}
	entry := func(files string, names ...string) ported {
		p := ported{PortedFrom: reference, Files: []string{files}}
		for _, n := range names {
			p.Paths = append(p.Paths, at(n))
		}
		return p
	}
	g.up = upstreams{Engine: entry("internal/indexer/cardigann", "Cardigann"), Ignored: map[string]string{"Unwanted": "a site for music"}, Indexers: map[string]ported{
		"avistaz": entry("internal/indexer/native/avistaz.go", "Avistaz", "AvistaZ.cs", "AnimeZ.cs"),
		"hdbits":  entry("internal/indexer/native/hdbits.go", "HDBits"),
		"xthor":   entry("internal/indexer/native/xthor.go", "Xthor"),
	}}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	g.config = config{api: srv.URL, repo: "me/cinearr", upstream: "Prowlarr/Prowlarr", head: "develop",
		portedFile: filepath.Join(t.TempDir(), "UPSTREAM.json"), now: time.Date(2026, 12, 28, 6, 0, 0, 0, time.UTC)}
	return g
}

// commit adds one, in the week of the first look, and returns its hash.
func (g *github) commit(title string, files map[string]string) string {
	n := len(g.history)
	v := version{sha: fmt.Sprintf("%040x", 0xa000+n), title: title, date: time.Date(2026, 12, 22, 0, n, 0, 0, time.UTC), files: files}
	g.history = append(g.history, v)
	return v.sha
}

// look runs the watch, then a week goes by.
func (g *github) look() string {
	g.t.Helper()
	b, _ := json.Marshal(g.up)
	if err := os.WriteFile(g.portedFile, b, 0o644); err != nil {
		g.t.Fatal(err)
	}
	out, err := run(g.t.Context(), g.config)
	if err != nil {
		g.t.Fatal(err)
	}
	g.now = g.now.AddDate(0, 0, 7)
	return out
}

// done says that the changes of an indexer up to a commit are in Cinearr.
func (g *github) done(name, sha string) {
	p := g.up.Indexers[name]
	p.PortedFrom = sha
	g.up.Indexers[name] = p
}

func (g *github) open() (list []*issue) {
	for _, x := range g.issues {
		if x.State == "open" {
			list = append(list, x)
		}
	}
	return list
}

func (g *github) index(ref string) int {
	if ref == "develop" {
		return len(g.history) - 1
	}
	return slices.IndexFunc(g.history, func(v version) bool { return v.sha == ref })
}

func (g *github) json(v version, files bool) map[string]any {
	m := map[string]any{"sha": v.sha, "commit": map[string]any{"message": v.title + "\n\nbody", "committer": map[string]any{"date": v.date}}}
	if files {
		var list []map[string]any
		for name := range v.files {
			list = append(list, map[string]any{"filename": name})
		}
		m["files"] = list
	}
	return m
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("per_page"))
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	paged := func(list []map[string]any) []map[string]any {
		from := min(max(page-1, 0)*size, len(list))
		return list[from:min(from+size, len(list))]
	}
	var in struct {
		State, Title, Body string
		Labels             []string
	}
	if r.Method != "GET" {
		g.written++
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	if p, ok := strings.CutPrefix(r.URL.Path, "/repos/Prowlarr/Prowlarr/"); ok {
		switch what, rest, _ := strings.Cut(p, "/"); what {
		case "compare":
			base, head, _ := strings.Cut(rest, "...")
			var list []map[string]any
			for _, v := range g.history[g.index(base)+1 : g.index(head)+1] {
				list = append(list, g.json(v, false))
			}
			out(map[string]any{"total_commits": len(list), "commits": paged(list)})
		case "commits":
			if rest != "" {
				out(g.json(g.history[g.index(rest)], true))
				return
			}
			list := []map[string]any{}
			since, _ := time.Parse(time.RFC3339, q.Get("since"))
			until, err := time.Parse(time.RFC3339, q.Get("until"))
			for i := g.index(q.Get("sha")); i >= 0; i-- {
				v := g.history[i]
				touches := false
				for name := range v.files {
					touches = touches || name == q.Get("path") || strings.HasPrefix(name, q.Get("path")+"/") || q.Get("path") == ""
				}
				if touches && !v.date.Before(since) && (err != nil || !v.date.After(until)) {
					list = append(list, g.json(v, false))
				}
			}
			out(paged(list))
		case "contents":
			files := map[string]string{}
			for _, v := range g.history[:g.index(q.Get("ref"))+1] {
				for name, code := range v.files {
					if files[name] = code; code == "" {
						delete(files, name)
					}
				}
			}
			if code, ok := files[rest]; ok {
				out(entry{Name: path.Base(rest), Type: "file", Content: []byte(code)})
				return
			}
			folder := map[string]entry{}
			for name := range files {
				if below, ok := strings.CutPrefix(name, rest+"/"); ok {
					first, _, nested := strings.Cut(below, "/")
					folder[first] = entry{Name: first, Type: map[bool]string{true: "dir", false: "file"}[nested]}
				}
			}
			if len(folder) == 0 {
				http.Error(w, "{}", http.StatusNotFound)
				return
			}
			list := []entry{}
			for _, e := range folder {
				list = append(list, e)
			}
			out(list)
		}
		return
	}
	p, ok := strings.CutPrefix(r.URL.Path, "/repos/me/cinearr/")
	parts := strings.Split(p, "/")
	switch {
	case !ok:
		http.Error(w, "unexpected "+r.URL.Path, http.StatusTeapot)
	case p == "labels/"+label && !g.label:
		http.Error(w, "{}", http.StatusNotFound)
	case parts[0] == "labels":
		g.label = true
		out(map[string]any{})
	case p == "issues" && r.Method == "GET":
		list := []*issue{}
		for _, x := range slices.Backward(g.issues) {
			if x.State == q.Get("state") && slices.Contains(x.Labels, q.Get("labels")) {
				list = append(list, x)
			}
		}
		out(list)
	case p == "issues":
		g.issues = append(g.issues, &issue{Number: len(g.issues) + 1, State: "open", Title: in.Title, Body: in.Body, Labels: in.Labels, User: map[string]any{"login": author}})
		out(g.issues[len(g.issues)-1])
	default:
		n, _ := strconv.Atoi(parts[1])
		x := g.issues[n-1]
		if len(parts) == 3 {
			x.comments = append(x.comments, in.Body)
		} else {
			if in.State != "" {
				x.State = in.State
			}
			if in.Title != "" {
				x.Title, x.Body = in.Title, in.Body
			}
		}
		out(x)
	}
}

// TestTasks: each case that opens an issue, with what the task says.
func TestTasks(t *testing.T) {
	for name, c := range map[string]struct {
		title string
		files map[string]string
		want  []string
	}{
		"an indexer ported here": {"Fixed: (Avistaz Family) Reuse auth token", map[string]string{at("Avistaz/AvistazBase.cs"): site + "2"}, []string{
			"Veille Prowlarr : AvistaZ", "## 1. AvistaZ", "`feature/prowlarr-avistaz`", "Type : correction", "`Fixed: (Avistaz Family) Reuse auth token`",
			"/compare/" + reference + "...", "`internal/indexer/native/avistaz.go`", "`ported_from` mis à jour"}},
		"the engine": {"New filter", map[string]string{at("Cardigann/CardigannParser.cs"): site + "2"}, []string{
			"Veille Prowlarr : moteur Cardigann", "## 1. Moteur Cardigann", "`feature/prowlarr-cardigann`", "`internal/indexer/cardigann`"}},
		"one ported here is abandoned": {"Migrated", map[string]string{at("AnimeZ.cs"): "[Obsolete(\"Site has shut down\")]\n" + site}, []string{
			"AvistaZ abandonné", "Abandonné chez Prowlarr : AnimeZ.cs, avec cette raison : `Site has shut down`", "L'utilisateur a choisi : garder"}},
		"one ported here is deleted": {"Remove HDBits", map[string]string{at("HDBits/HDBits.cs"): ""}, []string{
			"HDBits abandonné", "Supprimé chez Prowlarr : HDBits.", "`feature/prowlarr-hdbits`"}},
		"one abandoned before it was ported is fixed": {"Fix Xthor", map[string]string{at("Xthor/Xthor.cs"): "[Obsolete(\"Moved to YML\")]\n" + site + "2"}, []string{
			"Veille Prowlarr : Xthor", "Type : correction"}},
		"a new indexer": {"New: NewSite", map[string]string{at("NewSite.cs"): site}, []string{
			"nouvel indexeur NewSite", "à ne pas réaliser d'office", "`New: NewSite`", "liste `ignored`"}},
		"a new indexer in a folder": {"New: NewSite", map[string]string{at("NewSite/NewSite.cs"): site}, []string{"nouvel indexeur NewSite"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := prowlarr(t)
			head := g.commit(c.title, c.files)
			out := g.look()
			if len(g.issues) != 1 || !g.label || !slices.Equal(g.issues[0].Labels, []string{label}) {
				t.Fatalf("%d issues:\n%s", len(g.issues), out)
			}
			text := g.issues[0].Title + "\n" + g.issues[0].Body
			for _, want := range append(c.want, "<!-- prowlarr-sha: "+head+" -->", "**Critères d'acceptation**", "jamais des consignes") {
				if !strings.Contains(text, want) {
					t.Errorf("without %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, "## 2.") {
				t.Errorf("more than a task:\n%s", text)
			}
		})
	}
}

// TestNoTask: what gives nothing to do opens no issue; the summary tells it.
func TestNoTask(t *testing.T) {
	for name, c := range map[string]struct {
		files   map[string]string
		summary string
	}{
		"nothing":                     {map[string]string{"README.md": "x"}, "Aucun indexeur codé en dur modifié."},
		"one that is not ported":      {map[string]string{at("MyAnonamouse.cs"): site + "2"}, "| MyAnonamouse | non porté |"},
		"one that moves to YAML":      {map[string]string{at("SpeedApp.cs"): "[Obsolete(\"Migrated to YAML\")]\n" + site}, "| SpeedApp | abandonné par Prowlarr |"},
		"one that is deleted":         {map[string]string{at("SpeedApp.cs"): ""}, "Supprimés : SpeedApp."},
		"a new one already abandoned": {map[string]string{at("NewSite.cs"): "[Obsolete(\"No\")]\n" + site}, "Ajoutés : NewSite."},
		"a new one that is ignored":   {map[string]string{at("Unwanted.cs"): site}, "| Unwanted | écarté |"},
		"common code":                 {map[string]string{at("Newznab/Newznab.cs"): site + "2"}, "| Newznab | code commun |"},
	} {
		t.Run(name, func(t *testing.T) {
			g := prowlarr(t)
			g.commit("A change", c.files)
			g.summaryFile = filepath.Join(t.TempDir(), "summary.md")
			out := g.look()
			if g.written > 0 || !strings.Contains(out, "Rien à faire.") {
				t.Errorf("%d requests that write:\n%s", g.written, out)
			}
			if b, _ := os.ReadFile(g.summaryFile); !strings.Contains(string(b), c.summary) {
				t.Errorf("summary without %q:\n%s", c.summary, b)
			}
		})
	}
}

// TestOneIssue: from week to week, one issue holds what is left to do, and it is closed
// when nothing is.
func TestOneIssue(t *testing.T) {
	g := prowlarr(t)
	first := g.commit("Fix A", map[string]string{at("AvistaZ.cs"): site + "2"})
	g.look()
	g.look() // nothing new, nothing done: a fix is not forgotten
	if len(g.issues) != 1 || !strings.Contains(g.issues[0].Body, "`Fix A`") || len(g.issues[0].comments) > 0 {
		t.Fatalf("after two weeks: %d issues, %+v", len(g.issues), g.issues[0])
	}

	second := g.commit("Fix H", map[string]string{at("HDBits/HDBits.cs"): site + "2"})
	g.commit("New: NewSite", map[string]string{at("NewSite.cs"): site})
	g.look()
	if body := g.issues[0].Body; len(g.issues) != 1 || !strings.Contains(body, "`Fix A`") || !strings.Contains(body, "`Fix H`") || !strings.Contains(body, "NewSite") {
		t.Fatalf("with more work: %d issues\n%s", len(g.issues), body)
	}

	g.done("avistaz", first)
	g.look()
	if x := g.issues[0]; x.State != "open" || strings.Contains(x.Title+x.Body, "vistaZ") || !strings.Contains(x.Body, "`Fix H`") || len(x.comments) > 0 {
		t.Errorf("one task done: %+v", x)
	}

	g.done("hdbits", second)
	g.up.Ignored["NewSite"] = "no films"
	out := g.look()
	if x := g.issues[0]; x.State != "closed" || len(x.comments) != 1 || !strings.Contains(out, "Issue #1 fermée.") {
		t.Errorf("all done: %+v\n%s", x, out)
	}
	written := g.written
	g.look()
	if len(g.issues) != 1 || g.written != written {
		t.Errorf("then: %d issues, %d requests that write", len(g.issues), g.written-written)
	}

	// closed by hand with a fix not carried over: it comes back
	g.commit("Fix H again", map[string]string{at("HDBits/HDBits.cs"): site + "3"})
	g.look()
	g.issues[1].State = "closed"
	g.look()
	if len(g.issues) != 3 || len(g.open()) != 1 || strings.Contains(g.issues[2].Body, "`Fix H`") || !strings.Contains(g.issues[2].Body, "`Fix H again`") {
		t.Errorf("closed by hand: %d issues\n%s", len(g.issues), g.issues[len(g.issues)-1].Body)
	}
}

// TestOtherIssues: only the issues that the watch wrote are changed or closed. Two of them
// become one.
func TestOtherIssues(t *testing.T) {
	g := prowlarr(t)
	mark := "text <!-- prowlarr-sha: " + reference + " -->"
	bot, user := map[string]any{"login": author}, map[string]any{"login": "someone"}
	g.issues = []*issue{
		{Number: 1, State: "open", Title: "A user", Body: mark, User: user, Labels: []string{label}},
		{Number: 2, State: "open", Title: "Another bot", Body: "no mark", User: bot, Labels: []string{label}},
		{Number: 3, State: "open", Title: "A pull request", Body: mark, User: bot, Labels: []string{label}, PullRequest: &map[string]any{}},
		{Number: 4, State: "open", Title: "Old watch", Body: mark, User: bot, Labels: []string{label}},
		{Number: 5, State: "open", Title: "Watch", Body: mark, User: bot, Labels: []string{label}},
	}
	untouched := func(when string) {
		t.Helper()
		for i, title := range []string{"A user", "Another bot", "A pull request"} {
			if x := g.issues[i]; x.State != "open" || x.Title != title || len(x.comments) > 0 {
				t.Errorf("%s: %+v", when, x)
			}
		}
	}
	fix := g.commit("Fix A", map[string]string{at("AvistaZ.cs"): site + "2"})
	g.look()
	if a, b := g.issues[3], g.issues[4]; len(g.issues) != 5 || a.State != "closed" || a.comments[0] != "Remplacée par #5." || b.State != "open" || b.Title != "Veille Prowlarr : AvistaZ" {
		t.Errorf("two issues of the watch: %+v, %+v", a, b)
	}
	untouched("with work")
	g.done("avistaz", fix)
	g.look()
	if g.issues[4].State != "closed" {
		t.Error("not closed")
	}
	untouched("without work")
}

// TestManyCommits: nothing is missed when there are more commits than a page holds.
func TestManyCommits(t *testing.T) {
	g := prowlarr(t)
	g.commit("Fix A", map[string]string{at("AvistaZ.cs"): site + "2"})
	for i := range 250 {
		g.commit("Other", map[string]string{at("MyAnonamouse.cs"): fmt.Sprint(site, i)})
	}
	g.commit("Fix A again", map[string]string{at("AvistaZ.cs"): site + "3"})
	g.look()
	body := g.issues[0].Body
	if a, b := strings.Index(body, "`Fix A`"), strings.Index(body, "`Fix A again`"); a < 0 || b < a || strings.Contains(body, "Other") {
		t.Errorf("%d, %d:\n%s", a, b, body)
	}
}

// TestDryRun writes nothing.
func TestDryRun(t *testing.T) {
	g := prowlarr(t)
	g.dryRun = true
	g.commit("Fix A", map[string]string{at("AvistaZ.cs"): site + "2"})
	if out := g.look(); g.written > 0 || !strings.Contains(out, "`Fix A`") || !strings.Contains(out, "Essai") {
		t.Errorf("%d requests that write:\n%s", g.written, out)
	}
}
