//go:build !windows

package watch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/fsnotify/fsnotify"
)

type system struct {
	notify *fsnotify.Watcher
	root   string
	target string // root, without its symbolic links
	skip   func(name string) bool
	file   func(name string) bool
	dirs   map[string]int // the folders watched, and the number of files each takes
	files  int            // the sum of them
	full   bool
	ended  chan struct{}
}

// New watches the folder root. The folders whose name skip accepts are left out, with
// what they hold; file is as said for Watcher.
func New(root string, skip, file func(name string) bool) (*Watcher, error) {
	target, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	notify, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{Ready: make(chan struct{}, 1), system: system{notify: notify, root: root, target: target, skip: skip, file: file, dirs: map[string]int{}, ended: make(chan struct{})}}
	w.add(target)
	go w.run()
	return w, nil
}

// Close ends the watch.
func (w *Watcher) Close() {
	_ = w.notify.Close()
	<-w.ended
}

func (w *Watcher) run() {
	defer close(w.ended)
	for {
		select {
		case e, ok := <-w.notify.Events:
			if !ok {
				return
			}
			w.event(e)
		case err, ok := <-w.notify.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				w.failed(ErrMissed)
			}
		}
	}
}

func (w *Watcher) event(e fsnotify.Event) {
	// macOS may tell a new content and new attributes together
	if e.Op&^(fsnotify.Write|fsnotify.Chmod) == 0 && !(e.Has(fsnotify.Write) && w.file(filepath.Base(e.Name))) {
		return
	}
	if e.Has(fsnotify.Remove | fsnotify.Rename) {
		// a folder that has another name is still watched under the old one
		w.forget(e.Name)
		if e.Name == w.target {
			w.failed(ErrEnded)
			return
		}
	}
	if e.Has(fsnotify.Create) && !w.skip(filepath.Base(e.Name)) {
		if fi, err := os.Lstat(e.Name); err == nil && fi.IsDir() {
			w.add(e.Name)
		}
	}
	w.changed(w.root + strings.TrimPrefix(e.Name, w.target))
}

// add watches a folder, then those it holds: nothing that is created meanwhile is
// missed.
func (w *Watcher) add(top string) {
	_ = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || !d.IsDir(): // one that cannot be read is left out
			return nil
		case p != top && w.skip(d.Name()):
			return filepath.SkipDir
		case w.full:
			return filepath.SkipAll
		}
		n := filesOf(p)
		if maxFiles > 0 && w.files+n > maxFiles {
			err = syscall.EMFILE
		} else {
			err = w.notify.Add(p)
		}
		if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ENOMEM) {
			w.full = true
			w.failed(ErrLimit)
			return filepath.SkipAll
		}
		if err == nil {
			w.dirs[p] = n
			w.files += n
		}
		return nil
	})
}

func (w *Watcher) forget(p string) {
	if _, ok := w.dirs[p]; !ok {
		return
	}
	for d, n := range w.dirs {
		if d == p || strings.HasPrefix(d, p+string(filepath.Separator)) {
			_ = w.notify.Remove(d) // an error when the system did it
			delete(w.dirs, d)
			w.files -= n
		}
	}
}
