package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/model"
)

// Settings › General › Show adult content only concerns what the interface
// proposes: the folders and the import lists give the same requests and the
// same library with and without it, and a title already there stays.
func TestAdultLibrary(t *testing.T) {
	run := func(show bool) (asked []string, library []string) {
		var mu sync.Mutex
		films := map[string]map[string]any{
			"in the folder": {"id": 900001, "title": "In The Folder", "original_title": "In The Folder", "release_date": "2015-01-01", "adult": true},
			"in the list":   {"id": 900002, "title": "In The List", "original_title": "In The List", "release_date": "2016-01-01", "adult": true},
		}
		tm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			asked = append(asked, r.URL.String())
			mu.Unlock()
			results := []any{}
			for name, f := range films {
				if r.URL.Path == "/movie/"+itoa(f["id"].(int)) {
					_ = json.NewEncoder(w).Encode(f)
					return
				}
				if strings.EqualFold(r.URL.Query().Get("query"), name) {
					results = append(results, f)
				}
			}
			if !strings.HasPrefix(r.URL.Path, "/search/") {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "total_pages": 1})
		}))
		a, list, cfg := listApp(t, tm)
		dir := t.TempDir()
		touch(t, filepath.Join(dir, "In The Folder (2015)", "In The Folder (2015) [Bluray-1080p].mkv"))
		s := a.Store.Settings()
		s.SetupDone, s.LibraryPath, s.IncludeAdult = true, dir, show
		if err := a.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		_ = a.Store.PutMovie(model.Movie{TmdbID: 900003, Title: "Already there", Year: 2014, Status: model.StatusWanted})
		*list = `[{"title":"In The List","year":2016}]`
		a.syncList(context.Background(), cfg)
		a.StartScan()
		waitUntil(t, "the scan", func() bool { time.Sleep(10 * time.Millisecond); return !a.LastScan().Running })
		for _, m := range a.Store.Movies() {
			library = append(library, m.Title)
		}
		mu.Lock()
		defer mu.Unlock()
		slices.Sort(asked)
		slices.Sort(library)
		return asked, library
	}
	asked, library := run(false)
	if want := []string{"Already there", "In The Folder", "In The List"}; !slices.Equal(library, want) {
		t.Errorf("library: %q", library)
	}
	if !slices.ContainsFunc(asked, func(u string) bool { return strings.HasPrefix(u, "/search/movie") }) {
		t.Errorf("nothing was searched: %q", asked)
	}
	for _, u := range asked {
		if strings.HasPrefix(u, "/search/") && !strings.Contains(u, "include_adult=false") {
			t.Errorf("request changed: %s", u)
		}
	}
	askedShown, libraryShown := run(true)
	if !slices.Equal(asked, askedShown) || !slices.Equal(library, libraryShown) {
		t.Errorf("shown: %q %q\nnot shown: %q %q", libraryShown, askedShown, library, asked)
	}
}
