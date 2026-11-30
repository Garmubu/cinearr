package app

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/lists"
	"cinearr/internal/store"
	"cinearr/internal/tmdb"
)

// listApp is an App on a fake TMDB, with a JSON list whose content the test
// changes.
func listApp(t *testing.T, tm *httptest.Server) (*App, *string, lists.Config) {
	t.Helper()
	old := tmdb.APIBase
	tmdb.APIBase = tm.URL
	t.Cleanup(func() { tmdb.APIBase = old; tm.Close() })
	var mu sync.Mutex
	body := new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprint(w, *body)
	}))
	t.Cleanup(srv.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := lists.Config{ID: "l1", Kind: "custom", Name: "My list", Enabled: true, Settings: map[string]string{"url": srv.URL}}
	s := st.Settings()
	s.TMDBKey = "key"
	s.ImportLists = []lists.Config{cfg}
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	return New(st, log.New(io.Discard, "", 0)), body, cfg
}

func historyWith(a *App, part string) []string {
	var out []string
	for _, e := range a.Store.History() {
		if strings.Contains(e.Message, part) {
			out = append(out, e.Message)
		}
	}
	return out
}

// A list adds its films and series; a title deleted from the library is
// not added again, a new title of the list is.
func TestSyncList(t *testing.T) {
	a, body, cfg := listApp(t, fakeTMDB())
	*body = `[{"id":27205},{"title":"Matrix","year":1999},{"tmdbId":1920,"type":"show"},{"title":"Nothing At All","year":2001}]`
	ctx := context.Background()
	a.syncList(ctx, cfg)
	if _, ok := a.Store.Movie(27205); !ok {
		t.Fatal("Inception not added")
	}
	if _, ok := a.Store.Movie(603); !ok {
		t.Fatal("Matrix (found by its title) not added")
	}
	if _, ok := a.Store.Series(1920); !ok {
		t.Fatal("Twin Peaks not added")
	}
	st := a.Store.ListState("l1")
	if st.Items != 4 || st.Added != 3 || !slices.Equal(st.NotFound, []string{"Nothing At All (2001)"}) || st.Error != "" || st.LastSync.IsZero() {
		t.Fatalf("state = %+v", st)
	}
	if h := historyWith(a, "from the list My list"); len(h) != 3 {
		t.Errorf("history: %q", h)
	}

	// deleted by the user: not added again
	if err := a.Store.DeleteMovie(603); err != nil {
		t.Fatal(err)
	}
	a.syncList(ctx, cfg)
	if _, ok := a.Store.Movie(603); ok {
		t.Fatal("deleted film added again")
	}
	if st := a.Store.ListState("l1"); st.Added != 0 {
		t.Fatalf("second sync added %d", st.Added)
	}
	// TMDB is not asked again for a title already found
	if st := a.Store.ListState("l1"); st.Memo["title::matrix:1999"] != "movie:603" {
		t.Errorf("memo = %v", st.Memo)
	}

	// an error of the list is kept, nothing changes
	*body = `<html>Login</html>`
	a.syncList(ctx, cfg)
	if st := a.Store.ListState("l1"); st.Error == "" || st.Items != 4 {
		t.Errorf("after an error: %+v", st)
	}

	// the info for the interface
	infos := a.Lists()
	if len(infos) != 1 || infos[0].Name != "My list" || infos[0].Running {
		t.Errorf("lists = %+v", infos)
	}
	// a list removed from the settings is forgotten
	s := a.Store.Settings()
	s.ImportLists = nil
	if err := a.Store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	a.syncDueLists(ctx)
	if st := a.Store.ListState("l1"); !st.LastSync.IsZero() {
		t.Error("state of a removed list kept")
	}
}

// anyFilm is a TMDB that knows every film number.
func anyFilm() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id int
		if _, err := fmt.Sscanf(r.URL.Path, "/movie/%d", &id); err != nil {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"id":%d,"title":"Film %d","release_date":"2000-01-01"}`, id, id)
	}))
}

// Beyond 20 additions, one line of the history counts the others.
func TestSyncListHistory(t *testing.T) {
	a, body, cfg := listApp(t, anyFilm())
	var b strings.Builder
	b.WriteString("[")
	for i := 1; i <= 25; i++ {
		if i > 1 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":%d}`, i)
	}
	*body = b.String() + "]"
	a.syncList(context.Background(), cfg)
	if n := len(a.Store.Movies()); n != 25 {
		t.Fatalf("%d films added", n)
	}
	// the history is the newest first
	if h := historyWith(a, "added to the library from the list"); len(h) != 21 || !strings.HasPrefix(h[0], "5 other titles") {
		t.Errorf("history: %d lines, newest %q", len(h), h[0])
	}
}

// A CSV file is imported in the background; its state is shown with the
// lists.
func TestImportListFile(t *testing.T) {
	a, _, _ := listApp(t, fakeTMDB())
	if err := a.ImportListFile("x.csv", []byte("not,a,table\n1,2,3\n"), false); err == nil {
		t.Fatal("file without columns accepted")
	}
	csv := "Const,Title,Title Type,Year\n,Inception,Movie,2010\n,Twin Peaks,TV Series,1990\n"
	if err := a.ImportListFile("watchlist.csv", []byte(csv), false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		infos := a.Lists()
		if f := infos[len(infos)-1]; f.ID == "file" && !f.Running {
			if f.Added != 2 || f.Items != 2 || f.Name != "watchlist.csv" {
				t.Fatalf("file import: %+v", f)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("import not finished: %+v", infos)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, ok := a.Store.Series(1920); !ok {
		t.Error("series of the file not added")
	}
	if h := historyWith(a, "from the file watchlist.csv"); len(h) != 2 {
		t.Errorf("history: %q", h)
	}
}
