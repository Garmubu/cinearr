package store

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/model"
	"cinearr/internal/safefile"
	"cinearr/internal/subtitles"
)

func TestMigrateQBitSettings(t *testing.T) {
	dir := t.TempDir()
	old := `{"setupDone":true,"qbit":{"url":"http://192.168.1.5:8081","username":"admin","password":"pw","category":"films","ratioLimit":-2,"seedingTimeLimit":-2}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := st.Settings().Client
	if c.Kind != dlclient.QBittorrent || c.URL != "http://192.168.1.5:8081" || c.Username != "admin" || c.Category != "films" {
		t.Fatalf("migrated client = %+v", c)
	}
	if st.Settings().LegacyQBit != nil {
		t.Fatal("legacy block kept")
	}
	// a new file keeps the chosen client
	s := st.Settings()
	s.Client = dlclient.Settings{Kind: dlclient.Transmission, URL: "http://127.0.0.1:9091"}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if k := st2.Settings().Client.Kind; k != dlclient.Transmission {
		t.Fatalf("kind = %q", k)
	}
}

// The settings of the clients that are not selected are kept, and so is
// the path of "Other player" while another player is selected.
func TestOtherClientsAndPlayerPath(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	qbit := dlclient.Settings{Kind: dlclient.QBittorrent, URL: "http://127.0.0.1:8080", Username: "admin", Password: "pw", Category: "cinearr"}
	s.Client = dlclient.Settings{Kind: dlclient.Transmission, URL: "http://127.0.0.1:9091"}
	s.OtherClients = map[string]dlclient.Settings{
		dlclient.QBittorrent:  qbit,
		dlclient.Transmission: {Kind: dlclient.Transmission, URL: "stale"}, // the selected one
		"unknown":             {URL: "x"},
	}
	s.Player = PlayerSettings{Kind: "vlc", Path: "/opt/my-player"}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	got := st.Settings()
	if len(got.OtherClients) != 1 || got.OtherClients[dlclient.QBittorrent] != qbit {
		t.Fatalf("other clients = %+v", got.OtherClients)
	}
	if got.Client.URL != "http://127.0.0.1:9091" {
		t.Fatalf("selected client = %+v", got.Client)
	}
	if got.Player.Path != "/opt/my-player" {
		t.Fatalf("own player lost while VLC is selected: %q", got.Player.Path)
	}
}

// TestMigrateHDRTerm: the term of the default profile is replaced where it is, with the
// points of the user; what the user wrote stays.
func TestMigrateHDRTerm(t *testing.T) {
	dir := t.TempDir()
	old := `{"setupDone":true,"profile":{"preferred":[{"term":"remux","score":7},{"term":"/\\bHDR10?\\b/","score":4},{"term":"/HDR10/","score":3},{"term":"HDR","score":1}]}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []decision.PreferredTerm{{Term: "remux", Score: 7}, {Term: decision.HDRTerm, Score: 4}, {Term: "/HDR10/", Score: 3}, {Term: "HDR", Score: 1}}
	if got := st.Settings().Profile.Preferred; !slices.Equal(got, want) {
		t.Errorf("terms %+v", got)
	}
}

func TestMigrateSubtitleSettings(t *testing.T) {
	dir := t.TempDir()
	old := `{"setupDone":true,"subtitles":{"auto":true,"languages":["fr"],"openSubtitlesUser":"garm","openSubtitlesPass":"pw","subdlKey":"sk"}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := st.Settings().Subtitles.Providers
	if len(p) != 2 || p[0].ID != "opensubtitles" || p[0].Settings["username"] != "garm" || p[1].ID != "subdl" || p[1].Settings["apiKey"] != "sk" {
		t.Fatalf("providers = %+v", p)
	}
	if st.Settings().Subtitles.OpenSubtitlesUser != "" {
		t.Fatal("old field kept")
	}
}

// A damaged library does not stop Cinearr: the readable entries are kept
// and the damaged file is set aside.
func TestDamagedLibrary(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const cut = `[{"tmdbId":1,"title":"A"},{"tmdbId":2,"title":"B"},{"tmdbId":3,"ti`
	write("library.json", cut)
	write("series.json", "\x00\x00garbage")
	write("history.json", "")
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(st.Movies()) != 2 {
		t.Fatalf("movies kept = %d", len(st.Movies()))
	}
	if len(st.AllSeries()) != 0 {
		t.Fatal("series from garbage")
	}
	rs := st.Recovered()
	if len(rs) != 3 || rs[0].File != "library.json" || rs[0].Kept != 2 || rs[0].Aside == "" || rs[1].File != "series.json" || rs[1].Kept != 0 {
		t.Fatalf("recovered = %+v", rs)
	}
	if b, err := os.ReadFile(filepath.Join(dir, rs[0].Aside)); err != nil || string(b) != cut {
		t.Fatalf("damaged copy: %q, %v", b, err)
	}
	// what was kept is already written
	st2, err := Open(dir)
	if err != nil || len(st2.Movies()) != 2 || len(st2.Recovered()) != 0 {
		t.Fatalf("reopen: %v %d %+v", err, len(st2.Movies()), st2.Recovered())
	}
}

// Reset returns to the first launch: settings, history and the lists of
// films and series are emptied, on disk too, and no video file is touched.
func TestReset(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Films", "Inception (2010)", "Inception (2010).mkv")
	if err := os.MkdirAll(filepath.Dir(video), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(video, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	s.SetupDone, s.LibraryPath, s.TMDBKey = true, filepath.Join(dir, "Films"), "my own key"
	for range 2 {
		if err := st.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "settings.json"+safefile.Aside+"20260101-000000"), []byte("my own key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception", File: &model.MovieFile{Path: video}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSeries(model.Series{TmdbID: 1920, Title: "Twin Peaks"}); err != nil {
		t.Fatal(err)
	}
	st.AddHistory(model.HistoryEvent{Kind: "grabbed", Message: "x"})
	if err := st.Reset(); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "data", "*"))
	for _, p := range files {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), "my own key") || strings.Contains(string(b), "Inception") {
			t.Errorf("left in %s", filepath.Base(p))
		}
	}
	reopened, err := Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []*Store{st, reopened} {
		got := x.Settings()
		if got.SetupDone || got.LibraryPath != "" || got.TMDBKey != "" {
			t.Fatalf("settings kept: %+v", got)
		}
		if len(x.Movies()) != 0 || len(x.AllSeries()) != 0 || len(x.History()) != 0 {
			t.Fatalf("library or history kept: %d films, %d series, %d events", len(x.Movies()), len(x.AllSeries()), len(x.History()))
		}
	}
	if _, err := os.Stat(video); err != nil {
		t.Fatalf("video file touched: %v", err)
	}
}

// OpenSubtitles.com is offered with the key of Cinearr to a new
// installation and after a reset, never added to existing settings.
func TestFirstRunOpenSubtitles(t *testing.T) {
	old := subtitles.BuiltinOpenSubtitlesKey
	defer func() { subtitles.BuiltinOpenSubtitlesKey = old }()

	subtitles.BuiltinOpenSubtitlesKey = ""
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if p := st.Settings().Subtitles.Providers; len(p) != 0 {
		t.Fatalf("build without a key: providers %+v", p)
	}

	subtitles.BuiltinOpenSubtitlesKey = "built-in"
	dir := t.TempDir()
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := st.Settings().Subtitles.Providers
	if len(p) != 1 || p[0].ID != "opensubtitles" || !p[0].Enabled || len(p[0].Settings) != 0 {
		t.Fatalf("new installation: providers %+v", p)
	}
	// the user removes it: it does not come back at the next launch
	s := st.Settings()
	s.Subtitles.Providers = []subtitles.Config{}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if p := st.Settings().Subtitles.Providers; len(p) != 0 {
		t.Fatalf("removed provider came back: %+v", p)
	}
	// a reset starts again like a new installation
	if err := st.Reset(); err != nil {
		t.Fatal(err)
	}
	if p := st.Settings().Subtitles.Providers; len(p) != 1 || p[0].ID != "opensubtitles" {
		t.Fatalf("after a reset: providers %+v", p)
	}
}

// The state of the import lists is kept between launches, forgotten for
// the lists removed and emptied by the reset.
func TestListStates(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetListState("a", model.ListState{Items: 3, Seen: []string{"movie:1"}, Memo: map[string]string{"x": "movie:1"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetListState("b", model.ListState{Items: 1}); err != nil {
		t.Fatal(err)
	}
	// a copy: changing it changes nothing
	got := s.ListState("a")
	got.Seen[0], got.Memo["x"] = "changed", "changed"
	if s.ListState("a").Seen[0] != "movie:1" || s.ListState("a").Memo["x"] != "movie:1" {
		t.Fatal("state shared with the caller")
	}
	if err := s.KeepListStates([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s2.ListState("a").Items != 3 || s2.ListState("b").Items != 0 {
		t.Fatalf("after reopening: %+v %+v", s2.ListState("a"), s2.ListState("b"))
	}
	if err := s2.Reset(); err != nil {
		t.Fatal(err)
	}
	if s2.ListState("a").Items != 0 {
		t.Fatal("state kept by the reset")
	}
}

// A change that cannot be written stays in memory, and the log tells it once.
func TestNotSaved(t *testing.T) {
	logs := t.TempDir()
	_, closeLog := diag.Setup(logs, false)
	defer func() {
		closeLog()
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{}) // else Windows keeps the folder
	}()
	dir := filepath.Join(t.TempDir(), "data")
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutMovie(model.Movie{TmdbID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+"-gone"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		st.UpdateMovie(1, func(m *model.Movie) { m.Title += "x" })
	}
	if m, _ := st.Movie(1); m.Title != "xxx" {
		t.Errorf("title %q", m.Title)
	}
	if err := os.Rename(dir+"-gone", dir); err != nil {
		t.Fatal(err)
	}
	st.UpdateMovie(1, func(m *model.Movie) { m.Title += "x" })
	b, _ := os.ReadFile(filepath.Join(logs, diag.LogFile))
	if log := string(b); strings.Count(log, "library.json not saved") != 1 || strings.Count(log, "library.json saved again") != 1 {
		t.Errorf("log:\n%s", log)
	}
	if again, err := Open(dir); err != nil || again.Movies()[0].Title != "xxxx" {
		t.Errorf("%v", err)
	}
}

// Damaged settings without a previous version: the setup wizard, and no other
// file is lost.
func TestDamagedSettings(t *testing.T) {
	for name, content := range map[string]string{"emptied": "", "cut": `{"setupDone":true,"tmdbKey":"k`, "zeros": "\x00\x00\x00", "other": `{"port":"a text"}`} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, b := range map[string]string{"settings.json": content, "library.json": `[{"tmdbId":1,"title":"A"}]`} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(b), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			st, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			r := st.Recovered()
			if st.Settings().SetupDone || st.Settings().TMDBKey != "" || len(st.Movies()) != 1 || len(r) != 1 || r[0].File != "settings.json" || r[0].Previous {
				t.Fatalf("%+v, %d films, %+v", st.Settings(), len(st.Movies()), r)
			}
			if b, err := os.ReadFile(filepath.Join(dir, r[0].Aside)); err != nil || string(b) != content {
				t.Errorf("set aside: %q, %v", b, err)
			}
			if again, err := Open(dir); err != nil || len(again.Recovered()) != 0 || again.Settings().SetupDone {
				t.Errorf("at the next start: %v", err)
			}
		})
	}
}

// Settings that Cinearr has no right to read are not damaged ones.
func TestUnreadableSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "settings.json"), 0o700); err != nil { // a folder cannot be read as a file
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("opened")
	}
	if fi, err := os.Stat(filepath.Join(dir, "settings.json")); err != nil || !fi.IsDir() {
		t.Errorf("moved: %v", err)
	}
}
