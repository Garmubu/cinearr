package safefile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// names lists the files of the folder, the dates of those set aside removed.
func names(t *testing.T, dir string) (list []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		n, _, aside := strings.Cut(e.Name(), Aside)
		if aside {
			n += Aside
		}
		list = append(list, n)
	}
	return list
}

// writeAll writes each content in the file f as if they were hours apart.
func writeAll(t *testing.T, f *File, contents ...string) {
	t.Helper()
	for _, c := range contents {
		f.flushed = time.Time{}
		if err := f.Write([]byte(c)); err != nil {
			t.Fatal(err)
		}
	}
}

// each runs fn on a disk with hard links and on one without.
func each(t *testing.T, fn func(t *testing.T, path string)) {
	t.Helper()
	for _, links := range []bool{true, false} {
		t.Run(map[bool]string{true: "hard links", false: "copies"}[links], func(t *testing.T) {
			if !links {
				link = func(string, string) error { return errors.New("no hard links") }
				defer func() { link = os.Link }()
			}
			fn(t, filepath.Join(t.TempDir(), "list.json"))
		})
	}
}

// damages are what a cut, or a disk, makes of the content of a file.
var damages = map[string]func(string) string{
	"emptied":  func(string) string { return "" },
	"cut":      func(s string) string { return s[:len(s)/2] },
	"zeros":    func(s string) string { return strings.Repeat("\x00", len(s)) },
	"replaced": func(s string) string { return strings.Repeat("\xff", len(s)) },
}

func TestWrite(t *testing.T) {
	each(t, func(t *testing.T, path string) {
		f := New(path)
		writeAll(t, f, "[1]", "[2]", "[3]")
		if a, b := read(t, path), read(t, path+Previous); a != "[3]" || b != "[2]" {
			t.Errorf("%s, previous version %s", a, b)
		}
		if got := names(t, filepath.Dir(path)); !slices.Equal(got, []string{"list.json", "list.json.bak"}) {
			t.Errorf("files: %v", got)
		}
		for _, p := range []string{path, path + Previous} {
			if fi, err := os.Stat(p); err != nil || os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
				t.Errorf("%s: %v %v", p, fi.Mode(), err)
			}
		}
	})
}

// TestDamaged: the previous version of a damaged file takes its place, and the
// damaged one is kept.
func TestDamaged(t *testing.T) {
	for name, damage := range damages {
		t.Run(name, func(t *testing.T) {
			each(t, func(t *testing.T, path string) {
				writeAll(t, New(path), "[1]", "[1,2]", "[1,2,3]")
				broken := damage("[1,2,3]")
				if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
					t.Fatal(err)
				}
				f := New(path)
				list, r, err := ReadList[int](f)
				if err != nil || !slices.Equal(list, []int{1, 2}) {
					t.Fatalf("%v, %v", list, err)
				}
				if r == nil || !r.Previous || r.File != "list.json" || r.Err == "" || !strings.HasPrefix(r.Aside, "list.json"+Aside) {
					t.Fatalf("%+v", r)
				}
				if got := read(t, filepath.Join(filepath.Dir(path), r.Aside)); got != broken {
					t.Errorf("set aside: %q", got)
				}
				// at the next start, all is well
				if list, r, err := ReadList[int](New(path)); err != nil || r != nil || len(list) != 2 {
					t.Errorf("then %v, %+v, %v", list, r, err)
				}
				writeAll(t, f, "[4]")
				if a, b := read(t, path), read(t, path+Previous); a != "[4]" || b != "[1,2]" {
					t.Errorf("%s, previous version %s", a, b)
				}
			})
		})
	}
}

// TestDamagedAlone: without a previous version, the caller has the entries before
// the damage, and the file is only replaced once it was set aside.
func TestDamagedAlone(t *testing.T) {
	each(t, func(t *testing.T, path string) {
		const broken = `[{"a":1},{"a":2},{"a":`
		if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		f := New(path)
		list, r, err := ReadList[map[string]int](f)
		if err == nil || r == nil || r.Previous || r.Kept != 2 || len(list) != 2 || r.Aside != "" || !f.Damaged() {
			t.Fatalf("%v, %+v, %v", list, r, err)
		}
		if got := read(t, path); got != broken {
			t.Fatalf("the file became %q", got)
		}
		writeAll(t, f, `[{"a":3}]`)
		if got := names(t, filepath.Dir(path)); !slices.Equal(got, []string{"list.json", "list.json.unreadable-"}) {
			t.Errorf("files: %v", got)
		}
		aside, _ := filepath.Glob(path + Aside + "*")
		if len(aside) != 1 || read(t, aside[0]) != broken {
			t.Errorf("set aside: %v", aside)
		}
		writeAll(t, f, `[]`)
		if got := read(t, path+Previous); got != `[{"a":3}]` {
			t.Errorf("previous version: %s", got)
		}
	})
}

// TestBothDamaged: the best of the two versions is kept.
func TestBothDamaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	_ = os.WriteFile(path, nil, 0o600)
	_ = os.WriteFile(path+Previous, []byte("[1,2,3"), 0o600)
	if list, r, err := ReadList[int](New(path)); err == nil || r.Previous || !slices.Equal(list, []int{1, 2, 3}) {
		t.Errorf("%v, %+v, %v", list, r, err)
	}
}

// TestBurst: in a burst of writes, the previous version kept is the last one that
// waited for the disk, whatever becomes of those after it.
func TestBurst(t *testing.T) {
	each(t, func(t *testing.T, path string) {
		f := New(path)
		writeAll(t, f, "[1]", "[2]")
		for _, c := range []string{"[3]", "[4]", "[5]"} {
			if err := f.Write([]byte(c)); err != nil {
				t.Fatal(err)
			}
			if a, b := read(t, path), read(t, path+Previous); a != c || b != "[2]" {
				t.Fatalf("%s, previous version %s", a, b)
			}
		}
		writeAll(t, f, "[6]")
		if b := read(t, path+Previous); b != "[2]" {
			t.Errorf("the previous version is %s, which did not wait for the disk", b)
		}
		writeAll(t, f, "[7]")
		if b := read(t, path+Previous); b != "[6]" {
			t.Errorf("previous version %s", b)
		}
	})
}

// TestWriteBoth: nothing is left of the content before.
func TestWriteBoth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	f := New(path)
	writeAll(t, f, "[1]", "[2]")
	if err := f.WriteBoth([]byte("[3]")); err != nil {
		t.Fatal(err)
	}
	if a, b := read(t, path), read(t, path+Previous); a != "[3]" || b != "[3]" {
		t.Errorf("%s, previous version %s", a, b)
	}
}

// TestEarlierVersion: a file that has no previous version yet gets one when it is
// read, and one readable by others no longer is.
func TestEarlierVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.json")
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	f := New(path)
	if r, err := ReadJSON(f, &v); r != nil || err != nil || v["a"] != 1 {
		t.Fatalf("%v, %+v, %v", v, r, err)
	}
	if got := read(t, path+Previous); got != `{"a":1}` {
		t.Errorf("previous version: %s", got)
	}
	writeAll(t, f, `{"a":2}`)
	for _, p := range []string{path, path + Previous} {
		if fi, err := os.Stat(p); err != nil || os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", p, fi.Mode(), err)
		}
	}
	// what cannot be read changes nothing
	_ = os.WriteFile(path, []byte(`{"a":"text"}`), 0o600)
	_ = os.WriteFile(path+Previous, nil, 0o600)
	if r, err := ReadJSON(New(path), &v); r == nil || err == nil || v["a"] != 1 {
		t.Errorf("%v, %+v, %v", v, r, err)
	}
}

func TestMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.json")
	var v any
	if r, err := ReadJSON(New(path), &v); r != nil || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%+v, %v", r, err)
	}
	if got := names(t, filepath.Dir(path)); len(got) != 0 {
		t.Errorf("files: %v", got)
	}
}

// TestNotReplaced: a file that can neither be read nor set aside is left as it is.
func TestNotReplaced(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("an administrator has every right (and Windows has others)")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "list.json")
	if err := os.WriteFile(path, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := New(path)
	if _, _, err := ReadList[json.RawMessage](f); err == nil {
		t.Fatal("no error")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := f.Write([]byte("[]")); err == nil || f.SetAside() != "" || !f.Damaged() {
		t.Errorf("%v", err)
	}
	if got := read(t, path); got != "damaged" {
		t.Errorf("the file became %q", got)
	}
}

func TestCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	for _, c := range []string{"1", "2"} {
		if err := Write(path, []byte(c)); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(t, filepath.Dir(path)); read(t, path) != "2" || !slices.Equal(got, []string{"cache.json"}) {
		t.Errorf("files: %v", got)
	}
	if err := Write(filepath.Join(path, "not a folder"), nil); err == nil {
		t.Error("no error")
	}
}
