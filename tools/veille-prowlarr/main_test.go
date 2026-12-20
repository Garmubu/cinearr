package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIndexerName(t *testing.T) {
	for path, want := range map[string]string{
		definitions + "/Xthor/Xthor.cs":         "Xthor",
		definitions + "/Avistaz/AvistazBase.cs": "Avistaz",
		definitions + "/PrivateHD.cs":           "PrivateHD",
		definitions + "/README.md":              "",
		"src/NzbDrone.Core/Indexers/Foo.cs":     "",
	} {
		if got := indexerName(path); got != want {
			t.Errorf("indexerName(%q) = %q, want %q", path, got, want)
		}
	}
}

// fakeGitHub serves the few routes of the GitHub API the watch uses, for
// a history of Prowlarr and the issues of Cinearr.
type fakeGitHub struct {
	mu       sync.Mutex
	commits  []fakeCommit // oldest first
	dirs     map[string][]string
	issues   []map[string]any
	comments map[int][]string
	label    bool
}

type fakeCommit struct {
	sha   string
	date  time.Time
	title string
	files []string
}

func (f *fakeGitHub) index(sha string) int {
	for i, c := range f.commits {
		if strings.HasPrefix(c.sha, sha) {
			return i
		}
	}
	return -1
}

func (f *fakeGitHub) commitJSON(c fakeCommit, withFiles bool) map[string]any {
	m := map[string]any{"sha": c.sha, "html_url": "https://github.com/Prowlarr/Prowlarr/commit/" + c.sha,
		"commit": map[string]any{"message": c.title + "\n\nbody", "author": map[string]any{"name": "Dev"},
			"committer": map[string]any{"date": c.date.Format(time.RFC3339)}}}
	if withFiles {
		var files []map[string]any
		for _, p := range c.files {
			files = append(files, map[string]any{"filename": p})
		}
		m["files"] = files
	}
	return m
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.URL.Path
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case strings.HasPrefix(p, "/repos/Prowlarr/Prowlarr/compare/"):
		base, head, _ := strings.Cut(strings.TrimPrefix(p, "/repos/Prowlarr/Prowlarr/compare/"), "...")
		bi, hi := f.index(base), f.index(head)
		var commits []map[string]any
		files := map[string]bool{}
		for _, c := range f.commits[bi+1 : hi+1] {
			commits = append(commits, f.commitJSON(c, false))
			for _, x := range c.files {
				files[x] = true
			}
		}
		var fl []map[string]any
		for x := range files {
			fl = append(fl, map[string]any{"filename": x})
		}
		out(map[string]any{"total_commits": len(commits), "commits": commits, "files": fl})
	case p == "/repos/Prowlarr/Prowlarr/commits":
		q := r.URL.Query()
		since, _ := time.Parse(time.RFC3339, q.Get("since"))
		var list []map[string]any
		for i := f.index(q.Get("sha")); i >= 0; i-- {
			c := f.commits[i]
			touches := false
			for _, x := range c.files {
				touches = touches || strings.HasPrefix(x, q.Get("path")+"/")
			}
			if touches && !c.date.Before(since) {
				list = append(list, f.commitJSON(c, false))
			}
		}
		if q.Get("page") != "1" {
			list = nil
		}
		out(list)
	case strings.HasPrefix(p, "/repos/Prowlarr/Prowlarr/commits/"):
		ref := strings.TrimPrefix(p, "/repos/Prowlarr/Prowlarr/commits/")
		if ref == "develop" {
			ref = f.commits[len(f.commits)-1].sha
		}
		out(f.commitJSON(f.commits[f.index(ref)], true))
	case strings.HasPrefix(p, "/repos/Prowlarr/Prowlarr/contents/"):
		var entries []map[string]any
		for _, name := range f.dirs[r.URL.Query().Get("ref")] {
			typ := "dir"
			if strings.HasSuffix(name, ".cs") {
				typ = "file"
			}
			entries = append(entries, map[string]any{"name": name, "type": typ})
		}
		out(entries)
	case p == "/repos/me/cinearr/issues" && r.Method == "GET":
		var list []map[string]any
		for i := len(f.issues) - 1; i >= 0; i-- {
			list = append(list, f.issues[i])
		}
		out(list)
	case p == "/repos/me/cinearr/issues" && r.Method == "POST":
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		in["number"], in["state"] = len(f.issues)+1, "open"
		f.issues = append(f.issues, in)
		out(in)
	case strings.HasPrefix(p, "/repos/me/cinearr/issues/") && strings.HasSuffix(p, "/comments"):
		var n int
		fmt.Sscanf(p, "/repos/me/cinearr/issues/%d/comments", &n)
		if r.Method == "POST" {
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.comments[n] = append(f.comments[n], in["body"])
			out(in)
			return
		}
		var list []map[string]string
		if r.URL.Query().Get("page") == "1" {
			for _, b := range f.comments[n] {
				list = append(list, map[string]string{"body": b})
			}
		}
		out(list)
	case p == "/repos/me/cinearr/labels/"+label:
		if !f.label {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		out(map[string]string{"name": label})
	case p == "/repos/me/cinearr/labels":
		f.label = true
		out(map[string]string{"name": label})
	default:
		http.Error(w, "unexpected "+r.Method+" "+p, http.StatusTeapot)
	}
}

func setup(t *testing.T, portedFrom string) (*fakeGitHub, config) {
	t.Helper()
	day := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	d := func(n int) time.Time { return day.AddDate(0, 0, n) }
	f := &fakeGitHub{comments: map[int][]string{}, dirs: map[string][]string{}}
	f.commits = []fakeCommit{
		{sha: reference, date: d(-60), title: "reference", files: []string{definitions + "/Xthor/Xthor.cs"}},
		{sha: "a1" + strings.Repeat("0", 38), date: d(-30), title: "Older HDBits fix", files: []string{definitions + "/HDBits/HDBits.cs"}},
		{sha: "b2" + strings.Repeat("0", 38), date: d(1), title: "Fix Xthor freeleech", files: []string{definitions + "/Xthor/XthorParser.cs"}},
		{sha: "c3" + strings.Repeat("0", 38), date: d(2), title: "Newznab paging", files: []string{definitions + "/Newznab/Newznab.cs"}},
		{sha: "d4" + strings.Repeat("0", 38), date: d(3), title: "Cardigann: new filter", files: []string{definitions + "/Cardigann/CardigannParser.cs"}},
		{sha: "e5" + strings.Repeat("0", 38), date: d(4), title: "HDBits: new category by @someone", files: []string{definitions + "/HDBits/HDBitsParser.cs", "src/NzbDrone.Core/Localization/Core/fr.json"}},
		{sha: "f6" + strings.Repeat("0", 38), date: d(5), title: "Add NewSite, PrivateHD tweak", files: []string{definitions + "/NewSite.cs", definitions + "/PrivateHD.cs"}},
	}
	f.dirs[reference] = []string{"Xthor", "Avistaz", "PrivateHD.cs", "HDBits", "Newznab", "Cardigann", "OldSite.cs"}
	f.dirs[f.commits[len(f.commits)-1].sha] = []string{"Xthor", "Avistaz", "PrivateHD.cs", "HDBits", "Newznab", "Cardigann", "NewSite.cs"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	file := filepath.Join(t.TempDir(), "UPSTREAM.json")
	up := fmt.Sprintf(`{"xthor": {"paths": [%q], "ported_from": %q},
		"avistaz": {"paths": [%q, %q], "ported_from": %q}}`,
		definitions+"/Xthor", portedFrom, definitions+"/Avistaz", definitions+"/PrivateHD.cs", reference)
	if err := os.WriteFile(file, []byte(up), 0o644); err != nil {
		t.Fatal(err)
	}
	return f, config{api: srv.URL, repo: "me/cinearr", upstream: "Prowlarr/Prowlarr", branch: "develop", portedFile: file, now: d(7)}
}

// The first run creates the issue, with every section and the marker; a
// second run with nothing new at Prowlarr publishes nothing.
func TestFirstRunThenNothingNew(t *testing.T) {
	f, c := setup(t, reference)
	body, err := run(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.issues) != 1 || !f.label {
		t.Fatalf("%d issues, label %v", len(f.issues), f.label)
	}
	for _, want := range []string{
		"Prowlarr — indexeurs codés en dur modifiés (semaine du 2026-12-21)",
		"| xthor | [b200000](https://github.com/Prowlarr/Prowlarr/commit/b2" + strings.Repeat("0", 38) + ") Fix Xthor freeleech (Dev) |",
		"| avistaz | [f600000]",
		"| HDBits | [a100000]",
		"<br>[e500000]",
		"by @\u200bsomeone",
		"| NewSite | [f600000]",
		"\\+ NewSite · − OldSite",
		"**Moteur Cardigann modifié :** oui ([d400000]",
		"| 1 | HDBits | 2 |",
		"| 2 | NewSite | 1 |",
		"<!-- prowlarr-sha: f6" + strings.Repeat("0", 38) + " -->",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("report without %q:\n%s", want, body)
		}
	}
	for _, never := range []string{"Newznab", "fr.json", "Localization"} {
		if strings.Contains(body, never) {
			t.Errorf("report mentions %q", never)
		}
	}

	out, err := run(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.issues) != 1 || len(f.comments[1]) != 0 || !strings.Contains(out, "Rien n'est publié") {
		t.Errorf("second run published: %d issues, %d comments\n%s", len(f.issues), len(f.comments[1]), out)
	}
}

// An indexer ported after a change of Prowlarr is not to be updated for it.
func TestPortedAfterTheChange(t *testing.T) {
	_, c := setup(t, "b2"+strings.Repeat("0", 38))
	c.dryRun = true
	body, err := run(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "| xthor |") {
		t.Errorf("xthor listed although ported after its change:\n%s", body)
	}
	if !strings.Contains(body, "| avistaz |") {
		t.Errorf("avistaz missing:\n%s", body)
	}
}

// The week after, a new change is a comment on the open issue, read from
// the marker of the last report.
func TestCommentOnTheOpenIssue(t *testing.T) {
	f, c := setup(t, reference)
	if _, err := run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.commits = append(f.commits, fakeCommit{sha: "g7" + strings.Repeat("0", 38), date: c.now.AddDate(0, 0, 1),
		title: "FileList: new domain", files: []string{definitions + "/FileList/FileList.cs"}})
	f.dirs["g7"+strings.Repeat("0", 38)] = f.dirs["f6"+strings.Repeat("0", 38)]
	c.now = c.now.AddDate(0, 0, 7)
	if _, err := run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.issues) != 1 || len(f.comments[1]) != 1 {
		t.Fatalf("%d issues, %d comments", len(f.issues), len(f.comments[1]))
	}
	got := f.comments[1][0]
	if !strings.Contains(got, "| FileList |") || strings.Contains(got, "Fix Xthor freeleech") || !strings.Contains(got, "Période : f600000 → g700000") {
		t.Errorf("comment:\n%s", got)
	}
}
