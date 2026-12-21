package dlclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cinearr/internal/bt"
)

func fastChecks(t *testing.T) {
	oldPoll, oldStart := pollEvery, checkStart
	pollEvery, checkStart = 5*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { pollEvery, checkStart = oldPoll, oldStart })
}

// seedSim is the state of a torrent in a fake client: absent, added
// paused, checking (for a few polls), then checked with its progress.
type seedSim struct {
	mu       sync.Mutex
	present  bool
	checks   int     // polls left while checking
	progress float64 // after the check
	checked  bool
	started  bool
	removed  bool
	withData bool // removed with its data: must never happen
	calls    []string
	existing bool // a torrent of the user with this hash, before anything
}

func (s *seedSim) call(name string) {
	s.mu.Lock()
	s.calls = append(s.calls, name)
	s.mu.Unlock()
}

// state answers a poll: "checking" while the check runs, then "done".
func (s *seedSim) state() (present bool, checking bool, progress float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.existing {
		return true, false, 1
	}
	if !s.present {
		return false, false, 0
	}
	if s.checked && s.checks > 0 {
		s.checks--
		return true, true, 0.3
	}
	if s.checked {
		return true, false, s.progress
	}
	return true, false, 0
}

func qbitSeedServer(t *testing.T, sim *seedSim) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		sim.call(r.URL.Path)
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x"})
			io.WriteString(w, "Ok.")
		case "/api/v2/app/version":
			io.WriteString(w, "v5.1.2")
		case "/api/v2/app/webapiVersion":
			io.WriteString(w, "2.11.4")
		case "/api/v2/torrents/categories":
			io.WriteString(w, `{"cinearr":{}}`)
		case "/api/v2/torrents/add":
			if r.FormValue("stopped") != "true" || r.FormValue("savepath") != "/data/torrents" || r.FormValue("category") != SeedLabel ||
				r.FormValue("autoTMM") != "false" || r.FormValue("sequentialDownload") != "" || r.FormValue("tags") != "private-indexer:Xthor" {
				t.Errorf("add form: %v", r.MultipartForm.Value)
			}
			sim.mu.Lock()
			sim.present = true
			sim.mu.Unlock()
			io.WriteString(w, "Ok.")
		case "/api/v2/torrents/recheck":
			sim.mu.Lock()
			sim.checked = true
			sim.mu.Unlock()
			io.WriteString(w, "Ok.")
		case "/api/v2/torrents/start":
			sim.mu.Lock()
			sim.started = true
			sim.mu.Unlock()
		case "/api/v2/torrents/delete":
			sim.mu.Lock()
			sim.removed, sim.present = true, false
			sim.withData = sim.withData || r.FormValue("deleteFiles") != "false"
			sim.mu.Unlock()
		case "/api/v2/torrents/info":
			present, checking, progress := sim.state()
			if !present {
				io.WriteString(w, `[]`)
				return
			}
			state := "stoppedDL"
			switch {
			case checking:
				state = "checkingDL"
			case progress >= 1:
				state = "stoppedUP"
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"hash": strings.ToLower(hashA), "name": "Film", "state": state, "progress": progress, "size": 1000}})
		default:
			io.WriteString(w, "Ok.")
		}
	}))
}

// qBittorrent: added stopped over the folder, checked, started when
// complete; removed without its data otherwise; a torrent already there
// is never touched.
func TestSeedQBittorrent(t *testing.T) {
	fastChecks(t)
	ctx := context.Background()
	req := SeedRequest{File: []byte("d4:infod4:name1:xee"), FileName: "x.torrent", Hash: hashA, SavePath: "/data/torrents", Labels: []string{"private-indexer:Xthor"}}
	for _, c := range []struct {
		name     string
		sim      *seedSim
		err      error
		started  bool
		removed  bool
		category bool
	}{
		{name: "complete", sim: &seedSim{checks: 3, progress: 1}, started: true, category: true},
		{name: "fast check", sim: &seedSim{checks: 0, progress: 1}, started: true, category: true},
		{name: "different data", sim: &seedSim{checks: 2, progress: 0.98}, err: ErrIncomplete, removed: true, category: true},
		{name: "already there", sim: &seedSim{existing: true}, err: ErrAlreadyThere},
	} {
		t.Run(c.name, func(t *testing.T) {
			sim := c.sim
			srv := qbitSeedServer(t, sim)
			defer srv.Close()
			cl := New(Settings{Kind: QBittorrent, URL: srv.URL, Username: "u", Password: "p", Category: "cinearr", SavePath: "/dl", Sequential: true})
			err := cl.(Seeder).SeedExisting(ctx, req)
			if !errors.Is(err, c.err) || (c.err == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if sim.started != c.started || sim.removed != c.removed || sim.withData {
				t.Errorf("started %v removed %v with data %v", sim.started, sim.removed, sim.withData)
			}
			calls := strings.Join(sim.calls, " ")
			if strings.Contains(calls, "createCategory") != c.category {
				t.Errorf("calls %s", calls)
			}
			if errors.Is(c.err, ErrAlreadyThere) && strings.Contains(calls, "torrents/add") {
				t.Error("added over a torrent already there")
			}
		})
	}
}

// Transmission and Deluge follow the same steps with their own calls.
func TestSeedTransmissionDeluge(t *testing.T) {
	fastChecks(t)
	ctx := context.Background()
	req := SeedRequest{File: []byte("d4:infod4:name1:xee"), FileName: "x.torrent", Hash: hashA, SavePath: "/data/torrents", Labels: []string{"private-indexer:Xthor"}}
	for _, progress := range []float64{1, 0.5} {
		sim := &seedSim{checks: 2, progress: progress}
		var added map[string]any
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Transmission-Session-Id") != "sid" {
				w.Header().Set("X-Transmission-Session-Id", "sid")
				w.WriteHeader(http.StatusConflict)
				return
			}
			var q struct {
				Method    string         `json:"method"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			sim.call(q.Method)
			reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": v}) }
			sim.mu.Lock()
			switch q.Method {
			case "torrent-add":
				added, sim.present = q.Arguments, true
			case "torrent-verify":
				sim.checked = true
			case "torrent-start":
				sim.started = true
			case "torrent-remove":
				sim.removed, sim.present = true, false
				sim.withData = sim.withData || q.Arguments["delete-local-data"] != false
			}
			sim.mu.Unlock()
			switch q.Method {
			case "session-get":
				reply(map[string]any{"version": "4.0.5", "rpc-version": 17, "download-dir": "/dl"})
			case "torrent-get":
				present, checking, p := sim.state()
				if !present {
					reply(map[string]any{"torrents": []any{}})
					return
				}
				status := 0
				if checking {
					status = 2
				}
				reply(map[string]any{"torrents": []any{map[string]any{"hashString": strings.ToLower(hashA), "name": "Film", "totalSize": 1000,
					"leftUntilDone": int((1 - p) * 1000), "percentDone": p, "status": status}}})
			default:
				reply(map[string]any{})
			}
		}))
		cl := New(Settings{Kind: Transmission, URL: ts.URL, Category: "cinearr", RatioLimit: 2})
		err := cl.(Seeder).SeedExisting(ctx, req)
		ts.Close()
		if progress == 1 && (err != nil || !sim.started || sim.removed) || progress < 1 && (!errors.Is(err, ErrIncomplete) || sim.started || !sim.removed) || sim.withData {
			t.Fatalf("Transmission %v: err %v, %+v", progress, err, sim)
		}
		if added["paused"] != true || added["download-dir"] != "/data/torrents" {
			t.Errorf("Transmission add: %v", added)
		}
		if b, _ := json.Marshal(added["labels"]); string(b) != `["cinearr-cross-seed","private-indexer:Xthor"]` {
			t.Errorf("labels %s", b)
		}
		if calls := strings.Join(sim.calls, " "); !strings.Contains(calls, "torrent-add torrent-set torrent-verify") {
			t.Errorf("calls %s", calls)
		}
	}

	for _, progress := range []float64{1, 0.5} {
		sim := &seedSim{checks: 2, progress: progress}
		var opts map[string]any
		ds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				Method string `json:"method"`
				Params []any  `json:"params"`
				ID     int    `json:"id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			sim.call(q.Method)
			reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"id": q.ID, "result": v, "error": nil}) }
			sim.mu.Lock()
			switch q.Method {
			case "core.add_torrent_file":
				opts, sim.present = q.Params[2].(map[string]any), true
			case "core.force_recheck":
				sim.checked = true
			case "core.resume_torrent":
				sim.started = true
			case "core.remove_torrent":
				sim.removed, sim.present = true, false
				sim.withData = sim.withData || q.Params[1] != false
			}
			sim.mu.Unlock()
			switch q.Method {
			case "auth.login":
				http.SetCookie(w, &http.Cookie{Name: "_session_id", Value: "abc", Path: "/"})
				reply(true)
			case "web.connected":
				reply(true)
			case "system.listMethods":
				reply([]string{"daemon.get_version", "label.add", "label.get_labels", "label.set_torrent"})
			case "label.get_labels":
				reply([]string{"cinearr"})
			case "core.get_torrents_status":
				present, checking, p := sim.state()
				if !present {
					reply(map[string]any{})
					return
				}
				state := "Paused"
				if checking {
					state = "Checking"
				}
				reply(map[string]any{strings.ToLower(hashA): map[string]any{"hash": strings.ToLower(hashA), "name": "Film", "state": state,
					"progress": p * 100, "total_size": 1000, "is_finished": p >= 1}})
			default:
				reply(nil)
			}
		}))
		cl := New(Settings{Kind: Deluge, URL: ds.URL, Password: "deluge", Category: "cinearr", SavePath: "/dl"})
		err := cl.(Seeder).SeedExisting(ctx, req)
		ds.Close()
		if progress == 1 && (err != nil || !sim.started || sim.removed) || progress < 1 && (!errors.Is(err, ErrIncomplete) || sim.started || !sim.removed) || sim.withData {
			t.Fatalf("Deluge %v: err %v, %+v", progress, err, sim)
		}
		if opts["add_paused"] != true || opts["download_location"] != "/data/torrents" {
			t.Errorf("Deluge add: %v", opts)
		}
		if calls := strings.Join(sim.calls, " "); !strings.Contains(calls, "label.add label.set_torrent") || !strings.Contains(calls, "core.force_recheck") {
			t.Errorf("calls %s", calls)
		}
	}
}

// µTorrent cannot cross-seed; the integrated client adds only complete
// data, at once, and refuses the rest without adding anything.
func TestSeedOthers(t *testing.T) {
	if CanSeed(New(Settings{Kind: UTorrent})) {
		t.Error("µTorrent offered for the cross-seed")
	}
	for _, k := range []string{QBittorrent, Transmission, Deluge} {
		if !CanSeed(New(Settings{Kind: k})) {
			t.Errorf("%s cannot cross-seed", k)
		}
	}
	dir := t.TempDir()
	data, hash := refTorrent(t)
	e := bt.NewSession(filepath.Join(dir, "state"), func(string, ...any) {})
	defer e.Close()
	cl := NewBuiltin(e, Settings{Kind: Builtin, SavePath: filepath.Join(dir, "dl")}, nil)
	req := SeedRequest{File: data, FileName: "x.torrent", Hash: hash, SavePath: filepath.Join(dir, "other"), Labels: []string{"cross-seed"}}
	if err := cl.(Seeder).SeedExisting(context.Background(), req); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("no data: %v", err)
	}
	if _, ok := e.Get(hash); ok {
		t.Fatal("added without its data")
	}
	os.MkdirAll(req.SavePath, 0o755)
	os.WriteFile(filepath.Join(req.SavePath, "Film.2010.1080p.mkv"), []byte(strings.Repeat("x", 5000)), 0o644)
	if err := cl.(Seeder).SeedExisting(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if st, ok := e.Get(hash); !ok || !st.Done || !st.SeedOnly {
		t.Fatalf("status %+v", st)
	}
	if err := cl.(Seeder).SeedExisting(context.Background(), req); !errors.Is(err, ErrAlreadyThere) {
		t.Fatalf("again: %v", err)
	}
}
