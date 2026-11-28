package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"cinearr/internal/app"
	"cinearr/internal/i18n"
	"cinearr/internal/store"
)

// A new language of the interface comes first in the subtitle languages;
// saving without changing it leaves the list alone.
func TestSaveSettingsSubtitleLanguages(t *testing.T) {
	defer i18n.SetLanguage("")
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
	defer srv.Close()
	save := func(ui string, langs ...string) []string {
		s := st.Settings()
		s.UILanguage, s.Subtitles.Languages = ui, langs
		body, _ := json.Marshal(s)
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/settings", bytes.NewReader(body))
		req.Header.Set("X-Cinearr", "1")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("save: %d %s", resp.StatusCode, b)
		}
		return st.Settings().Subtitles.Languages
	}
	for _, c := range []struct {
		ui    string
		langs []string
		want  string
	}{
		{"en", []string{"en"}, "en"},             // starting point
		{"fr", []string{"en"}, "fr,en"},          // the interface goes French
		{"fr", []string{"fr", "en"}, "fr,en"},    // saved again: unchanged
		{"en", []string{"fr", "en"}, "en,fr"},    // already in the list: moved first
		{"en", []string{"en", "fr"}, "en,fr"},    // no change of language
		{"de", []string{"en", "fr"}, "de,en,fr"}, // the others are kept
	} {
		if got := strings.Join(save(c.ui, c.langs...), ","); got != c.want {
			t.Errorf("interface %s, list %v: %s, want %s", c.ui, c.langs, got, c.want)
		}
	}
}
