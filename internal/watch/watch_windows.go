package watch

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type system struct {
	root    string
	handle  windows.Handle
	request windows.Overlapped
	buffer  []byte
	closing atomic.Bool
	ended   chan struct{}
}

// New watches the folder root. The second argument is for the other systems: here
// everything below root is watched.
func New(root string, _ func(name string) bool) (*Watcher, error) {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	// everything stays allowed to the others: renaming, deleting
	handle, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, &os.PathError{Op: "watch", Path: root, Err: err}
	}
	done, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	w := &Watcher{Ready: make(chan struct{}, 1), system: system{root: root, handle: handle, buffer: make([]byte, 64<<10), // the most a network folder accepts
		request: windows.Overlapped{HEvent: done}, ended: make(chan struct{})}}
	if err := w.ask(); err != nil {
		_ = windows.CloseHandle(handle)
		_ = windows.CloseHandle(done)
		return nil, &os.PathError{Op: "watch", Path: root, Err: err}
	}
	go w.run()
	return w, nil
}

// Close ends the watch.
func (w *Watcher) Close() {
	w.closing.Store(true)
	for ended := false; !ended; {
		_ = windows.CancelIoEx(w.handle, nil)
		select {
		case <-w.ended:
			ended = true
		case <-time.After(20 * time.Millisecond): // it was between two requests
		}
	}
	_ = windows.CloseHandle(w.handle)
	_ = windows.CloseHandle(w.request.HEvent)
}

// ask asks the system for the next changes.
func (w *Watcher) ask() error {
	return windows.ReadDirectoryChanges(w.handle, &w.buffer[0], uint32(len(w.buffer)), true,
		windows.FILE_NOTIFY_CHANGE_FILE_NAME|windows.FILE_NOTIFY_CHANGE_DIR_NAME|windows.FILE_NOTIFY_CHANGE_SIZE|windows.FILE_NOTIFY_CHANGE_LAST_WRITE,
		nil, &w.request, 0)
}

func (w *Watcher) run() {
	defer close(w.ended)
	for {
		var n uint32
		err := windows.GetOverlappedResult(w.handle, &w.request, &n, true)
		switch {
		case w.closing.Load():
			return
		case errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) || err == nil && n == 0:
			w.failed(ErrMissed)
		case err != nil: // deleted, or its disk was unplugged
			w.failed(ErrEnded)
			return
		}
		for at := uint32(0); n > 0; {
			change := (*windows.FileNotifyInformation)(unsafe.Pointer(&w.buffer[at]))
			p := filepath.Join(w.root, windows.UTF16ToString(unsafe.Slice(&change.FileName, change.FileNameLength/2)))
			if change.Action != windows.FILE_ACTION_MODIFIED || !isFolder(p) { // only its date: what changed in it is told too
				w.changed(p)
			}
			if change.NextEntryOffset == 0 {
				break
			}
			at += change.NextEntryOffset
		}
		if err := w.ask(); err != nil {
			w.failed(ErrEnded)
			return
		}
	}
}

func isFolder(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}
