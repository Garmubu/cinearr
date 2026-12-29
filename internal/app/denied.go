package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"cinearr/internal/i18n"
	"cinearr/internal/watch"
)

// What the system refuses to an import, told to the user: where, and what to do.

// denied is an error of the system that the user can put right.
type denied struct {
	text string // for the user
	once string // the same for an import that is not tried again
	err  error  // what the system said
}

func (d *denied) Error() string { return d.text }
func (d *denied) Unwrap() error { return d.err }

func inUse(p string, err error) error {
	return &denied{err: err, once: i18n.Tf("the file %s is used by another program", p),
		text: i18n.Tf("the file %s is used by another program. Close it: the import starts again by itself within five minutes.", p)}
}

func noRight(err error, format, p string) error {
	text := i18n.Tf(format, p)
	return &denied{err: err, once: text, text: text}
}

// existing is p, or the nearest folder above it that is there and can be looked at.
func existing(p string) (path string, folder bool) {
	for {
		if fi, err := os.Stat(p); err == nil {
			return p, fi.IsDir()
		}
		above := filepath.Dir(p)
		if above == p {
			return p, true
		}
		p = above
	}
}

// deniedRead explains the error met while reading p, a file or a folder of the download.
// Like the two others, it leaves as it is an error that has another reason.
func deniedRead(p string, err error) error {
	switch {
	case watch.InUse(err):
		return inUse(p, err)
	case !errors.Is(err, fs.ErrPermission):
		return err
	}
	if at, folder := existing(p); folder {
		return noRight(err, "Cinearr cannot read the folder %s. Check your rights on this folder.", at)
	}
	return noRight(err, "Cinearr cannot read the file %s. Check your rights on this file.", p)
}

// deniedWrite explains the error met while creating p in the library.
func deniedWrite(p string, err error) error {
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	at, folder := existing(p)
	if !folder {
		at = filepath.Dir(at)
	}
	return noRight(err, "Cinearr cannot write in the folder %s. Check your rights on this folder.", at)
}

// deniedReplace explains why tmp could not take the name dst in the library.
func deniedReplace(dst, tmp string, err error) error {
	switch {
	case watch.Held(dst): // Windows only tells that the access is denied
		return inUse(dst, err)
	case watch.InUse(err):
		return inUse(tmp, err)
	case !fileExists(dst):
		return deniedWrite(filepath.Dir(dst), err)
	case !errors.Is(err, fs.ErrPermission):
		return err
	}
	return noRight(err, "Cinearr cannot replace the file %s. Check your rights on this file.", dst)
}

// cannotRead is the error of an import for a file of the download that cannot be read.
func cannotRead(p string, err error) error {
	if err = deniedRead(p, err); errors.As(err, new(*denied)) {
		return err
	}
	return unreadable(err)
}

// reason is what the user reads of the error of an import; the log keeps what the system
// said.
func (a *App) reason(err error) string {
	var d *denied
	if errors.As(err, &d) {
		a.Log.Printf("[import] %v", d.err)
	}
	return err.Error()
}
