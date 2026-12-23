package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cinearr/internal/model"
)

// A backup holds the data files and the state of the integrated client,
// not the caches and the log; only the 5 latest are kept.
func TestBackup(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveSettings(st.Settings())
	_ = st.PutMovie(model.Movie{TmdbID: 27205, Title: "Inception"})
	for name, data := range map[string]string{
		"auth.json": "{}", "cinearr.log": "log", "torrents/state.json": "[]", "torrents/ABC.torrent": "d4:infoe",
		"torrents/Film/film.mkv": "video", "indexers/list.json": "[]", "window/Default/Cookies": "x",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dest, err := st.Backup("0.9.0_1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(dest), "20") || !strings.HasSuffix(dest, "-0.9.0_1") {
		t.Fatal(dest)
	}
	for _, want := range []string{"settings.json", "library.json", "auth.json", "torrents/state.json", "torrents/ABC.torrent"} {
		if _, err := os.Stat(filepath.Join(dest, filepath.FromSlash(want))); err != nil {
			t.Errorf("%s missing", want)
		}
	}
	for _, not := range []string{"cinearr.log", "torrents/Film", "indexers", "window"} {
		if _, err := os.Stat(filepath.Join(dest, filepath.FromSlash(not))); err == nil {
			t.Errorf("%s copied", not)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "library.json")); !strings.Contains(string(b), "Inception") {
		t.Fatal("library not copied")
	}
	// a folder of the user in backups/ is never removed
	_ = os.MkdirAll(filepath.Join(dir, BackupsDir, "mine"), 0o755)
	for i := 0; i < 7; i++ {
		if _, err := st.Backup("0.8.0"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(backupNames(filepath.Join(dir, BackupsDir))); n != KeptBackups {
		t.Fatalf("%d backups kept", n)
	}
	if _, err := os.Stat(filepath.Join(dir, BackupsDir, "mine")); err != nil {
		t.Fatal("folder of the user removed")
	}
}

// The settings of a newer version (a beta) are read by this one without
// error: unknown fields are ignored.
func TestNewerSettingsRead(t *testing.T) {
	dir := t.TempDir()
	settings := `{"setupDone":true,"uiLanguage":"fr","updateChannel":"beta",
		"crossSeed":{"enabled":true,"indexers":["xthor-1"],"backfill":false},"futureField":{"a":1}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s := st.Settings(); !s.SetupDone || s.UILanguage != "fr" || s.UpdateChannel != "beta" {
		t.Fatalf("%+v", s)
	}
}
