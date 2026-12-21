package dlclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"cinearr/internal/bt"
)

// Non-regression of the requests sent to the torrent clients: the
// requests of Test and of the addition of a .torrent file and of a magnet
// link are compared with references recorded before the cross-seed was
// added (testdata/requests/*.json). They must stay identical for whoever
// does not use the cross-seed. go test -run TestAddReferences -update
// writes them again, only for a change that is meant.

var updateRefs = flag.Bool("update", false, "write the reference requests again")

// recorder keeps the requests a fake client receives, normalised (sorted
// query, JSON with sorted keys, multipart fields in order, files by hash).
type recorder struct {
	mu   sync.Mutex
	reqs []string
}

func (rc *recorder) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		line := r.Method + " " + r.URL.Path
		if q := r.URL.Query(); len(q) > 0 {
			line += "?" + q.Encode()
		}
		if b := normalise(r.Header.Get("Content-Type"), body); b != "" {
			line += "\n  " + b
		}
		rc.mu.Lock()
		rc.reqs = append(rc.reqs, line)
		rc.mu.Unlock()
		h.ServeHTTP(w, r)
	})
}

func normalise(ctype string, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	mt, params, _ := mime.ParseMediaType(ctype)
	switch mt {
	case "multipart/form-data":
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		var parts []string
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FileName() != "" {
				sum := sha256.Sum256(b)
				parts = append(parts, fmt.Sprintf("%s=<file %s %s>", p.FormName(), p.FileName(), hex.EncodeToString(sum[:8])))
			} else {
				parts = append(parts, p.FormName()+"="+string(b))
			}
		}
		return strings.Join(parts, " & ")
	case "application/x-www-form-urlencoded":
		v, _ := url.ParseQuery(string(body))
		return v.Encode()
	}
	var v any
	if json.Unmarshal(body, &v) == nil {
		b, _ := json.Marshal(v) // maps come out with sorted keys
		return string(b)
	}
	return fmt.Sprintf("<%d bytes>", len(body))
}

// refTorrent is a small .torrent file (one file, one piece).
func refTorrent(t *testing.T) ([]byte, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "Film.2010.1080p.mkv")
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := bt.MakeTorrent(p, 16<<10, []string{"http://tracker.invalid/announce"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := bt.ParseTorrent(data)
	if err != nil {
		t.Fatal(err)
	}
	return data, m.HexHash()
}

// refRequests are the two additions of every reference: a .torrent file
// with the tag of the film and the label of the indexer, and a magnet.
func refRequests(data []byte, hash string) []AddRequest {
	return []AddRequest{
		{File: data, FileName: "Film.2010.1080p.torrent", Hash: hash, Tag: "cinearr-27205", Labels: []string{"private-indexer:Xthor"}},
		{Magnet: "magnet:?xt=urn:btih:" + hashA + "&dn=Film&tr=http%3A%2F%2Ftracker.invalid%2Fannounce", Hash: hashA, Tag: "cinearr-27205"},
	}
}

func TestAddReferences(t *testing.T) {
	data, hash := refTorrent(t)
	ctx := context.Background()
	for _, c := range []struct {
		kind    string
		handler http.Handler
		s       Settings
	}{
		{QBittorrent, refQBit(), Settings{Username: "u", Password: "p", Category: "cinearr", SavePath: "/data/torrents", Sequential: true, RatioLimit: 2, SeedingTimeLimit: 1440}},
		{Transmission, (&fakeTransmission{version: "4.0.5 (a6fe2a64aa)"}).handler(t), Settings{Username: "user", Password: "pass", Category: "cinearr", SavePath: "/data/torrents", RatioLimit: 2, SeedingTimeLimit: 1440}},
		{Deluge, refDeluge(), Settings{Password: "deluge", Category: "cinearr", SavePath: "/data/torrents", RatioLimit: 2}},
		{UTorrent, refUTorrent(), Settings{Username: "admin", Password: "secret", Category: "cinearr", RatioLimit: 2, SeedingTimeLimit: 1440}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			rc := &recorder{}
			srv := httptest.NewServer(rc.wrap(c.handler))
			defer srv.Close()
			s := c.s
			s.Kind, s.URL = c.kind, srv.URL
			cl := New(s)
			if _, err := cl.Test(ctx); err != nil {
				t.Fatal(err)
			}
			for _, r := range refRequests(data, hash) {
				if err := cl.Add(ctx, r); err != nil {
					t.Fatal(err)
				}
			}
			// the address of the fake server changes at each run
			got := strings.ReplaceAll(strings.Join(rc.reqs, "\n"), srv.URL, "http://client")
			compareRef(t, c.kind, got)
		})
	}
	t.Run(Builtin, func(t *testing.T) {
		dir := t.TempDir()
		e := bt.NewSession(filepath.Join(dir, "state"), func(string, ...any) {})
		defer e.Close()
		cl := NewBuiltin(e, Settings{Kind: Builtin, SavePath: filepath.Join(dir, "dl"), Sequential: true}, nil)
		r := refRequests(data, hash)[0]
		if err := cl.Add(ctx, r); err != nil {
			t.Fatal(err)
		}
		st, ok := e.Get(hash)
		if !ok {
			t.Fatal("not added")
		}
		saved, _ := os.ReadFile(filepath.Join(dir, "state", "state.json"))
		var list []map[string]any
		_ = json.Unmarshal(saved, &list)
		var keys []string
		for _, m := range list {
			for k := range m {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		got := fmt.Sprintf("savePath=%s labels=%v paused=%v sequential=%v done=%v state=%s\nstate.json keys: %s",
			strings.TrimPrefix(st.SavePath, dir), st.Labels, st.Paused, st.Sequential, st.Done, st.State, strings.Join(keys, " "))
		compareRef(t, Builtin, filepath.ToSlash(got))
	})
}

func compareRef(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", "requests", name+".txt")
	if *updateRefs {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(got+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// Windows may check the file out with CRLF line ends
	if strings.TrimRight(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n") != got {
		t.Errorf("requests of %s changed:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func refQBit() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x"})
			io.WriteString(w, "Ok.")
		case "/api/v2/app/version":
			io.WriteString(w, "v5.1.2")
		case "/api/v2/app/webapiVersion":
			io.WriteString(w, "2.11.4")
		case "/api/v2/torrents/categories":
			io.WriteString(w, `{}`)
		default:
			io.WriteString(w, "Ok.")
		}
	})
}

func refDeluge() http.Handler {
	connected := false
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
			ID     int    `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": v, "error": nil}) }
		switch req.Method {
		case "auth.login":
			http.SetCookie(w, &http.Cookie{Name: "_session_id", Value: "abc", Path: "/"})
			reply(true)
		case "web.connected":
			reply(connected)
		case "web.get_hosts":
			reply([]any{[]any{"host-1", "127.0.0.1", 58846, "localclient"}})
		case "web.connect":
			connected = true
			reply([]any{})
		case "system.listMethods":
			reply([]string{"daemon.get_version", "core.add_torrent_file", "core.add_torrent_magnet", "label.add", "label.get_labels", "label.set_torrent"})
		case "daemon.get_version":
			reply("2.1.1")
		case "label.get_labels":
			reply([]string{})
		case "core.add_torrent_file", "core.add_torrent_magnet":
			reply(strings.ToLower(hashA))
		default:
			reply(nil)
		}
	})
}

func refUTorrent() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gui/token.html" {
			http.SetCookie(w, &http.Cookie{Name: "GUID", Value: "g1", Path: "/"})
			io.WriteString(w, "<html><div id='token' style='display:none;'>TOK123</div></html>")
			return
		}
		io.WriteString(w, `{"build":46302,"settings":[],"torrents":[]}`)
	})
}
