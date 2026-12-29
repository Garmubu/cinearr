package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/cast"
	"cinearr/internal/cast/casttest"
	"cinearr/internal/model"
)

// TestCastRoutes: the interface sends a film to the television, and drives it; turning the
// option off ends the playback.
func TestCastRoutes(t *testing.T) {
	tv := &casttest.Television{Name: "Salon"}
	if err := tv.Start(); err != nil {
		t.Fatal(err)
	}
	old := cast.System
	cast.System = tv.Network()
	t.Cleanup(func() { cast.System = old; tv.Off() })
	srv, st := newServer(t, false)
	c := client(t, srv)
	film := filepath.Join(t.TempDir(), "Film.mkv")
	if err := os.WriteFile(film, append([]byte("\x1A\x45\xDF\xA3\x8B\x42\x82\x88matroska"), bytes.Repeat([]byte("x"), 5000)...), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = st.PutMovie(model.Movie{TmdbID: 1, Title: "Film", Year: 2020, File: &model.MovieFile{Path: film}})
	status := func() (v struct {
		CastOn bool
		Cast   *app.CastStatus
	}) {
		_, body := c.do("GET", "/api/status", "", nil)
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	turn := func(on string) {
		t.Helper()
		_, body := c.do("GET", "/api/settings", "", nil)
		var s map[string]any
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		s["player"].(map[string]any)["cast"] = on == "on"
		b, _ := json.Marshal(s)
		if r, body := c.do("PUT", "/api/settings", string(b), nil); r.StatusCode != http.StatusOK {
			t.Fatalf("%d %s", r.StatusCode, body)
		}
	}
	if r, body := c.do("GET", "/api/cast/devices", "", nil); r.StatusCode == http.StatusOK || status().CastOn || tv.Packets() != 0 {
		t.Errorf("off by default: %d %s, %d packets", r.StatusCode, body, tv.Packets())
	}
	turn("on")
	_, body := c.do("GET", "/api/cast/devices", "", nil)
	var list []cast.Device
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 1 || list[0].Name != "Salon" || strings.Contains(body, "127.0.0.1") {
		t.Fatalf("devices: %s", body)
	}
	if r, body := c.do("POST", "/api/movies/1/cast?sub=none&device="+list[0].ID, "", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", r.StatusCode, body)
	}
	if got := status(); !got.CastOn || got.Cast == nil || got.Cast.Movie != 1 || got.Cast.Device != "Salon" {
		t.Errorf("status %+v", got)
	}
	for deadline := time.Now().Add(20 * time.Second); status().Cast.State != cast.Playing; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("status %+v", status().Cast)
		}
	}
	if r, body := c.do("POST", "/api/cast", `{"action":"pause"}`, nil); r.StatusCode != http.StatusOK {
		t.Errorf("%d %s", r.StatusCode, body)
	}
	if state, _, _ := tv.Shows(); state != "PAUSED_PLAYBACK" {
		t.Errorf("the television is %s", state)
	}
	if r, _ := c.do("POST", "/api/cast", `{"action":"dance"}`, nil); r.StatusCode == http.StatusOK {
		t.Error("an unknown order is accepted")
	}
	turn("off")
	if state, _, _ := tv.Shows(); state != "STOPPED" || status().Cast != nil {
		t.Errorf("turned off: the television is %s, status %+v", state, status().Cast)
	}
}
