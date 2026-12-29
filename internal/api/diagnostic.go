package api

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/desktop"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/player"
	"cinearr/internal/tmdb"
)

// redacted returns a copy of a JSON value without its secrets: the name of
// a field may tell them, and every text is cleaned like a line of the log.
func redacted(r diag.Redactor, name string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			field := k
			if name == "settings" { // those of an indexer, a list or a provider
				field = "settings." + k
			}
			out[k] = redacted(r, field, val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = redacted(r, name, e)
		}
		return out
	case string:
		return r.Value(name, x)
	}
	return v
}

// usual are the names of accounts and the passwords that say nothing: an
// address may hold these words for another reason.
var usual = regexp.MustCompile(`(?i)^(?:.{0,2}|true|false|admin|transmission|qbittorrent|deluge|utorrent|jackett|prowlarr|radarr|sonarr|cinearr)$`)

// addSecrets lists the values of the settings that their name tells to be
// secret: an address may hold them too, such as the name of an account in
// the path of a torrent client.
func addSecrets(known map[string]bool, name string, v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			addSecrets(known, k, val)
		}
	case []any:
		for _, e := range x {
			addSecrets(known, name, e)
		}
	case string:
		if diag.IsSecret(name) && !usual.MatchString(x) {
			known[x] = true
		}
	}
}

func (s *Server) diagnosticInfo(r diag.Redactor) string {
	st := s.App.Store.Settings()
	var b strings.Builder
	fmt.Fprintf(&b, "Cinearr %s\nDate: %s\n", Version, time.Now().Format(time.RFC3339))
	b.WriteString(diag.SystemInfo())
	fmt.Fprintf(&b, "Data folder: %s\n", s.App.Store.Dir())
	fmt.Fprintf(&b, "Detailed log: %v\n", diag.Debug())
	fmt.Fprintf(&b, "Setup done: %v\n", st.SetupDone)
	if p, err := s.App.Player(); err == nil {
		fmt.Fprintf(&b, "Player: %s (choice: %q, type: %s)\n", p, st.Player.Kind, player.Family(p))
	} else {
		fmt.Fprintf(&b, "Player: %v\n", err)
	}
	if e := desktop.Engine(); e != "" {
		fmt.Fprintf(&b, "Window: %s\n", e)
	} else {
		b.WriteString("Window: nothing to draw it\n")
	}
	last, syncErr := s.App.SyncStatus()
	fmt.Fprintf(&b, "Torrent client: %s %s, last contact %s, error: %q\n", dlclient.Name(st.Client.Kind), r.URL(st.Client.URL), last.Format(time.RFC3339), syncErr)
	fmt.Fprintf(&b, "TMDB configured: %v, built-in key: %v (language %s)\n", st.TMDBKey != "", tmdb.BuiltinKey != "", st.Language)
	for _, p := range app.KeyProblems(st) {
		fmt.Fprintf(&b, "Built-in key refused: %s\n", p.Service)
	}
	fmt.Fprintf(&b, "Subtitle providers: %d\n", len(s.App.SubtitleProviders()))
	fmt.Fprintf(&b, "Library: %s, series: %s, import %s\n", st.LibraryPath, st.SeriesPath, st.ImportMode)
	fmt.Fprintf(&b, "Indexers: %d\n", len(st.Indexers))
	for _, c := range st.Indexers {
		fmt.Fprintf(&b, "  - %s [%s %s] enabled=%v priority=%d url=%s\n", c.Name, c.Kind, c.DefinitionID, c.Enabled, c.Priority, r.URL(c.BaseURL))
	}
	counts := map[string]int{}
	for _, m := range s.App.Store.Movies() {
		counts[m.Status]++
	}
	fmt.Fprintf(&b, "Films: %v\n", counts)
	fmt.Fprintf(&b, "Series: %d\n", len(s.App.Store.AllSeries()))
	if report, when := diag.CrashReport(); report != "" {
		fmt.Fprintf(&b, "Crash recorded: %s\n", when.Format(time.RFC3339))
	}
	return b.String()
}

// diagnostic streams a zip with everything useful to analyse a problem,
// secrets removed.
func (s *Server) diagnostic(w http.ResponseWriter, r *http.Request) {
	name := "cinearr-diagnostic-" + time.Now().Format("20060102-150405") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	zw := zip.NewWriter(w)
	defer zw.Close()
	add := func(n string, data []byte) {
		f, err := zw.Create(n)
		if err == nil {
			_, _ = f.Write(data)
		}
	}
	// every file goes through the same cleaning
	settings := plainJSON(s.App.Store.Settings())
	clean := diag.Redactor{Known: map[string]bool{}}
	addSecrets(clean.Known, "", settings)
	addText := func(n, text string) { add(n, []byte(redactLog(clean, text))) }
	addJSON := func(n string, v any) {
		b, _ := json.MarshalIndent(redacted(clean, "", plainJSON(v)), "", "  ")
		add(n, b)
	}
	dir := s.App.Store.Dir()

	addText("info.txt", s.diagnosticInfo(clean))

	for _, f := range []string{diag.PrevLogFile, diag.LogFile} {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			addText(f, string(b))
		}
	}
	crashes, _ := filepath.Glob(filepath.Join(dir, "crash*.log"))
	sort.Strings(crashes)
	if len(crashes) > 6 {
		crashes = crashes[len(crashes)-6:]
	}
	for _, f := range crashes {
		if b, err := os.ReadFile(f); err == nil && len(b) > 0 {
			addText(filepath.Base(f), string(b))
		}
	}

	addJSON("settings.json", settings)

	type movieSummary struct {
		TmdbID  int    `json:"tmdbId"`
		Title   string `json:"title"`
		Year    int    `json:"year"`
		Status  string `json:"status"`
		Message string `json:"statusMessage,omitempty"`
		Release string `json:"downloadRelease,omitempty"`
		Indexer string `json:"downloadIndexer,omitempty"`
		State   string `json:"downloadState,omitempty"`
		Checked bool   `json:"downloadChecked,omitempty"`
		Quality string `json:"fileQuality,omitempty"`
		Path    string `json:"filePath,omitempty"`
		Subs    int    `json:"subtitles"`
	}
	var lib []movieSummary
	for _, m := range s.App.Store.Movies() {
		ms := movieSummary{TmdbID: m.TmdbID, Title: m.Title, Year: m.Year, Status: m.Status, Message: m.StatusMessage, Subs: len(m.Subtitles)}
		if d := m.Download; d != nil {
			ms.Release, ms.Indexer, ms.State, ms.Checked = d.ReleaseTitle, d.Indexer, d.State, d.Checked
		}
		if f := m.File; f != nil {
			ms.Quality, ms.Path = f.QualityName, f.Path
		}
		lib = append(lib, ms)
	}
	addJSON("library.json", lib)
	type seriesDiag struct {
		Summary   seriesSummary    `json:"summary"`
		Problems  []map[string]any `json:"episodesWithMessages,omitempty"`
		Downloads int              `json:"downloads"`
	}
	var series []seriesDiag
	for _, x := range s.App.Store.AllSeries() {
		d := seriesDiag{Summary: summarize(x), Downloads: len(x.Downloads)}
		d.Summary.Downloads = x.Downloads
		for e := range x.AllEpisodes() {
			if e.StatusMessage != "" {
				d.Problems = append(d.Problems, map[string]any{"season": e.Season, "episode": e.Number, "status": e.Status, "message": e.StatusMessage})
			}
		}
		series = append(series, d)
	}
	addJSON("series.json", series)
	h := s.App.Store.History()
	if len(h) > 300 {
		h = h[:300]
	}
	addJSON("history.json", h)
	addJSON("blocklist.json", s.App.Store.Blocklist())
	diag.Printf("[diag] diagnostic exported (%s)", name)
}

// plainJSON returns v as decoded JSON: a copy, that can be changed.
func plainJSON(v any) (out any) {
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &out)
	return out
}

func redactLog(r diag.Redactor, s string) string {
	var b strings.Builder
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		b.WriteString(r.Text(sc.Text()))
		b.WriteByte('\n')
	}
	return b.String()
}

// tailLog returns the last n lines of the log file.
func (s *Server) tailLog(n int) []string {
	f, err := os.Open(filepath.Join(s.App.Store.Dir(), diag.LogFile))
	if err != nil {
		return nil
	}
	defer f.Close()
	st, _ := f.Stat()
	const max = 512 << 10
	if st != nil && st.Size() > max {
		_, _ = f.Seek(st.Size()-max, io.SeekStart)
	}
	b, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if st != nil && st.Size() > max && len(lines) > 0 {
		lines = lines[1:] // partial first line
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		lines[i] = diag.RedactText(l)
	}
	return lines
}

// client-side errors (JavaScript), rate limited.
var (
	clientLogMu    sync.Mutex
	clientLogCount int
	clientLogReset time.Time
)

func (s *Server) clientLog(w http.ResponseWriter, r *http.Request) (any, error) {
	var e struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
		Source  string `json:"source"`
		Line    int    `json:"line"`
		Col     int    `json:"col"`
		Stack   string `json:"stack"`
		Page    string `json:"page"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&e); err != nil {
		return nil, err
	}
	clientLogMu.Lock()
	if time.Since(clientLogReset) > time.Minute {
		clientLogCount, clientLogReset = 0, time.Now()
	}
	clientLogCount++
	over := clientLogCount > 30
	clientLogMu.Unlock()
	if over {
		return nil, nil
	}
	clip := func(v string, n int) string {
		if len(v) > n {
			return v[:n] + "…"
		}
		return v
	}
	loc := ""
	if e.Source != "" {
		loc = " (" + filepath.Base(e.Source) + ":" + strconv.Itoa(e.Line) + ":" + strconv.Itoa(e.Col) + ")"
	}
	diag.Printf("[interface] %s %s%s page=%s", e.Kind, clip(e.Message, 500), loc, clip(e.Page, 100))
	if e.Stack != "" {
		diag.Printf("[interface] stack: %s", strings.ReplaceAll(clip(e.Stack, 2000), "\n", " | "))
	}
	return nil, nil
}

// diagnosticRoutes adds the routes of the log, the crash report, the
// detailed mode and the diagnostic zip.
func (s *Server) diagnosticRoutes(h handle, mux *http.ServeMux) {
	h("POST /api/client-log", s.clientLog)
	mux.HandleFunc("GET /api/diagnostic", s.diagnostic)
	h("GET /api/logs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		n, _ := strconv.Atoi(r.URL.Query().Get("lines"))
		if n <= 0 || n > 2000 {
			n = 400
		}
		lines := s.tailLog(n)
		if lines == nil {
			lines = []string{}
		}
		return map[string]any{"lines": lines, "debug": diag.Debug(), "file": filepath.Join(s.App.Store.Dir(), diag.LogFile)}, nil
	})
	h("POST /api/logs/open", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, openFolder(s.App.Store.Dir())
	})
	h("GET /api/crash", func(w http.ResponseWriter, r *http.Request) (any, error) {
		report, when := diag.CrashReport()
		if len(report) > 20000 {
			report = report[len(report)-20000:]
		}
		return map[string]any{"report": diag.RedactText(report), "date": when}, nil
	})
	h("POST /api/crash/ack", func(w http.ResponseWriter, r *http.Request) (any, error) { return nil, diag.AckCrash() })
	h("POST /api/debug", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var v struct {
			On bool `json:"on"`
		}
		if err := readJSON(r, &v); err != nil {
			return nil, err
		}
		st := s.App.Store.Settings()
		st.Debug = v.On
		if err := s.App.Store.SaveSettings(st); err != nil {
			return nil, err
		}
		diag.SetDebug(v.On || s.ForceDebug)
		return map[string]bool{"debug": diag.Debug()}, nil
	})
}
