package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"cinearr/internal/diag"
	"cinearr/internal/webview2"
)

// The window of Cinearr: a plain window of Windows whose content is drawn by
// WebView2. Everything about it happens on one thread, the one that made
// it; the others post messages.

// Folders and files of the window in the data folder.
const (
	viewFolder = "webview"     // data of WebView2, not shared with the old profile (browserProfile)
	placeFile  = "window.json" // where the window was
	triedFile  = "missing"     // its date: the last try at installing WebView2
)

const (
	// windowClass is the class of the window, markClass the one of the
	// hidden window that tells the other processes who draws the window of a
	// data folder.
	windowClass = "Cinearr"
	markClass   = "CinearrMessageWindow"

	readyLimit = 30 * time.Second // for WebView2 to start
	maxFailed  = 5                // stops of the engine in a minute

	background = 0x0b0d12 // --bg in web/static/app.css
)

// Window is the window of Cinearr, drawn by this process.
type Window struct {
	url, dataDir string
	logf         func(format string, args ...any)
	hwnd         atomic.Uintptr
	quit         chan struct{} // asked to close
	quitOnce     sync.Once
	done         chan struct{} // closed
	lost         atomic.Bool   // the interface went on in the default browser
	mu           sync.Mutex
	pending      []func() // see later

	// used by its thread only
	view      *webview2.View
	ready     func(error) // the first answer of WebView2
	address   string
	place     place // of the window when neither maximised nor in full screen
	saved     place
	dpi       int32
	minimized bool
	before    *windowPlacement // the window before the full screen
	failed    []time.Time
	browser   uint32 // process of WebView2, once closed
}

// own is the window of this process.
var own atomic.Pointer[Window]

// Engine tells what draws the window ("" when it is missing).
func Engine() string {
	if v := webview2.Installed(); v != "" {
		return "WebView2 " + v
	}
	return ""
}

// PrepareWindow installs what draws the window when it is missing. The
// installer of Cinearr calls it (cinearr.exe -prepare-window).
func PrepareWindow(logf func(format string, args ...any)) {
	if Engine() != "" {
		return
	}
	install(5*time.Minute, logf)
}

// OpenWindow opens the window on url. It returns once the interface loads,
// or with an error when nothing can draw it: the default browser is then
// used. What is missing is installed first (see prepare).
func OpenWindow(url, dataDir string, logf func(format string, args ...any)) (*Window, error) {
	w := &Window{url: url, address: url, dataDir: dataDir, logf: logf, quit: make(chan struct{}), done: make(chan struct{})}
	if !own.CompareAndSwap(nil, w) {
		return nil, errors.New("the window is already open")
	}
	started := make(chan error, 1)
	diag.Go("window", func() { w.run(started) })
	if err := <-started; err != nil {
		return nil, err
	}
	return w, nil
}

// Wait blocks until the window is closed. It returns false when the
// interface goes on in the default browser.
func (w *Window) Wait() bool {
	<-w.done
	return !w.lost.Load()
}

// Stay blocks for as long as the window needs this process: until it is
// closed.
func (w *Window) Stay() { <-w.done }

// close asks the window to close and waits for it.
func (w *Window) close(timeout time.Duration) {
	w.quitOnce.Do(func() { close(w.quit) })
	if h := w.hwnd.Load(); h != 0 {
		procPostMessage.Call(h, wmClose, 0, 0)
	}
	select {
	case <-w.done:
	case <-time.After(timeout):
	}
}

// run is the thread of the window.
func (w *Window) run(started chan<- error) {
	runtime.LockOSThread() // never unlocked: the thread ends with the window
	defer func() {
		own.CompareAndSwap(w, nil)
		close(w.done)
		select {
		case started <- errors.New("the window stopped"): // before it told anything
		default:
		}
	}()
	procSetThreadDPIContext.Call(dpiPerMonitorV2)
	procCoInitializeEx.Call(0, coinitApartmentThread)
	procSetProcessAppID.Call(uintptr(unsafe.Pointer(text(AppID))))
	mark := makeMark(w.dataDir)
	defer procDestroyWindow.Call(mark)

	if !w.prepare() {
		started <- errors.New("WebView2 is not available")
		return
	}
	w.adopt()
	hwnd, err := w.create()
	if err != nil {
		started <- err
		return
	}
	var failure error
	w.ready = func(err error) {
		w.ready = nil
		procKillTimer.Call(hwnd, timerReady)
		if failure = err; err != nil {
			procDestroyWindow.Call(hwnd)
			return
		}
		started <- nil
	}
	procSetTimer.Call(hwnd, timerReady, uintptr(readyLimit/time.Millisecond), 0)
	w.show()
	w.openView()
	select {
	case <-w.quit:
		procPostMessage.Call(hwnd, wmClose, 0, 0)
	default:
	}
	pump()
	w.hwnd.Store(0)
	waitProcess(w.browser, 3*time.Second) // the files of WebView2 are free afterwards
	if failure != nil {
		started <- failure
	} else if w.ready != nil { // closed before it was ready
		started <- nil
	}
}

// prepare installs WebView2 when it is missing, and reports whether the
// window can be drawn. The user waits for it once, before a small window
// that shows that Cinearr starts; after a failure, it is tried again behind
// the default browser, once a day.
func (w *Window) prepare() bool {
	tried := filepath.Join(w.dataDir, viewFolder, triedFile)
	if Engine() != "" {
		_ = os.Remove(tried)
		return true
	}
	st, err := os.Stat(tried)
	again := err == nil
	if again && time.Since(st.ModTime()) < 24*time.Hour {
		return false
	}
	_ = os.MkdirAll(filepath.Dir(tried), 0o755)
	_ = os.WriteFile(tried, nil, 0o644)
	end := make(chan struct{})
	diag.Go("installation of WebView2", func() {
		defer close(end)
		install(30*time.Minute, w.logf)
	})
	if again {
		return false
	}
	return splash(end, w.quit, startLimit) && Engine() != ""
}

// startLimit is how long the user waits for the installation of WebView2.
var startLimit = 60 * time.Second

// install installs WebView2; only the log tells how it went.
func install(limit time.Duration, logf func(format string, args ...any)) {
	logf("window: WebView2 is missing, installing it")
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	start := time.Now()
	if err := webview2.Install(ctx); err != nil {
		logf("window: WebView2 not installed: %v", err)
		return
	}
	logf("window: %s installed in %s", Engine(), time.Since(start).Round(time.Second))
}

// adopt takes over, the first time, what the browser that drew the window
// before kept: the choices of the interface (its local storage, in the same
// format), where the window was and its zoom.
func (w *Window) adopt() {
	dir := filepath.Join(w.dataDir, viewFolder)
	old := filepath.Join(browserProfile(w.dataDir), "Default")
	if b, err := os.ReadFile(filepath.Join(dir, placeFile)); err == nil && json.Unmarshal(b, &w.place) == nil {
		w.saved = w.place
	} else if b, err := os.ReadFile(filepath.Join(old, "Preferences")); err == nil {
		w.place = browserPlace(b, screens())
	}
	if _, err := os.Stat(filepath.Join(dir, "EBWebView")); !os.IsNotExist(err) {
		return
	}
	if err := copyStorage(filepath.Join(old, "Local Storage", "leveldb"), filepath.Join(dir, "EBWebView", "Default", "Local Storage", "leveldb")); err != nil {
		w.logf("window: choices of the interface not taken over: %v", err)
	}
}

// copyStorage copies a local storage (a LevelDB database), when there is
// one: all of it or nothing, without its lock nor its journal.
func copyStorage(from, to string) error {
	files, err := os.ReadDir(from)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	part := to + ".new"
	if err := os.MkdirAll(part, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if !f.Type().IsRegular() || f.Name() == "LOCK" || strings.HasPrefix(f.Name(), "LOG") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(from, f.Name()))
		if err == nil {
			err = os.WriteFile(filepath.Join(part, f.Name()), b, 0o644)
		}
		if err != nil {
			_ = os.RemoveAll(part)
			return err
		}
	}
	return os.Rename(part, to)
}

// create makes the window, not shown yet.
func (w *Window) create() (uintptr, error) {
	registerClasses()
	p := w.place.fit(screens())
	maximized, zoom := w.place.Maximized, w.place.Zoom
	w.place, w.dpi = p, p.DPI
	w.place.Maximized, w.place.Zoom = maximized, zoom
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(text(windowClass))), uintptr(unsafe.Pointer(text("Cinearr"))), wsOverlappedWindow|wsClipChildren,
		uintptr(p.Left), uintptr(p.Top), uintptr(p.Right-p.Left), uintptr(p.Bottom-p.Top), 0, 0, 0, 0)
	if hwnd == 0 {
		return 0, err
	}
	w.hwnd.Store(hwnd)
	setIcons(w.hwnd.Load(), w.dpi)
	w.paint(true)
	if exe, err := os.Executable(); err == nil {
		setIdentity(hwnd, exe)
	}
	return hwnd, nil
}

// show shows the window in front.
func (w *Window) show() {
	hwnd := w.hwnd.Load()
	how := uintptr(swShowNormal)
	if w.place.Maximized {
		how = swShowMaximized
	}
	procShowWindow.Call(hwnd, how)
	procUpdateWindow.Call(hwnd)
	// started by a program (the installer after an update, for instance),
	// it would open behind the others
	foreground(hwnd)
	procSetFocus.Call(hwnd)
}

// openView starts WebView2 in the window.
func (w *Window) openView() {
	hwnd := w.hwnd.Load()
	v, err := webview2.Open(hwnd, w.address, filepath.Join(w.dataDir, viewFolder), clientRect(hwnd), background, w.place.Zoom, webview2.Events{
		Ready:     w.viewReady,
		Navigate:  w.navigate,
		NewWindow: w.newWindow,
		Address: func(u string) {
			if w.ours(u) {
				w.address = u
			}
		},
		Title: func(title string) {
			if title != "" {
				procSetWindowText.Call(hwnd, uintptr(unsafe.Pointer(text(title))))
			}
		},
		Key:    w.key,
		Zoomed: w.zoomed,
		Failed: w.engineFailed,
	})
	if err != nil {
		w.viewReady(err)
		return
	}
	w.view = v
	v.Show(!w.minimized)
}

// viewReady follows the start of WebView2, and each new start after a stop.
func (w *Window) viewReady(err error) {
	if err != nil {
		w.logf("window: %v", err)
	} else if f, _, _ := procGetFocus.Call(); f == w.hwnd.Load() {
		w.view.Focus()
	}
	if w.ready != nil {
		w.ready(err)
	} else if err != nil {
		w.giveUp()
	}
}

// engineFailed shows the interface again when what draws it stopped.
func (w *Window) engineFailed(kind uint32) {
	if kind != webview2.BrowserExited && kind != webview2.RendererExited {
		return // started again by WebView2 itself
	}
	w.logf("window: the web engine stopped (%d), started again", kind)
	now := time.Now()
	w.failed = append(w.failed, now)
	if n := len(w.failed); n > maxFailed && now.Sub(w.failed[n-1-maxFailed]) < time.Minute {
		w.later(w.giveUp)
		return
	}
	w.later(func() {
		if kind == webview2.RendererExited {
			w.view.Reload()
			return
		}
		w.view.Close()
		w.openView()
	})
}

// giveUp leaves the interface to the default browser.
func (w *Window) giveUp() {
	w.logf("window: given up, opening the default browser")
	w.lost.Store(true)
	_ = OpenBrowser(w.url)
	procPostMessage.Call(w.hwnd.Load(), wmClose, 0, 0)
}

// later runs f on the thread of the window, out of the event being handled.
func (w *Window) later(f func()) {
	w.mu.Lock()
	w.pending = append(w.pending, f)
	w.mu.Unlock()
	procPostMessage.Call(w.hwnd.Load(), wmPending, 0, 0)
}

// runPending runs the functions given to later.
func (w *Window) runPending() {
	w.mu.Lock()
	run := w.pending
	w.pending = nil
	w.mu.Unlock()
	for _, f := range run {
		f()
	}
}

// ours tells whether an address is one of the interface.
func (w *Window) ours(address string) bool {
	return strings.HasPrefix(address, w.url) || address+"/" == w.url
}

// navigate keeps the window on the interface: any other page opens in the
// default browser.
func (w *Window) navigate(address string) bool {
	if w.ours(address) {
		return true
	}
	external(address)
	return false
}

func (w *Window) newWindow(address string) {
	if w.ours(address) {
		w.view.Go(address)
		return
	}
	external(address)
}

// external opens a page of the web in the default browser; nothing else (a
// file, a program) is opened.
func external(address string) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return
	}
	procAllowSetForeground.Call(anyProcess)
	go func() { _ = OpenBrowser(u.String()) }()
}

// key handles the shortcuts that WebView2 does not have; the others (F5,
// Ctrl+F, Ctrl and +…) are its own.
func (w *Window) key(k uint32, held bool) bool {
	down := func(key uintptr) bool { s, _, _ := procGetKeyState.Call(key); return int16(s) < 0 }
	ctrl := down(vkControl) && !down(vkMenu)
	switch {
	case k == vkF11:
		if !held {
			w.fullScreen(w.before == nil)
		}
	case k == vkEscape && held && w.before != nil:
		w.fullScreen(false)
	case ctrl && k == 'W':
		procPostMessage.Call(w.hwnd.Load(), wmClose, 0, 0)
	case ctrl && (k == '0' || k == vkNumpad0):
		w.zoomed(1)
	default:
		return false
	}
	return true
}

// zoomed keeps the zoom the user chose: WebView2 would forget it when the
// page loads again.
func (w *Window) zoomed(z float64) {
	w.view.SetZoom(z)
	w.place.Zoom = z
	w.save()
}

// fullScreen shows the interface on the whole screen, or puts the window
// back.
func (w *Window) fullScreen(on bool) {
	hwnd := w.hwnd.Load()
	style, _, _ := procGetWindowLong.Call(hwnd, gwlStyle)
	if on {
		p := &windowPlacement{}
		p.length = uint32(unsafe.Sizeof(*p))
		procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(p)))
		m := monitorOf(hwnd)
		w.before = p
		procSetWindowLong.Call(hwnd, gwlStyle, style&^wsOverlappedWindow)
		procSetWindowPos.Call(hwnd, 0, uintptr(m.Left), uintptr(m.Top), uintptr(m.Right-m.Left), uintptr(m.Bottom-m.Top), swpNoZOrder|swpFrameChanged)
		return
	}
	p := w.before
	procSetWindowLong.Call(hwnd, gwlStyle, style|wsOverlappedWindow)
	procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(p)))
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChanged)
	w.before = nil
	w.moved()
}

// moved notes where the window is.
func (w *Window) moved() {
	hwnd := w.hwnd.Load()
	if zoomed, _, _ := procIsZoomed.Call(hwnd); w.before != nil || w.minimized || zoomed != 0 {
		return
	}
	if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
		return
	}
	var r webview2.Rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	w.place.Left, w.place.Top, w.place.Right, w.place.Bottom, w.place.DPI = r.Left, r.Top, r.Right, r.Bottom, w.dpi
}

// save writes where the window is, for the next start.
func (w *Window) save() {
	if w.place == w.saved {
		return
	}
	b, err := json.Marshal(w.place)
	if err != nil {
		return
	}
	file := filepath.Join(w.dataDir, viewFolder, placeFile)
	if os.WriteFile(file+".new", b, 0o644) == nil && os.Rename(file+".new", file) == nil {
		w.saved = w.place
	}
}

// message handles what Windows tells the window.
func (w *Window) message(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmSize:
		w.minimized = wp == sizeMinimized
		if w.view != nil {
			if !w.minimized {
				w.view.Resize(clientRect(hwnd))
			}
			w.view.Show(!w.minimized)
		}
		if v, _, _ := procIsWindowVisible.Call(hwnd); v != 0 && w.before == nil && !w.minimized {
			if max := wp == sizeMaximized; max != w.place.Maximized {
				w.place.Maximized = max
				w.save()
			}
			w.moved()
		}
	case wmMove:
		if w.view != nil {
			w.view.Moved()
		}
		w.moved()
	case wmExitSizeMove:
		w.save()
	case wmDPIChanged:
		w.dpi = int32(wp & 0xffff)
		r := *(**webview2.Rect)(unsafe.Pointer(&lp))
		procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		setIcons(w.hwnd.Load(), w.dpi)
	case wmSetFocus:
		if w.view != nil {
			w.view.Focus()
		}
	case wmNCActivate:
		w.paint(wp != 0)
		return defaultProc(hwnd, msg, wp, lp)
	case wmSettingChange:
		fg, _, _ := procGetForegroundWindow.Call()
		w.paint(fg == hwnd)
	case wmTimer:
		if wp == timerReady && w.ready != nil {
			w.viewReady(errors.New("WebView2 does not start"))
		}
	case wmPending:
		w.runPending()
	case wmEndSession:
		if wp != 0 {
			w.save()
			procDestroyWindow.Call(hwnd)
		}
	case wmClose:
		w.save()
		procDestroyWindow.Call(hwnd)
	case wmDestroy:
		if w.view != nil {
			w.browser = w.view.Browser()
			w.view.Close()
			w.view = nil
		}
		procPostQuitMessage.Call(0)
	default:
		return defaultProc(hwnd, msg, wp, lp)
	}
	return 0
}
