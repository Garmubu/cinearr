package watchtrial

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

func tree(t *testing.T) string {
	root := filepath.Join(t.TempDir(), "root")
	for _, d := range []string{"Show/Season 01", "Film (2010)/Subs"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func try(t *testing.T, root string) {
	for _, r := range [][2]string{{"Show/Season 01", "Show/Season 02"}, {"Show", "Show 2"}, {"Film (2010)", "Film (2011)"}} {
		err := os.Rename(filepath.Join(root, r[0]), filepath.Join(root, r[1]))
		t.Errorf("INFO rename %v: %v", r, err)
	}
	t.Errorf("INFO remove film: %v", os.RemoveAll(filepath.Join(root, "Film (2011)")))
	t.Errorf("INFO remove film (old name): %v", os.RemoveAll(filepath.Join(root, "Film (2010)")))
	time.Sleep(200 * time.Millisecond)
	t.Errorf("INFO make film again: %v", os.MkdirAll(filepath.Join(root, "Film (2010)"), 0o755))
	t.Errorf("INFO rename root: %v", os.Rename(root, root+"2"))
	t.Errorf("INFO remove root: %v %v", os.RemoveAll(root), os.RemoveAll(root+"2"))
}

// each folder is watched, as fsnotify asks for.
func TestEachFolder(t *testing.T) {
	root := tree(t)
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			select {
			case e, ok := <-w.Events:
				if !ok {
					return
				}
				println("event", e.String())
			case e := <-w.Errors:
				if e == nil {
					return
				}
				println("error", e.Error())
			}
		}
	}()
	defer w.Close()
	for _, d := range []string{"", "Show", "Show/Season 01", "Film (2010)", "Film (2010)/Subs"} {
		if err := w.Add(filepath.Join(root, d)); err != nil {
			t.Fatal(err)
		}
	}
	try(t, root)
	time.Sleep(time.Second)
}

// one handle on the root, with what is below.
func TestTree(t *testing.T) {
	root := tree(t)
	p, _ := windows.UTF16PtrFromString(root)
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		buf := make([]byte, 64<<10)
		for {
			ev, _ := windows.CreateEvent(nil, 1, 0, nil)
			o := &windows.Overlapped{HEvent: ev}
			err := windows.ReadDirectoryChanges(h, &buf[0], uint32(len(buf)), true, windows.FILE_NOTIFY_CHANGE_FILE_NAME|windows.FILE_NOTIFY_CHANGE_DIR_NAME|windows.FILE_NOTIFY_CHANGE_SIZE|windows.FILE_NOTIFY_CHANGE_LAST_WRITE, nil, o, 0)
			if err != nil {
				println("read", err.Error())
				return
			}
			var n uint32
			if err := windows.GetOverlappedResult(h, o, &n, true); err != nil {
				println("result", err.Error())
				return
			}
			for off := uint32(0); n > 0; {
				i := (*windows.FileNotifyInformation)(unsafe.Pointer(&buf[off]))
				println("change", i.Action, windows.UTF16ToString(unsafe.Slice(&i.FileName, i.FileNameLength/2)))
				if i.NextEntryOffset == 0 {
					break
				}
				off += i.NextEntryOffset
			}
		}
	}()
	time.Sleep(200 * time.Millisecond)
	try(t, root)
	time.Sleep(time.Second)
	println("closing", windows.CancelIoEx(h, nil))
	windows.CloseHandle(h)
	<-ended
}
