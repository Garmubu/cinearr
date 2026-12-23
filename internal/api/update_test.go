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
	"sync/atomic"
	"testing"
	"testing/fstest"

	"cinearr/internal/app"
	"cinearr/internal/store"
	"cinearr/internal/update"
)

// The update notice asks GitHub once, never fails, and stays silent when
// the user turned it off.
func TestUpdateNotice(t *testing.T) {
	var calls atomic.Int32
	var tagv atomic.Value
	tagv.Store("v0.7.0")
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		tag := tagv.Load().(string)
		if tag == "" {
			http.Error(w, "rate limited", http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"tag_name":"`+tag+`","html_url":"https://github.com/o/r/releases/tag/`+tag+`"}`)
	}))
	defer gh.Close()
	oldBase, oldRepo, oldVersion := update.APIBase, update.Repo, Version
	update.APIBase, update.Repo, Version = gh.URL, "o/r", "0.6.4"
	defer func() { update.APIBase, update.Repo, Version = oldBase, oldRepo, oldVersion }()

	open := func(on bool) *httptest.Server {
		st, err := store.Open(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		if !st.Settings().UpdateNotice {
			t.Fatal("the notice is off by default")
		}
		s := st.Settings()
		s.UpdateNotice = on
		if err := st.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
		t.Cleanup(srv.Close)
		return srv
	}
	get := func(srv *httptest.Server) (newer bool, latest string) {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/update/notice")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("HTTP %d", resp.StatusCode)
		}
		var v struct {
			Newer  bool   `json:"newer"`
			Latest string `json:"latest"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v.Newer, v.Latest
	}

	srv := open(true)
	for i := 0; i < 3; i++ {
		if newer, latest := get(srv); !newer || latest != "0.7.0" {
			t.Fatalf("notice = %v %q", newer, latest)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("GitHub asked %d times", calls.Load())
	}

	if newer, _ := get(open(false)); newer || calls.Load() != 1 {
		t.Errorf("notice turned off: newer %v, GitHub asked %d times", newer, calls.Load())
	}

	tagv.Store("")
	if newer, _ := get(open(true)); newer {
		t.Error("a notice without an answer of GitHub")
	}
	tagv.Store("v0.6.4")
	if newer, _ := get(open(true)); newer {
		t.Error("a notice for the version running")
	}
}

// fakeReleases is GitHub with a latest stable and a list of releases.
func fakeReleases(t *testing.T, stable string, list string) {
	t.Helper()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			io.WriteString(w, `{"tag_name":"v`+stable+`"}`)
		case "/repos/o/r/releases":
			io.WriteString(w, list)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	oldBase, oldRepo, oldVersion := update.APIBase, update.Repo, Version
	update.APIBase, update.Repo = gh.URL, "o/r"
	t.Cleanup(func() { update.APIBase, update.Repo, Version = oldBase, oldRepo, oldVersion })
}

func apiGet(t *testing.T, srv *httptest.Server, method, path string, v any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, nil)
	req.Header.Set("X-Cinearr", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

// The channels in the API: a beta installation is offered the newer beta,
// never the stable; a stable installation never a beta. Back to the
// stable installs the latest stable even when older, after a backup.
func TestUpdateChannels(t *testing.T) {
	fakeReleases(t, "0.9.0", `[{"tag_name":"v0.9.1_1","prerelease":true,"html_url":"https://x/b"},{"tag_name":"v0.9.0","prerelease":false}]`)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&Server{App: app.New(st, log.New(io.Discard, "", 0)), UI: fstest.MapFS{}}).Handler())
	t.Cleanup(srv.Close)
	type check struct {
		Channel, Latest string
		Newer           bool
	}
	var c check

	Version = "0.9.0" // a stable installation: the betas are not offered
	apiGet(t, srv, "GET", "/api/update", &c)
	if c.Channel != "stable" || c.Newer || c.Latest != "0.9.0" {
		t.Fatalf("%+v", c)
	}
	var notice struct {
		Newer bool
		Beta  bool
	}
	apiGet(t, srv, "GET", "/api/update/notice", &notice)
	if notice.Newer || notice.Beta {
		t.Fatalf("notice %+v", notice)
	}

	Version = "0.9.0_3" // a beta installed by hand: channel beta by default
	apiGet(t, srv, "GET", "/api/update", &c)
	if c.Channel != "beta" || !c.Newer || c.Latest != "0.9.1_1" {
		t.Fatalf("%+v", c)
	}
	apiGet(t, srv, "GET", "/api/update/notice", &notice)
	if !notice.Newer || !notice.Beta {
		t.Fatalf("notice %+v", notice)
	}

	// back to the stable from a newer beta: an older version, after a backup
	Version = "0.9.1_2"
	var target struct {
		Latest             string
		Install, Downgrade bool
		Image              string
	}
	apiGet(t, srv, "GET", "/api/update/target?channel=stable", &target)
	if !target.Install || !target.Downgrade || target.Latest != "0.9.0" || target.Image != "ghcr.io/garmubu/cinearr:latest" {
		t.Fatalf("%+v", target)
	}
	backups := func() int {
		list, _ := os.ReadDir(filepath.Join(st.Dir(), store.BackupsDir))
		return len(list)
	}
	apiGet(t, srv, "POST", "/api/update/channel?channel=stable", &target)
	if st.Settings().UpdateChannel != "stable" || backups() != 1 {
		t.Fatalf("channel %q, %d backups", st.Settings().UpdateChannel, backups())
	}
	// the settings saved afterwards keep the channel
	s := st.Settings()
	s.UpdateChannel = ""
	b, _ := json.Marshal(s)
	req, _ := http.NewRequest("PUT", srv.URL+"/api/settings", strings.NewReader(string(b)))
	req.Header.Set("X-Cinearr", "1")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatal(err, resp.StatusCode)
	}
	if st.Settings().UpdateChannel != "stable" {
		t.Fatal("channel lost by a save of the settings")
	}

	// to the beta with no newer beta: nothing to install, the channel is beta
	Version = "0.9.2"
	apiGet(t, srv, "POST", "/api/update/channel?channel=beta", &target)
	if target.Install || st.Settings().UpdateChannel != "beta" || backups() != 1 {
		t.Fatalf("%+v %d backups", target, backups())
	}
}
