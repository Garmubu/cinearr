// Command veille-prowlarr reports, once a week, the indexers hard-coded in
// Prowlarr (src/NzbDrone.Core/Indexers/Definitions, C#) that changed: those
// ported into Cinearr (internal/indexer/native/UPSTREAM.json), whose fixes
// are to be carried over, the others, the indexers added or removed, the
// Cardigann engine, and the most active indexers not ported yet. The YAML
// definitions (Prowlarr/Indexers) are not watched: Cinearr downloads them.
//
// It runs in .github/workflows/veille-prowlarr.yml with the GITHUB_TOKEN of
// the repository and publishes its report in an issue labelled
// veille-prowlarr: a comment on the open one, else a new issue. The commit
// of Prowlarr checked last is kept in the report (<!-- prowlarr-sha: … -->)
// and read again the next week. A week without change publishes nothing.
//
//	go run ./tools/veille-prowlarr          # publishes (GITHUB_TOKEN, GITHUB_REPOSITORY)
//	go run ./tools/veille-prowlarr -dry-run # prints the report only
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	definitions = "src/NzbDrone.Core/Indexers/Definitions"
	label       = "veille-prowlarr"
	// reference is the commit of Prowlarr the first native indexers were
	// ported from, the starting point of the first report
	reference = "51c6aab6474b4c24578b015a620e46743ea5d78b"
	// maxActive caps the commits read for the ranking of the most active
	maxActive = 200
)

// infrastructure lists the folders and files of Definitions that are not
// sites: base classes shared by several indexers, and the Usenet indexers.
var infrastructure = map[string]bool{
	"Newznab": true, "Torznab": true, "TorrentRss": true, "TorrentPotato": true, "Headphones": true,
	"Gazelle": true, "UNIT3D": true, "BinSearch": true, "NzbIndex": true,
}

// engine is the folder of the Cardigann engine, ported in internal/indexer/cardigann.
const engine = "Cardigann"

var marker = regexp.MustCompile(`<!--\s*prowlarr-sha:\s*([0-9a-f]{7,40})\s*-->`)

type config struct {
	api, token  string
	repo        string // owner/name of Cinearr
	upstream    string // owner/name of Prowlarr
	branch      string
	portedFile  string // UPSTREAM.json
	summaryFile string // GITHUB_STEP_SUMMARY
	dryRun      bool
	now         time.Time
}

func main() {
	c := config{
		api:         "https://api.github.com",
		token:       os.Getenv("GITHUB_TOKEN"),
		repo:        os.Getenv("GITHUB_REPOSITORY"),
		upstream:    "Prowlarr/Prowlarr",
		branch:      "develop",
		portedFile:  "internal/indexer/native/UPSTREAM.json",
		summaryFile: os.Getenv("GITHUB_STEP_SUMMARY"),
		now:         time.Now().UTC(),
	}
	flag.BoolVar(&c.dryRun, "dry-run", false, "print the report without publishing it")
	flag.StringVar(&c.repo, "repo", c.repo, "repository that receives the report (owner/name)")
	flag.Parse()
	if c.repo == "" && !c.dryRun {
		fmt.Fprintln(os.Stderr, "GITHUB_REPOSITORY or -repo is needed")
		os.Exit(2)
	}
	out, err := run(context.Background(), c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "veille-prowlarr:", err)
		os.Exit(1)
	}
	fmt.Println(out)
}

// ported is an entry of UPSTREAM.json: the paths of an indexer ported into
// Cinearr, and the commit of Prowlarr it was ported (or last updated) from.
type ported struct {
	Paths      []string `json:"paths"`
	PortedFrom string   `json:"ported_from"`
}

func readPorted(path string) (map[string]ported, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || len(bytes.TrimSpace(b)) == 0 {
		return map[string]ported{}, nil // nothing ported yet
	}
	if err != nil {
		return nil, err
	}
	m := map[string]ported{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// indexerName gives the indexer a path of Definitions belongs to: its first
// folder, or its file name without .cs ("" for anything else).
func indexerName(path string) string {
	rest, ok := strings.CutPrefix(path, definitions+"/")
	if !ok {
		return ""
	}
	if dir, _, nested := strings.Cut(rest, "/"); nested {
		return dir
	}
	if name, ok := strings.CutSuffix(rest, ".cs"); ok {
		return name
	}
	return ""
}

// owner gives the entry of UPSTREAM.json that holds path, if any.
func owner(entries map[string]ported, path string) string {
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range entries {
			if !yield(k) {
				return
			}
		}
	})
	for _, k := range keys {
		for _, p := range entries[k].Paths {
			if path == p || strings.HasPrefix(path, strings.TrimSuffix(p, "/")+"/") {
				return k
			}
		}
	}
	return ""
}

// change is a commit of Prowlarr that touched an indexer.
type change struct {
	sha, url, title, author string
}

func (c change) line() string {
	return fmt.Sprintf("[%s](%s) %s (%s)", c.sha[:min(7, len(c.sha))], c.url, c.title, c.author)
}

type report struct {
	base, head, compareURL string
	upstream               string
	portedChanges          map[string][]change // entry of UPSTREAM.json → commits after its ported_from
	portedFrom             map[string]string
	otherChanges           map[string][]change // indexer not ported → commits
	engineChanges          []change
	added, removed         []string
	active                 []rank
}

type rank struct {
	name    string
	commits int
}

func (r *report) movement() bool {
	return len(r.portedChanges) > 0 || len(r.otherChanges) > 0 || len(r.engineChanges) > 0 || len(r.added) > 0 || len(r.removed) > 0
}

func short(sha string) string { return sha[:min(7, len(sha))] }

func (r *report) title(now time.Time) string {
	return "Prowlarr — indexeurs codés en dur modifiés (semaine du " + now.Format("2006-01-02") + ")"
}

func (r *report) body(now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", r.title(now))
	fmt.Fprintf(&b, "Période : %s → %s · [comparaison complète](%s)\n\n", short(r.base), short(r.head), r.compareURL)

	b.WriteString("### Portés dans Cinearr — correction à reporter\n\n")
	if len(r.portedChanges) == 0 {
		b.WriteString("Aucun.\n\n")
	} else {
		b.WriteString("| Indexeur | Commits | Différences |\n|---|---|---|\n")
		for _, k := range sortedKeys(r.portedChanges) {
			diff := fmt.Sprintf("https://github.com/%s/compare/%s...%s", r.upstream, r.portedFrom[k], r.head)
			fmt.Fprintf(&b, "| %s | %s | [%s → %s](%s) |\n", k, lines(r.portedChanges[k]), short(r.portedFrom[k]), short(r.head), diff)
		}
		b.WriteString("\n")
	}

	b.WriteString("### Pas encore portés — modifiés cette semaine\n\n")
	if len(r.otherChanges) == 0 {
		b.WriteString("Aucun.\n\n")
	} else {
		b.WriteString("| Indexeur | Commits |\n|---|---|\n")
		for _, k := range sortedKeys(r.otherChanges) {
			fmt.Fprintf(&b, "| %s | %s |\n", k, lines(r.otherChanges[k]))
		}
		b.WriteString("\n")
	}

	b.WriteString("### Ajoutés / supprimés chez Prowlarr\n\n")
	fmt.Fprintf(&b, "\\+ %s · − %s\n\n", names(r.added), names(r.removed))

	if len(r.engineChanges) == 0 {
		b.WriteString("**Moteur Cardigann modifié :** non\n\n")
	} else {
		fmt.Fprintf(&b, "**Moteur Cardigann modifié :** oui (%s)\n\n", lines(r.engineChanges))
	}

	b.WriteString("### Les plus actifs non portés (12 semaines)\n\n")
	if len(r.active) == 0 {
		b.WriteString("Aucun.\n\n")
	} else {
		b.WriteString("| Rang | Indexeur | Commits |\n|---|---|---|\n")
		for i, a := range r.active {
			fmt.Fprintf(&b, "| %d | %s | %d |\n", i+1, a.name, a.commits)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "<!-- prowlarr-sha: %s -->\n", r.head)
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return keys
}

func lines(cs []change) string {
	var out []string
	for _, c := range cs {
		out = append(out, strings.ReplaceAll(c.line(), "|", "\\|"))
	}
	return strings.Join(out, "<br>")
}

func names(n []string) string {
	if len(n) == 0 {
		return "aucun"
	}
	return strings.Join(n, ", ")
}

// run reads the last report, gathers the changes since its commit and
// publishes the new report when something moved (always the first time).
func run(ctx context.Context, c config) (string, error) {
	gh := &client{api: strings.TrimSuffix(c.api, "/"), token: c.token, http: &http.Client{Timeout: 60 * time.Second}}
	entries, err := readPorted(c.portedFile)
	if err != nil {
		return "", err
	}
	last, open, err := lastReport(ctx, gh, c.repo)
	if err != nil {
		return "", err
	}
	base := last
	if base == "" {
		base = reference
	}
	var head commit
	if err := gh.get(ctx, "/repos/"+c.upstream+"/commits/"+url.PathEscape(c.branch), &head); err != nil {
		return "", err
	}
	r, err := gather(ctx, gh, c, entries, base, head.SHA)
	if err != nil {
		return "", err
	}
	if !r.movement() && last != "" {
		msg := fmt.Sprintf("Aucun indexeur codé en dur de Prowlarr modifié depuis %s (develop : %s). Rien n'est publié ; le point de départ reste %s.", short(base), short(head.SHA), base)
		summary(c.summaryFile, msg)
		return msg, nil
	}
	body := r.body(c.now)
	summary(c.summaryFile, body)
	if c.dryRun {
		return body, nil
	}
	if err := ensureLabel(ctx, gh, c.repo); err != nil {
		return "", err
	}
	if open > 0 {
		err = gh.send(ctx, "POST", fmt.Sprintf("/repos/%s/issues/%d/comments", c.repo, open), map[string]any{"body": body}, nil)
	} else {
		err = gh.send(ctx, "POST", "/repos/"+c.repo+"/issues", map[string]any{"title": r.title(c.now), "body": body, "labels": []string{label}}, nil)
	}
	return body, err
}

// lastReport gives the commit of the last report (its latest marker, in a
// comment or else in the body of the latest issue) and the open issue.
func lastReport(ctx context.Context, gh *client, repo string) (sha string, open int, err error) {
	if repo == "" {
		return "", 0, nil
	}
	var issues []struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		Body   string `json:"body"`
	}
	q := url.Values{"labels": {label}, "state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"20"}}
	if err := gh.get(ctx, "/repos/"+repo+"/issues?"+q.Encode(), &issues); err != nil {
		return "", 0, err
	}
	for _, is := range issues {
		if is.State == "open" && open == 0 {
			open = is.Number
		}
	}
	if len(issues) == 0 {
		return "", 0, nil
	}
	latest := issues[0]
	var comments []struct {
		Body string `json:"body"`
	}
	for page := 1; ; page++ {
		var p []struct {
			Body string `json:"body"`
		}
		if err := gh.get(ctx, fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=100&page=%d", repo, latest.Number, page), &p); err != nil {
			return "", 0, err
		}
		comments = append(comments, p...)
		if len(p) < 100 {
			break
		}
	}
	for i := len(comments) - 1; i >= 0; i-- {
		if m := marker.FindStringSubmatch(comments[i].Body); m != nil {
			return m[1], open, nil
		}
	}
	if m := marker.FindStringSubmatch(latest.Body); m != nil {
		return m[1], open, nil
	}
	return "", open, nil
}

// gather builds the report of the changes from base to head.
func gather(ctx context.Context, gh *client, c config, entries map[string]ported, base, head string) (*report, error) {
	r := &report{base: base, head: head, upstream: c.upstream,
		compareURL:    fmt.Sprintf("https://github.com/%s/compare/%s...%s", c.upstream, short(base), short(head)),
		portedChanges: map[string][]change{}, portedFrom: map[string]string{}, otherChanges: map[string][]change{}}
	details := map[string]*commit{}
	detail := func(sha string) (*commit, error) {
		if d, ok := details[sha]; ok {
			return d, nil
		}
		var d commit
		if err := gh.get(ctx, "/repos/"+c.upstream+"/commits/"+sha, &d); err != nil {
			return nil, err
		}
		details[sha] = &d
		return &d, nil
	}

	// commits of the period that touched Definitions
	var inRange []string
	if base != head {
		var cmpr comparison
		if err := gh.get(ctx, fmt.Sprintf("/repos/%s/compare/%s...%s", c.upstream, base, head), &cmpr); err != nil {
			return nil, err
		}
		touched := false
		for _, f := range cmpr.Files {
			if strings.HasPrefix(f.Filename, definitions+"/") || strings.HasPrefix(f.PreviousFilename, definitions+"/") {
				touched = true
			}
		}
		if touched {
			if cmpr.TotalCommits > len(cmpr.Commits) {
				// more commits than the comparison lists: those of the path since the base
				b, err := detail(base)
				if err != nil {
					return nil, err
				}
				list, err := pathCommits(ctx, gh, c.upstream, head, b.Commit.Committer.Date, 1000)
				if err != nil {
					return nil, err
				}
				for _, s := range list {
					if s.SHA != base {
						inRange = append(inRange, s.SHA)
					}
				}
			} else {
				for _, s := range cmpr.Commits {
					inRange = append(inRange, s.SHA)
				}
			}
		}
	}

	// commits after the ported_from of each entry
	after := map[string]map[string]bool{}
	afterOf := func(from string) (map[string]bool, error) {
		if s, ok := after[from]; ok {
			return s, nil
		}
		s := map[string]bool{}
		if from != head {
			var cmpr comparison
			if err := gh.get(ctx, fmt.Sprintf("/repos/%s/compare/%s...%s", c.upstream, from, head), &cmpr); err != nil {
				return nil, err
			}
			for _, x := range cmpr.Commits {
				s[x.SHA] = true
			}
			if cmpr.TotalCommits > len(cmpr.Commits) {
				s = nil // too many to list: every commit of the period counts
			}
		}
		after[from] = s
		return s, nil
	}

	for _, sha := range inRange {
		d, err := detail(sha)
		if err != nil {
			return nil, err
		}
		ch := d.change()
		seen := map[string]bool{}
		for _, f := range d.Files {
			for _, path := range []string{f.Filename, f.PreviousFilename} {
				name := indexerName(path)
				if name == "" {
					continue
				}
				if k := owner(entries, path); k != "" {
					s, err := afterOf(entries[k].PortedFrom)
					if err != nil {
						return nil, err
					}
					if (s == nil || s[sha]) && !seen["p:"+k] {
						seen["p:"+k] = true
						r.portedChanges[k] = append(r.portedChanges[k], ch)
						r.portedFrom[k] = entries[k].PortedFrom
					}
					continue
				}
				switch {
				case name == engine:
					if !seen["engine"] {
						seen["engine"] = true
						r.engineChanges = append(r.engineChanges, ch)
					}
				case infrastructure[name]:
				case !seen["o:"+name]:
					seen["o:"+name] = true
					r.otherChanges[name] = append(r.otherChanges[name], ch)
				}
			}
		}
	}

	// indexers added or removed
	if base != head {
		before, err := listIndexers(ctx, gh, c.upstream, base)
		if err != nil {
			return nil, err
		}
		now, err := listIndexers(ctx, gh, c.upstream, head)
		if err != nil {
			return nil, err
		}
		for n := range now {
			if !before[n] {
				r.added = append(r.added, n)
			}
		}
		for n := range before {
			if !now[n] {
				r.removed = append(r.removed, n)
			}
		}
		slices.Sort(r.added)
		slices.Sort(r.removed)
	}

	// the most active indexers not ported, over 12 weeks
	list, err := pathCommits(ctx, gh, c.upstream, head, c.now.AddDate(0, 0, -84), maxActive)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, s := range list {
		d, err := detail(s.SHA)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, f := range d.Files {
			name := indexerName(f.Filename)
			if name == "" || name == engine || infrastructure[name] || owner(entries, f.Filename) != "" || seen[name] {
				continue
			}
			seen[name] = true
			counts[name]++
		}
	}
	for n, k := range counts {
		r.active = append(r.active, rank{n, k})
	}
	slices.SortFunc(r.active, func(a, b rank) int {
		if a.commits != b.commits {
			return b.commits - a.commits
		}
		return cmp.Compare(a.name, b.name)
	})
	r.active = r.active[:min(10, len(r.active))]
	return r, nil
}

// listIndexers gives the sites of Definitions at a commit.
func listIndexers(ctx context.Context, gh *client, upstream, ref string) (map[string]bool, error) {
	var entries []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := gh.get(ctx, "/repos/"+upstream+"/contents/"+definitions+"?ref="+url.QueryEscape(ref), &entries); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		name := indexerName(definitions + "/" + e.Name)
		if e.Type == "dir" {
			name = e.Name
		}
		if name != "" && name != engine && !infrastructure[name] {
			out[name] = true
		}
	}
	return out, nil
}

// pathCommits lists the commits of Definitions on ref since a date, at most limit.
func pathCommits(ctx context.Context, gh *client, upstream, ref string, since time.Time, limit int) ([]commit, error) {
	var out []commit
	for page := 1; len(out) < limit; page++ {
		q := url.Values{"sha": {ref}, "path": {definitions}, "since": {since.UTC().Format(time.RFC3339)}, "per_page": {"100"}, "page": {fmt.Sprint(page)}}
		var p []commit
		if err := gh.get(ctx, "/repos/"+upstream+"/commits?"+q.Encode(), &p); err != nil {
			return nil, err
		}
		out = append(out, p...)
		if len(p) < 100 {
			break
		}
	}
	return out[:min(limit, len(out))], nil
}

type commit struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
		} `json:"author"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Files []struct {
		Filename         string `json:"filename"`
		PreviousFilename string `json:"previous_filename"`
	} `json:"files"`
}

func (c *commit) change() change {
	title, _, _ := strings.Cut(c.Commit.Message, "\n")
	// no mention in the report: it should not notify the people of Prowlarr
	noMention := strings.NewReplacer("@", "@\u200b")
	return change{sha: c.SHA, url: c.HTMLURL, title: noMention.Replace(strings.TrimSpace(title)), author: noMention.Replace(c.Commit.Author.Name)}
}

type comparison struct {
	TotalCommits int      `json:"total_commits"`
	Commits      []commit `json:"commits"`
	Files        []struct {
		Filename         string `json:"filename"`
		PreviousFilename string `json:"previous_filename"`
	} `json:"files"`
}

func ensureLabel(ctx context.Context, gh *client, repo string) error {
	err := gh.get(ctx, "/repos/"+repo+"/labels/"+label, nil)
	var he *httpError
	if errors.As(err, &he) && he.status == http.StatusNotFound {
		return gh.send(ctx, "POST", "/repos/"+repo+"/labels", map[string]any{"name": label, "color": "c5def5",
			"description": "Weekly report of the indexers hard-coded in Prowlarr"}, nil)
	}
	return err
}

func summary(path, text string) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, text)
}

// client is a minimal client of the GitHub REST API.
type client struct {
	api, token string
	http       *http.Client
}

type httpError struct {
	status int
	path   string
	body   string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("GitHub %s: HTTP %d %s", e.path, e.status, strings.TrimSpace(e.body))
}

func (c *client) get(ctx context.Context, path string, out any) error {
	return c.send(ctx, "GET", path, nil, out)
}

func (c *client) send(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.api+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return &httpError{status: resp.StatusCode, path: path, body: string(b[:min(len(b), 300)])}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}
