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
	"cinearr/internal/lists"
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

// A new import list gets an id when the settings are saved; an unknown kind
// and an interval out of bounds are refused.
func TestSaveSettingsLists(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
	defer srv.Close()
	save := func(s store.Settings) int {
		body, _ := json.Marshal(s)
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/settings", bytes.NewReader(body))
		req.Header.Set("X-Cinearr", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	s := st.Settings()
	s.ImportLists = []lists.Config{{Kind: "letterboxd", Enabled: true, Settings: map[string]string{"url": "name"}}, {Kind: "rss"}}
	if code := save(s); code != http.StatusOK {
		t.Fatalf("save: %d", code)
	}
	ls := st.Settings().ImportLists
	if len(ls) != 2 || ls[0].ID == "" || ls[1].ID == "" || ls[0].ID == ls[1].ID {
		t.Fatalf("lists = %+v", ls)
	}
	// saved again: the ids stay
	s = st.Settings()
	if save(s); st.Settings().ImportLists[0].ID != ls[0].ID {
		t.Error("id changed")
	}
	s.ImportLists = append(s.ImportLists, lists.Config{Kind: "nothing"})
	if code := save(s); code == http.StatusOK {
		t.Error("unknown kind accepted")
	}
	s = st.Settings()
	s.ListIntervalHours = 1
	if code := save(s); code == http.StatusOK {
		t.Error("interval of one hour accepted")
	}
}
