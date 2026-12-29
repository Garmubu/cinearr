package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cinearr/internal/app"
	"cinearr/internal/model"
)

// The Recycle bin tab lists the bins and deletes the items named by their
// id; a request without the header of the interface is refused.
func TestRecycleRoutes(t *testing.T) {
	dir := t.TempDir()
	films := filepath.Join(dir, "Films")
	srv, st := newServer(t, false)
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

	send := func(route, body string, header bool) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/recycle/"+route, strings.NewReader(body))
		if header {
			req.Header.Set("X-Cinearr", "1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	post := func(body string, header bool) *http.Response {
		resp := send("delete", body, header)
		resp.Body.Close()
		return resp
	}

	// the title has a file in the library: the answer says so and nothing moves; then
	// the two change places
	current := filepath.Join(films, "Heat (1995)", "Heat (1995) [Bluray-1080p].mkv")
	if err := os.MkdirAll(filepath.Dir(current), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(current, make([]byte, 200), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = st.PutMovie(model.Movie{TmdbID: 949, Title: "Heat", Year: 1995, Status: model.StatusAvailable, File: &model.MovieFile{Path: current, Size: 200, QualityName: "Bluray-1080p"}})
	restore := func(body string, header bool) (code int, res app.RestoreResult) {
		resp := send("restore", body, header)
		defer resp.Body.Close()
		_ = json.NewDecoder(resp.Body).Decode(&res)
		return resp.StatusCode, res
	}
	id, _ := json.Marshal(bin.Items[0].ID)
	if code, _ := restore(`{"ids":[`+string(id)+`]}`, false); code == http.StatusOK {
		t.Error("a restoration without the header of the interface was accepted")
	}
	if code, _ := restore(`{}`, true); code != http.StatusBadRequest {
		t.Errorf("nothing selected: HTTP %d", code)
	}
	if code, res := restore(`{"ids":[`+string(id)+`]}`, true); code != http.StatusOK || len(res.Conflicts) != 1 || res.Conflicts[0].Title != "Heat (1995)" || len(res.Items) != 1 {
		t.Errorf("HTTP %d: %+v", code, res)
	}
	if code, res := restore(`{"ids":[`+string(id)+`],"replace":[`+string(id)+`]}`, true); code != http.StatusOK || res.Restored != 1 || len(res.Items) != 1 || res.Items[0].Size != 200 {
		t.Fatalf("HTTP %d: %+v", code, res)
	} else {
		bin.Items = res.Items
	}
	if m, _ := st.Movie(949); m.File == nil || m.File.Path != filepath.Join(films, "Heat (1995)", "Heat (1995).mkv") {
		t.Errorf("film %+v", m)
	}
	day := strings.Split(bin.Items[0].ID, "/")[1]
	video = filepath.Join(films, app.RecycleDir, day, "Heat (1995)", "Heat (1995) [Bluray-1080p].mkv")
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
