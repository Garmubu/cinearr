package bt

import (
	"os"
	"path/filepath"
	"testing"

	"cinearr/internal/safefile"
)

// stateOf starts the client of the folder dir and returns it with its torrents.
func stateOf(t *testing.T, dir string) (*Session, []Status) {
	t.Helper()
	s := NewSession(dir, t.Logf)
	s.Configure(Config{Port: freePort(t), RatioLimit: -1})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	return s, s.List()
}

// addOne adds a torrent of its own to s.
func addOne(t *testing.T, s *Session, name string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(src, make([]byte, 20_000), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := MakeTorrent(src, 1<<14, []string{"http://127.0.0.1:1/announce"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTorrent(b, AddOptions{SavePath: t.TempDir(), Private: true}); err != nil {
		t.Fatal(err)
	}
}

// TestDamagedState: the torrents of a list that a power cut damaged come back from
// its previous version or, without one, from what can still be read of it.
func TestDamagedState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	s, _ := stateOf(t, dir)
	for _, name := range []string{"a.mkv", "b.mkv", "c.mkv"} {
		addOne(t, s, name)
	}
	s.Close()
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + safefile.Previous} {
		if fi, err := os.Stat(p); err != nil || os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", p, fi, err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.torrent"))
	for _, p := range files {
		_ = os.Chmod(p, 0o644) // written by an earlier version
	}

	damages := map[string][]byte{"emptied": nil, "cut": whole[:len(whole)/2], "zeros": make([]byte, len(whole))}
	for name, content := range damages {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			s, list := stateOf(t, dir)
			defer s.Close()
			if r := s.Recovered(); len(list) != 3 || r == nil || !r.Previous || r.Aside == "" {
				t.Errorf("%d torrents, %+v", len(list), r)
			}
		})
	}
	for _, p := range files {
		if fi, err := os.Stat(p); err != nil || os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", p, fi, err)
		}
	}

	for name, kept := range map[string]int{"emptied": 0, "cut": 1, "zeros": 0} {
		t.Run(name+", alone", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			if err := os.WriteFile(path, damages[name], 0o600); err != nil {
				t.Fatal(err)
			}
			s, list := stateOf(t, dir)
			if r := s.Recovered(); len(list) != kept || r == nil || r.Previous || r.Kept != kept || (r.Aside != "") != (kept > 0) {
				t.Errorf("%d torrents, %+v", len(list), r)
			}
			s.save()
			s.Close()
			b, _ := os.ReadFile(path)
			if (kept == 0) != (string(b) == string(damages[name])) {
				t.Errorf("the list became %q", b)
			}
			// replaced by a list that has a torrent, once set aside
			s, _ = stateOf(t, dir)
			defer s.Close()
			addOne(t, s, "d.mkv")
			s.save()
			aside, _ := filepath.Glob(path + safefile.Aside + "*")
			if len(aside) != 1 {
				t.Fatalf("set aside: %v", aside)
			}
			if b, _ := os.ReadFile(aside[0]); string(b) != string(damages[name]) {
				t.Errorf("set aside: %q", b)
			}
			again, list := stateOf(t, dir)
			defer again.Close()
			if len(list) != kept+1 {
				t.Errorf("%d torrents", len(list))
			}
		})
	}
}
