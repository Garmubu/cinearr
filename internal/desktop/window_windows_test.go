package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"cinearr/internal/webview2"
)

// page is an interface reduced to what the tests look at: it tells the
// server what its local storage holds.
type page struct {
	*httptest.Server
	mu    sync.Mutex
	loads int
	told  chan string
}

func newPage(t *testing.T) *page {
	p := &page{told: make(chan string, 20)}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/told":
			b, _ := io.ReadAll(r.Body)
			p.told <- string(b)
		case "/":
			p.mu.Lock()
			p.loads++
			n := p.loads
			p.mu.Unlock()
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<title>Cinearr %d</title><body style="background:#0b0d12"><script>
				fetch('/told', { method: 'POST', body: JSON.stringify({ kept: localStorage.getItem('kept'), hash: location.hash }) });
				localStorage.setItem('kept', 'load %d');
				if (%d === 1) location.hash = '#/library';
			</script>`, n, n, n)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

// next waits for what the page tells.
func (p *page) next(t *testing.T) (kept, hash string) {
	t.Helper()
	select {
	case s := <-p.told:
		var v struct{ Kept, Hash string }
		_ = json.Unmarshal([]byte(s), &v)
		return v.Kept, v.Hash
	case <-time.After(30 * time.Second):
		t.Fatal("the page did not load")
	}
	return
}

func dataFolder(t *testing.T) string {
	dir, err := os.MkdirTemp("", "cinearr-window-é-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; os.RemoveAll(dir) != nil && i < 20; i++ {
			time.Sleep(250 * time.Millisecond)
		}
	})
	return dir
}

func openTest(t *testing.T, p *page, dir string) *Window {
	t.Helper()
	if Engine() == "" {
		t.Skip("no WebView2 here")
	}
	w, err := OpenWindow(p.URL+"/", dir, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.close(10 * time.Second) })
	return w
}

// on runs f on the thread of the window.
func (w *Window) on(f func()) {
	done := make(chan struct{})
	w.later(func() { f(); close(done) })
	select {
	case <-done:
	case <-w.done:
	}
}

// withCOM runs fn on a thread of its own where COM is initialised, as the
// property stores of the windows want.
func withCOM(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThread); int32(hr) >= 0 {
		defer ole32.NewProc("CoUninitialize").Call()
	}
	fn()
}

func rectOf(h uintptr) (r webview2.Rect) {
	procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Errorf("not seen: %s", what)
}

// The window shows the interface, has the identity of Cinearr, and is found
// where it was, with its zoom and its local storage, the next time.
func TestWindow(t *testing.T) {
	p, dir := newPage(t), dataFolder(t)
	w := openTest(t, p, dir)
	if kept, _ := p.next(t); kept != "" {
		t.Errorf("local storage of a new window: %q", kept)
	}
	h := w.hwnd.Load()
	until(t, "title", func() bool { return windowName(h) == "Cinearr 1" })
	withCOM(func() {
		s, ok := windowStore(h)
		if !ok {
			t.Error("no property store")
			return
		}
		defer s.release()
		exe, _ := os.Executable()
		if s.get(&pkeyAppID) != AppID || s.get(&pkeyRelaunchCommand) != `"`+exe+`"` || s.get(&pkeyRelaunchDisplayName) != "Cinearr" {
			t.Errorf("identity: %q, %q, %q", s.get(&pkeyAppID), s.get(&pkeyRelaunchCommand), s.get(&pkeyRelaunchDisplayName))
		}
	})
	if _, err := OpenWindow(p.URL+"/", dir, t.Logf); err == nil {
		t.Error("a second window in the same process")
	}
	w.on(func() {
		procSetWindowPos.Call(h, 0, 120, 60, 900, 500, swpNoZOrder)
		w.zoomed(1.25)
	})
	until(t, "zoom kept", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, viewFolder, placeFile))
		var got place
		return json.Unmarshal(b, &got) == nil && got.Zoom == 1.25
	})
	w.on(func() {
		at := rectOf(h)
		if !w.key(vkF11, false) || rectOf(h) != monitorOf(h) {
			t.Errorf("full screen: %v, the screen is %v", rectOf(h), monitorOf(h))
		}
		if w.key(vkEscape, true); rectOf(h) != at || w.key(vkEscape, true) {
			t.Errorf("after the full screen: %v, was %v", rectOf(h), at)
		}
		if w.key('A', false) || w.key('W', false) {
			t.Error("plain keys taken from the page")
		}
	})
	browser := uint32(0)
	w.on(func() { browser = w.view.Browser() })
	procPostMessage.Call(h, wmClose, 0, 0)
	if !w.Wait() {
		t.Error("closed by the user, not told so")
	}
	if process, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, browser); err == nil {
		// the window waits for it three seconds at most, which a busy machine
		// may exceed
		if ev, _ := syscall.WaitForSingleObject(process, 30_000); ev != syscall.WAIT_OBJECT_0 {
			t.Error("the process of WebView2 is still there")
		}
		syscall.CloseHandle(process)
	}

	w = openTest(t, p, dir)
	if kept, _ := p.next(t); kept != "load 1" {
		t.Errorf("local storage the second time: %q", kept)
	}
	if r := rectOf(w.hwnd.Load()); r != (webview2.Rect{Left: 120, Top: 60, Right: 1020, Bottom: 560}) {
		t.Errorf("window at %v", r)
	}
	w.on(func() {
		if z := w.view.Zoom(); z != 1.25 {
			t.Errorf("zoom %g", z)
		}
		procShowWindow.Call(w.hwnd.Load(), swShowMaximized)
	})
	if !CloseWindows(dir, 10*time.Second) || CloseWindows(dir, time.Second) {
		t.Error("the window should be closed once")
	}
	w = openTest(t, p, dir)
	p.next(t)
	if z, _, _ := procIsZoomed.Call(w.hwnd.Load()); z == 0 || w.place.Left != 120 || w.place.Bottom != 560 {
		t.Errorf("maximised %v, back to %v", z, w.place)
	}
}

// The interface comes back, on the same page, when its engine stops.
func TestEngineStopped(t *testing.T) {
	p, dir := newPage(t), dataFolder(t)
	w := openTest(t, p, dir)
	p.next(t)
	until(t, "address", func() bool {
		a := ""
		w.on(func() { a = w.address })
		return a == p.URL+"/#/library"
	})
	browser := uint32(0)
	w.on(func() { browser = w.view.Browser() })
	kill(t, browser)
	if _, hash := p.next(t); hash != "#/library" {
		t.Errorf("back on %q", hash)
	}
	w.on(func() {
		if b := w.view.Browser(); b == browser || b == 0 {
			t.Errorf("process %d, was %d", b, browser)
		}
	})
}

func kill(t *testing.T, pid uint32) {
	t.Helper()
	h, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	if err := syscall.TerminateProcess(h, 1); err != nil {
		t.Fatal(err)
	}
}

// The window stays on the interface.
func TestOnlyTheInterface(t *testing.T) {
	w := &Window{url: "http://127.0.0.1:7979/"}
	for address, ours := range map[string]bool{
		"http://127.0.0.1:7979":              true,
		"http://127.0.0.1:7979/":             true,
		"http://127.0.0.1:7979/#/movie/603":  true,
		"http://127.0.0.1:79790/":            false,
		"http://127.0.0.1/":                  false,
		"https://www.youtube.com/watch?v=x":  false,
		"http://127.0.0.1:7979.example.com/": false,
		"file:///C:/Windows/":                false,
	} {
		if got := w.ours(address); got != ours {
			t.Errorf("%s: %v", address, got)
		}
	}
}

// What the browser of an older version kept is taken over once.
func TestAdopt(t *testing.T) {
	dir := dataFolder(t)
	storage := filepath.Join(browserProfile(dir), "Default", "Local Storage", "leveldb")
	if err := os.MkdirAll(storage, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(browserProfile(dir), "Default", name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`Local Storage\leveldb\000003.log`, "old")
	write("Preferences", `{"partition":{"per_host_zoom_levels":{"x":{"127.0.0.1":{"zoom_level":1}}}}}`)
	write(`Local Storage\leveldb\LOCK`, "")
	w := &Window{dataDir: dir, logf: t.Logf}
	w.adopt()
	copied := filepath.Join(dir, viewFolder, "EBWebView", "Default", "Local Storage", "leveldb", "000003.log")
	if b, _ := os.ReadFile(copied); string(b) != "old" || w.place.Zoom != 1.2 {
		t.Errorf("taken over: %q, zoom %g", b, w.place.Zoom)
	}
	if left, _ := os.ReadDir(filepath.Dir(filepath.Dir(copied))); len(left) != 1 {
		t.Errorf("left: %v", left)
	}
	w.place.Zoom = 1.5
	w.save()
	write(`Local Storage\leveldb\000003.log`, "older version used again")
	w = &Window{dataDir: dir, logf: t.Logf}
	w.adopt()
	if b, _ := os.ReadFile(copied); string(b) != "old" || w.place.Zoom != 1.5 {
		t.Errorf("the second time: %q, zoom %g", b, w.place.Zoom)
	}
}
