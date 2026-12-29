// Package safefile writes the data files so that a power cut does not lose them.
//
// The new content is on the disk before it takes the place of the old one: after
// a cut, a file is the old one or the new one. A disk may still fail, or not have
// written what it said: the important files (File) keep their previous version,
// which is read again when the current one is damaged.
package safefile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Previous ends the name of the previous version of a file.
const Previous = ".bak"

// Aside begins the end of the name of a damaged file that was set aside, before
// its date.
const Aside = ".unreadable-"

// Write replaces the file path without keeping its previous version: a cache.
func Write(path string, data []byte) error {
	tmp, err := prepare(path, data, true)
	if err != nil {
		return err
	}
	return rename(tmp, path)
}

// flushEvery spaces the writes that wait for the disk: in a burst of them (the
// scan of a large library changes thousands of films in a row), the others do
// not wait. The previous version kept is always one that did.
const flushEvery = time.Second

// File is an important data file.
type File struct {
	path string

	mu      sync.Mutex
	flushed time.Time // last write that waited for the disk
	damaged bool      // the file could not be read and is still in place
	discard bool      // the file is not to become the previous version: damaged, or written without waiting
}

// New gives the file path, which may not exist yet.
func New(path string) *File { return &File{path: path} }

// Write replaces the content of the file and keeps the previous one. A file that
// could not be read is set aside before: its content is never lost.
func (f *File) Write(data []byte) error { return f.write(data, false) }

// WriteBoth is Write for a change that nothing may undo, such as a new password:
// the previous version is replaced too.
func (f *File) WriteBoth(data []byte) error { return f.write(data, true) }

func (f *File) write(data []byte, both bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.damaged && f.setAside() == "" {
		return fmt.Errorf("%s could not be read: it is not replaced", f.path)
	}
	flush := both || time.Since(f.flushed) >= flushEvery
	tmp, err := prepare(f.path, data, flush)
	if err != nil {
		return err
	}
	if !f.discard && !both {
		_ = duplicate(f.path, f.path+Previous) // a new file has none
	}
	if err := rename(tmp, f.path); err != nil {
		return err
	}
	f.discard = !flush
	if flush {
		f.flushed = time.Now()
	}
	if both {
		return Write(f.path+Previous, data)
	}
	return nil
}

// Recovery tells what became of a file that could not be read.
type Recovery struct {
	File     string // its name
	Err      string // why it could not be read
	Previous bool   // its previous version took its place
	Kept     int    // without one, the entries of a list that could still be read
	Aside    string // the name of the damaged file, set aside in the same folder ("" when it was not)
}

// Read gives the content of the file to decode, which returns an error when it
// makes no sense: the previous version is then decoded instead and takes the
// place of the damaged file, which is set aside. When there is none, the error
// comes with a Recovery and nothing changes: the caller decides. The error of a
// file that does not exist is os.ErrNotExist.
func (f *File) Read(decode func([]byte) error) (*Recovery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		err = decode(b)
	}
	if err == nil {
		if _, none := os.Stat(f.path + Previous); none != nil {
			_ = Write(f.path+Previous, b) // the file of an earlier version
		}
		return nil, nil
	}
	f.damaged = true
	r := &Recovery{File: filepath.Base(f.path), Err: err.Error()}
	b, problem := os.ReadFile(f.path + Previous)
	if problem == nil {
		problem = decode(b)
	}
	if problem != nil {
		return r, err
	}
	r.Previous = true
	if r.Aside = f.setAside(); r.Aside != "" && Write(f.path, b) == nil {
		f.discard = false
	}
	return r, nil
}

// ReadJSON reads the file f into v, left as it is when it cannot be read.
func ReadJSON[T any](f *File, v *T) (*Recovery, error) {
	return f.Read(func(b []byte) error {
		var x T
		if err := json.Unmarshal(b, &x); err != nil {
			return err
		}
		*v = x
		return nil
	})
}

// ReadList reads the file f, a list in JSON. Without a previous version, what
// comes before the damage is returned with the error.
func ReadList[T any](f *File) (list []T, r *Recovery, err error) {
	var kept []T
	r, err = f.Read(func(b []byte) error {
		var x []T
		if err := json.Unmarshal(b, &x); err != nil {
			if s := salvage[T](b); len(s) > len(kept) {
				kept = s
			}
			return err
		}
		list = x
		return nil
	})
	if err != nil && r != nil {
		list, r.Kept = kept, len(kept)
	}
	return list, r, err
}

// salvage decodes the elements of a damaged JSON list up to the first one that
// cannot be read.
func salvage[T any](b []byte) (list []T) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil
	}
	for dec.More() {
		var v T
		if dec.Decode(&v) != nil {
			break
		}
		list = append(list, v)
	}
	return list
}

// Damaged reports that the file could not be read and is still in place.
func (f *File) Damaged() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.damaged
}

// SetAside keeps the content of the damaged file under another name, which it
// returns: "" when that is not possible, and the file is then never replaced.
func (f *File) SetAside() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setAside()
}

func (f *File) setAside() string {
	aside := f.path + Aside + time.Now().Format("20060102-150405")
	if duplicate(f.path, aside) != nil && os.Rename(f.path, aside) != nil {
		return ""
	}
	f.damaged, f.discard = false, true
	return filepath.Base(aside)
}

// link is replaced in the tests: some disks have no hard links.
var link = os.Link

// prepare writes the next content of the file path beside it, and waits for the
// disk when flush is set.
func prepare(path string, data []byte, flush bool) (tmp string, err error) {
	tmp = path + ".tmp"
	_ = os.Remove(tmp) // left by a stop, perhaps readable by others
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if _, err = w.Write(data); err == nil && flush {
		err = w.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return tmp, err
}

func rename(tmp, path string) error {
	err := os.Rename(tmp, path)
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// duplicate gives the content of the file from to the file to: a hard link, which
// writes nothing, or a copy on a disk that has none.
func duplicate(from, to string) error {
	tmp := to + ".tmp"
	_ = os.Remove(tmp)
	if link(from, tmp) == nil {
		_ = os.Chmod(tmp, 0o600) // an earlier version made some files readable by others
		err := rename(tmp, to)
		_ = os.Remove(tmp) // still there when to was already the same file
		return err
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return Write(to, b)
}
