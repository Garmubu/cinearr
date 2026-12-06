package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"cinearr/internal/app"
	"cinearr/internal/store"
)

// The Recycle bin tab lists the bins and deletes the items named by their
// id; a request without the header of the interface is refused.
func TestRecycleRoutes(t *testing.T) {
	dir := t.TempDir()
	films := filepath.Join(dir, "Films")
	st, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	s := st.Settings()
	s.LibraryPath = films
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(films, app.RecycleDir, "2026-12-01", "Heat (1995)", "Heat (1995).mkv")
	if err := os.MkdirAll(filepath.Dir(video), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(video, make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/recycle")
	if err != nil {
		t.Fatal(err)
	}
	var bin app.RecycleBin
	if err := json.NewDecoder(resp.Body).Decode(&bin); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(bin.Items) != 1 || bin.Size != 100 || bin.Items[0].Name != "Heat (1995).mkv" {
		t.Fatalf("bin = %+v", bin)
	}

	post := func(body string, header bool) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/recycle/delete", strings.NewReader(body))
		if header {
			req.Header.Set("X-Cinearr", "1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := post(`{"all":true}`, false); resp.StatusCode == http.StatusOK {
		t.Error("a deletion without the header of the interface was accepted")
	}
	if resp := post(`{}`, true); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty request: HTTP %d", resp.StatusCode)
	}
	if _, err := os.Stat(video); err != nil {
		t.Fatal("deleted too early")
	}
	ids, _ := json.Marshal([]string{bin.Items[0].ID})
	if resp := post(`{"ids":`+string(ids)+`}`, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: HTTP %d", resp.StatusCode)
	}
	if _, err := os.Stat(video); !os.IsNotExist(err) {
		t.Error("the item is still there")
	}
}
