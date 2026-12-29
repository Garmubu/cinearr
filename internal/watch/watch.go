// Package watch tells what changes in a folder and in all those below it, as the
// system reports it: fsnotify on Linux and macOS, where each folder is watched, and
// one request for the whole tree on Windows, where a folder that is watched keeps the
// user from renaming the one above. For the same reason, nothing is looked at on the
// disk when it changes: Windows refuses to rename a folder while a program looks at
// what it holds, be it for its attributes only.
package watch

import (
	"errors"
	"sync"
)

var (
	// ErrLimit: the system does not watch more files, some folders are left out.
	ErrLimit = errors.New("the system does not allow more files to be watched")
	// ErrMissed: too much changed at once, some of it is not known.
	ErrMissed = errors.New("some changes were missed")
	// ErrEnded: the folder is no longer watched, it is gone for instance.
	ErrEnded = errors.New("the folder is no longer watched")
)

// maxPaths is how many changes wait to be taken: beyond, they are missed.
const maxPaths = 10_000

// Watcher watches a folder. New starts it, with two functions that judge by the name:
// skip, the folders to leave out (Windows tells what they hold all the same), and file,
// the files whose content matters, as what is written in the others is not told.
type Watcher struct {
	// Ready receives a value when Take has something to give.
	Ready chan struct{}

	mu      sync.Mutex
	paths   map[string]bool
	problem error

	system // what the system needs
}

// Take returns the files and the folders created, written, renamed or deleted since
// the last call, and what happened to the watch: ErrLimit, ErrMissed or ErrEnded.
func (w *Watcher) Take() (paths []string, problem error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for p := range w.paths {
		paths = append(paths, p)
	}
	problem, w.paths, w.problem = w.problem, nil, nil
	return paths, problem
}

func (w *Watcher) changed(path string) {
	w.mu.Lock()
	if w.paths == nil {
		w.paths = map[string]bool{}
	}
	if len(w.paths) < maxPaths {
		w.paths[path] = true
	} else if w.problem == nil {
		w.problem = ErrMissed
	}
	w.mu.Unlock()
	w.ready()
}

// failed notes a problem; the end of the watch is the last word.
func (w *Watcher) failed(err error) {
	w.mu.Lock()
	if !errors.Is(w.problem, ErrEnded) {
		w.problem = err
	}
	w.mu.Unlock()
	w.ready()
}

func (w *Watcher) ready() {
	select {
	case w.Ready <- struct{}{}:
	default: // it already has one
	}
}
