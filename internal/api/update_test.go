package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
