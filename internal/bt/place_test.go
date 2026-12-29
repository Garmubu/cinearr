package bt

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// sharedTorrent is a torrent shared by a seed of the test.
type sharedTorrent struct {
	hash, link string
	data       []byte            // the .torrent
	files      map[string][]byte // by path, with the name of the torrent
}

// share makes a torrent of files and seeds it from a folder of its own.
func share(t *testing.T, seed *Session, tr *fakeTracker, name string, files map[string][]byte, pieceLength int64) sharedTorrent {
	t.Helper()
	dir := t.TempDir()
	x := sharedTorrent{files: map[string][]byte{}}
	for p, b := range files {
		p = filepath.Join(name, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), b, 0o644); err != nil {
			t.Fatal(err)
		}
		x.files[p] = b
	}
	var err error
	if x.data, err = MakeTorrent(filepath.Join(dir, name), pieceLength, []string{tr.url()}); err != nil {
		t.Fatal(err)
	}
	if x.hash, err = seed.AddTorrent(x.data, AddOptions{SavePath: dir}); err != nil {
		t.Fatal(err)
	}
	x.link = "magnet:?xt=urn:btih:" + x.hash + "&dn=x&tr=" + url.QueryEscape(tr.url())
	waitFor(t, "seed", func() bool { st, _ := seed.Get(x.hash); return st.State == StateSeeding })
	return x
}

func noise(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// intact checks that the files of x, saved in dir, are the ones shared.
func intact(t *testing.T, x sharedTorrent, dir string) {
	t.Helper()
	for p, want := range x.files {
		if got, err := os.ReadFile(filepath.Join(dir, p)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s in %s: %v, %d bytes", p, dir, err, len(got))
		}
	}
}

func finished(t *testing.T, s *Session, x sharedTorrent) Status {
	t.Helper()
	waitFor(t, "download of "+x.hash[:8], func() bool { st, _ := s.Get(x.hash); return st.Done && st.State == StateSeeding })
	st, _ := s.Get(x.hash)
	return st
}

// linked gives every file of x another name, in the library.
func linked(t *testing.T, x sharedTorrent, dir string) (library string) {
	t.Helper()
	library = t.TempDir()
	for p := range x.files {
		to := filepath.Join(library, p)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(filepath.Join(dir, p), to); err != nil {
			t.Fatal(err)
		}
	}
	return library
}

// TestSameNames: two torrents whose files have the same names each keep their
// own, whether they hold a file or a folder, and come from a .torrent or a
// magnet link. The first one goes on seeding, and removing one leaves the other.
func TestSameNames(t *testing.T) {
	tr := newTracker(t)
	seed := newSession(t, Config{})
	single := func(n int) map[string][]byte { return map[string][]byte{"": noise(n)} }
	folder := func(n int, own string) map[string][]byte {
		return map[string][]byte{"Film.mkv": noise(n), own: noise(5000), "Subs/" + own: noise(100)}
	}
	for _, c := range []struct {
		name          string
		first, second map[string][]byte
		magnet        bool
	}{
		{"Film.mkv", single(300_000), single(400_000), false},
		{"Magnet.mkv", single(400_000), single(300_000), true},
		{"Film (2001)", folder(300_000, "a.nfo"), folder(300_000, "b.nfo"), false}, // one file in common
		{"Magnet (2001)", folder(300_000, "a.nfo"), folder(200_000, "b.nfo"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := share(t, seed, tr, c.name, c.first, 32<<10), share(t, seed, tr, c.name, c.second, 32<<10)
			s, dest := newSession(t, Config{}), t.TempDir()
			add := func(x sharedTorrent) {
				t.Helper()
				var err error
				if c.magnet {
					_, err = s.AddMagnet(x.link, AddOptions{SavePath: dest})
				} else {
					_, err = s.AddTorrent(x.data, AddOptions{SavePath: dest})
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			add(a)
			if st := finished(t, s, a); st.SavePath != dest || st.ContentPath != filepath.Join(dest, c.name) {
				t.Errorf("the first one: %+v", st)
			}
			library := linked(t, a, dest)
			add(b)
			st := finished(t, s, b)
			own := filepath.Join(dest, strings.ToLower(b.hash[:8]))
			if st.SavePath != own || st.ContentPath != filepath.Join(own, c.name) {
				t.Errorf("the second one: %+v", st)
			}
			intact(t, b, own)
			intact(t, a, dest)
			intact(t, a, library)
			if st, _ := s.Get(a.hash); st.State != StateSeeding {
				t.Errorf("the first one stopped: %+v", st)
			}

			// one removed with its files, then the other
			if err := s.Remove(b.hash, true, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(own); !os.IsNotExist(err) {
				t.Errorf("its folder is left: %v", err)
			}
			intact(t, a, dest)
			add(b)
			finished(t, s, b)
			if err := s.Remove(a.hash, true, nil); err != nil {
				t.Fatal(err)
			}
			intact(t, b, own)
			intact(t, a, library)
			if _, err := os.Stat(filepath.Join(dest, c.name)); !os.IsNotExist(err) {
				t.Errorf("the first one is left: %v", err)
			}
		})
	}
}

// TestSameNameRestart: stopped during its download, the second torrent goes on
// in its folder with the pieces it had, also when it is added again.
func TestSameNameRestart(t *testing.T) {
	tr := newTracker(t)
	seed := newSession(t, Config{})
	a := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(100_000)}, 32<<10)
	b := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(3_000_000)}, 32<<10)
	data, dest := t.TempDir(), t.TempDir()
	open := func(limit int64) *Session {
		s := NewSession(data, t.Logf)
		s.Configure(Config{Port: freePort(t), RatioLimit: -1, DownLimit: limit})
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
		return s
	}
	s := open(600_000)
	for _, x := range []sharedTorrent{a, b} {
		if _, err := s.AddTorrent(x.data, AddOptions{SavePath: dest}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "half of the second", func() bool { st, _ := s.Get(b.hash); return st.Progress > 0.4 })
	s.Close()
	own := filepath.Join(dest, strings.ToLower(b.hash[:8]))
	s = open(0)
	if st, _ := s.Get(b.hash); st.SavePath != own || st.Progress < 0.4 {
		t.Errorf("after the restart: %+v", st)
	}
	if st := finished(t, s, b); st.SavePath != own || st.Downloaded > 3_400_000 {
		t.Errorf("not taken back where it was: %+v", st)
	}
	intact(t, a, dest)
	intact(t, b, own)

	// removed without its files, then added again: they are used, even when
	// nothing else has their name any more
	for _, x := range []sharedTorrent{b, a} {
		if err := s.Remove(x.hash, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddTorrent(b.data, AddOptions{SavePath: dest}); err != nil {
		t.Fatal(err)
	}
	if st := finished(t, s, b); st.SavePath != own || st.Downloaded > 0 {
		t.Errorf("added again: %+v", st)
	}
	s.Close()
}

// TestFilesOfTheLibrary: a file of the library, or one that has another name
// on the disk, is not written, though no torrent claims it any more; a torrent
// added again finds its own files there.
func TestFilesOfTheLibrary(t *testing.T) {
	tr := newTracker(t)
	seed := newSession(t, Config{})
	a := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(200_000)}, 32<<10)
	b := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(200_000)}, 32<<10)
	s := newSession(t, Config{})
	dest, films := t.TempDir(), t.TempDir()
	add := func(x sharedTorrent, dir string) Status {
		t.Helper()
		if _, err := s.AddTorrent(x.data, AddOptions{SavePath: dir}); err != nil {
			t.Fatal(err)
		}
		return finished(t, s, x)
	}
	add(a, dest)
	library := linked(t, a, dest)
	if err := s.Remove(a.hash, false, nil); err != nil {
		t.Fatal(err)
	}
	if st := add(b, dest); st.SavePath == dest {
		t.Errorf("written in the file of the library: %+v", st)
	}
	intact(t, a, library)
	if st := add(a, dest); st.SavePath != dest || st.Downloaded > 0 {
		t.Errorf("its own files not taken back: %+v", st)
	}
	intact(t, a, library)

	// a library in the download folder, without hard links
	if err := os.WriteFile(filepath.Join(films, "Film.mkv"), a.files["Film.mkv"], 0o644); err != nil {
		t.Fatal(err)
	}
	s.Protected = func(p, dir string) bool { return dir == films && p == filepath.Join(films, "Film.mkv") }
	_ = s.Remove(b.hash, true, nil)
	if st := add(b, films); st.SavePath == films {
		t.Errorf("written over a film: %+v", st)
	}
	intact(t, a, films)
}

// TestSameFiles: the same files on two sites are shared by both torrents:
// nothing is downloaded again, and they leave with the last one.
func TestSameFiles(t *testing.T) {
	tr := newTracker(t)
	seed := newSession(t, Config{})
	files := map[string][]byte{"Film.mkv": noise(200_000), "Film.nfo": noise(300)}
	a, b := share(t, seed, tr, "Film", files, 32<<10), share(t, seed, tr, "Film", files, 16<<10)
	s, dest := newSession(t, Config{}), t.TempDir()
	for _, x := range []sharedTorrent{a, b} {
		if _, err := s.AddTorrent(x.data, AddOptions{SavePath: dest}); err != nil {
			t.Fatal(err)
		}
		if st := finished(t, s, x); st.SavePath != dest || x.hash == b.hash && st.Downloaded > 0 {
			t.Errorf("%+v", st)
		}
	}
	if err := s.Remove(a.hash, true, nil); err != nil {
		t.Fatal(err)
	}
	intact(t, b, dest)
	if err := s.Remove(b.hash, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "Film")); !os.IsNotExist(err) {
		t.Errorf("left: %v", err)
	}
}

// TestOlderStatePlace: the torrents started by an older version stay where
// they are, those that wait choose their folder when they start.
func TestOlderStatePlace(t *testing.T) {
	tr := newTracker(t)
	seed := newSession(t, Config{})
	a := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(100_000)}, 32<<10)
	b := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(100_000)}, 32<<10)
	c := share(t, seed, tr, "Film.mkv", map[string][]byte{"": noise(100_000)}, 32<<10)
	data, dest := t.TempDir(), t.TempDir()
	var old []map[string]any
	for i, x := range []sharedTorrent{a, b, c} {
		if err := os.WriteFile(filepath.Join(data, x.hash+".torrent"), x.data, 0o644); err != nil {
			t.Fatal(err)
		}
		v := map[string]any{"hash": x.hash, "name": "Film.mkv", "savePath": dest, "order": i, "added": "2026-12-01T10:00:00Z", "paused": true}
		if i < 2 {
			v["have"] = make([]byte, 1) // both started: the same file already
		}
		old = append(old, v)
	}
	raw, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(data, "state.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewSession(data, t.Logf)
	s.Configure(Config{Port: freePort(t), RatioLimit: -1})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, x := range []sharedTorrent{b, c} {
		if err := s.Resume(x.hash); err != nil {
			t.Fatal(err)
		}
		if st := finished(t, s, x); (st.SavePath == dest) != (i == 0) {
			t.Errorf("%d: %+v", i, st)
		}
	}
	intact(t, b, dest)
}

func TestCollide(t *testing.T) {
	dir := t.TempDir()
	at := func(names ...string) (out []string) {
		for _, n := range names {
			out = append(out, filepath.Join(dir, filepath.FromSlash(n)))
		}
		return out
	}
	for _, c := range []struct {
		a, b []string
		want bool
	}{
		{at("x/a", "x/b"), at("x/c", "x/d/a"), false},
		{at("x/a", "x/b"), at("x/c", "x/b"), true},
		{at("x/a"), at("x/a/b"), true}, // a file where the other has a folder
		{at("x/a/b"), at("x/a"), true},
		{at("x/A"), at("x/a"), runtime.GOOS != "linux"},
	} {
		if got := collide(c.a, c.b); got != c.want {
			t.Errorf("%v %v: %v", c.a, c.b, got)
		}
	}
	if !within(at("x/a")[0], at("x")[0]) || within(at("xa")[0], at("x")[0]) {
		t.Error("within")
	}
}
