// Package instance keeps a data folder to one Cinearr at a time. The first
// one reserves the folder before it opens anything in it; those started
// meanwhile (several clicks on a slow computer) find it reserved, and where
// the first one answers.
//
// The reservation is a lock of the system on a file of the folder, not the
// file itself: the system frees it when the process ends, whatever the way.
package instance

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// File is the name of the file in the data folder. It stays there once
// Cinearr is stopped, and means nothing then.
const File = "cinearr.lock"

// ErrTaken is returned for a folder that another Cinearr has.
var ErrTaken = errors.New("another Cinearr uses this data folder")

// lockLimit is for a network volume whose server does not answer about the
// locks: anywhere else, the answer is immediate.
const lockLimit = 10 * time.Second

// Running is what the Cinearr that has a folder tells the others.
type Running struct {
	URL    string    `json:"url"`             // of its interface
	Opened time.Time `json:"opened,omitzero"` // when it opened its interface by itself
}

// Place is the reservation of a data folder. A nil one, for a folder that
// cannot be locked, does nothing.
type Place struct {
	mu   sync.Mutex
	f    *os.File // kept open: the lock goes with it
	left bool
}

// Take reserves the data folder dir. Another error than ErrTaken means that
// the folder cannot be locked, as with some network volumes: nothing is
// known of the other processes.
func Take(dir string) (*Place, error) {
	f, err := os.OpenFile(filepath.Join(dir, File), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- lock(f) }()
	select {
	case err = <-done:
	case <-time.After(lockLimit): // the file is left to it
		return nil, errors.New("the lock of the data folder does not answer")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	_ = f.Truncate(0) // what the previous one told
	return &Place{f: f}, nil
}

// Tell gives r to the processes that wait: this Cinearr answers.
func (p *Place) Tell(r Running) {
	b, err := json.Marshal(r)
	if p == nil || err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.left && p.f.Truncate(0) == nil {
		_, _ = p.f.WriteAt(b, 0)
	}
}

// Leave tells that this Cinearr stops: the next one waits for its place
// instead of showing it.
func (p *Place) Leave() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.left = true
	_ = p.f.Truncate(0)
}

// Free gives the folder back. The end of the process does it too.
func (p *Place) Free() {
	if p != nil {
		p.f.Close()
	}
}

// Read returns what the Cinearr that has dir told, once it answers.
func Read(dir string) (Running, bool) {
	var r Running
	b, err := os.ReadFile(filepath.Join(dir, File))
	return r, err == nil && json.Unmarshal(b, &r) == nil && r.URL != ""
}
