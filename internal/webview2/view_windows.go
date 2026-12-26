package webview2

import (
	"errors"
	"math"
	"os"
	"syscall"
	"unsafe"
)

// Failures of WebView2 told to Events.Failed (COREWEBVIEW2_PROCESS_FAILED_KIND).
const (
	BrowserExited  = 0 // everything stopped: a new View is needed
	RendererExited = 1 // the page stopped: Reload shows it again
)

// Events is what the owner of a View answers to. The functions run on the
// thread of the window.
type Events struct {
	// Ready is called once, when the page starts to load or when it cannot.
	Ready func(err error)
	// Navigate tells whether the window may go to an address.
	Navigate func(url string) bool
	// NewWindow receives the address of a link made for another window.
	NewWindow func(url string)
	// Address receives the address of the page, its fragment included.
	Address func(url string)
	Title   func(title string)
	// Key receives the keys that are not plain text (F11, Ctrl+W…) and
	// tells whether they were used; held: the key was already down.
	Key    func(key uint32, held bool) bool
	Zoomed func(factor float64)
	Failed func(kind uint32)
}

// Rect is a RECT, in the pixels of the window.
type Rect struct{ Left, Top, Right, Bottom int32 }

// View is a page shown in a window. Its methods are called on the thread of
// that window, which must have a message loop and COM in a single-threaded
// apartment.
type View struct {
	Events
	environment, controller, page *object
	bounds                        Rect
	background                    uint32
	zoom                          float64
	hidden, closed                bool
	browser                       uint32
}

// Open shows url in the window hwnd, over bounds. dataDir holds the data of
// the page (cookies, local storage, cache); background, 0xRRGGBB, is seen
// until the page draws. The page comes later: see Events.Ready.
func Open(hwnd uintptr, url, dataDir string, bounds Rect, background uint32, zoom float64, e Events) (*View, error) {
	_, path := installed()
	if path == "" {
		return nil, errors.New("WebView2 is not installed")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	create, err := dll.FindProc("CreateWebViewEnvironmentWithOptionsInternal")
	if err != nil {
		return nil, err
	}
	dir, err := syscall.UTF16PtrFromString(dataDir)
	if err != nil {
		return nil, err
	}
	v := &View{Events: e, bounds: bounds, background: background, zoom: zoom}
	done := newHandler(&iidEnvironmentH, func(hr uintptr, env *object) {
		if v.closed {
			return
		}
		err := check("environment", hr)
		if err == nil && env != nil {
			v.environment = env.as(&iidEnvironment)
		}
		if err == nil && v.environment == nil {
			err = errors.New("no environment")
		}
		if err == nil {
			err = check("controller", v.environment.call(3, hwnd, newHandler(&iidControllerH, func(hr uintptr, c *object) {
				v.start(url, hr, c)
			})))
		}
		if err != nil {
			v.Ready(err)
		}
	})
	// the first arguments of the loader of Microsoft: a running browser of
	// the same folder is used again, and this is the installed component
	hr, _, _ := create.Call(1, 0, uintptr(unsafe.Pointer(dir)), 0, done)
	if err := check("WebView2", hr); err != nil {
		return nil, err
	}
	return v, nil
}

// start sets the page up once its controller is there.
func (v *View) start(url string, hr uintptr, c *object) {
	if v.closed {
		if c != nil {
			c.call(24)
		}
		return
	}
	err := check("controller", hr)
	if err == nil && c == nil {
		err = errors.New("no controller")
	}
	if err != nil {
		v.Ready(err)
		return
	}
	c.call(1) // ours to release
	v.controller = c
	if err := check("page", c.call(25, uintptr(unsafe.Pointer(&v.page)))); err != nil {
		v.Ready(err)
		return
	}
	v.browser = v.page.number(37)
	if c2 := c.as(&iidController2); c2 != nil {
		b := v.background // to a COREWEBVIEW2_COLOR: alpha, red, green, blue
		c2.call(27, uintptr(0xff|b>>16&0xff<<8|b>>8&0xff<<16|b&0xff<<24))
		c2.release()
	}
	v.listen()
	v.Resize(v.bounds)
	v.Show(!v.hidden)
	if v.zoom > 0 && v.zoom != 1 {
		v.SetZoom(v.zoom)
	}
	address, err := syscall.UTF16PtrFromString(url)
	if err == nil {
		err = check("address", v.page.call(5, uintptr(unsafe.Pointer(address))))
	}
	v.Ready(err)
}

// listen registers the events.
func (v *View) listen() {
	var token int64
	on := func(o *object, method int, iid *guid, call func(args *object)) {
		o.call(method, newHandler(iid, func(_ uintptr, args *object) {
			if !v.closed {
				call(args)
			}
		}), uintptr(unsafe.Pointer(&token)))
	}
	on(v.page, 7, &iidNavigationH, func(args *object) {
		if !v.Navigate(args.text(3)) {
			args.call(8, 1)
		}
	})
	on(v.page, 11, &iidSourceH, func(*object) { v.Address(v.page.text(4)) })
	on(v.page, 44, &iidNewWindowH, func(args *object) {
		args.call(6, 1)
		v.NewWindow(args.text(3))
	})
	on(v.page, 46, &iidTitleH, func(*object) { v.Title(v.page.text(48)) })
	on(v.page, 25, &iidFailedH, func(args *object) { v.Failed(args.number(3)) })
	on(v.controller, 19, &iidKeyH, func(args *object) {
		// a key going down, with Alt (2) or not (0)
		if kind := args.number(3); kind != 0 && kind != 2 {
			return
		}
		if v.Key(args.number(4), args.number(5)&(1<<30) != 0) {
			args.call(8, 1)
		}
	})
	on(v.controller, 9, &iidZoomH, func(*object) {
		if z := v.Zoom(); z > 0 {
			v.Zoomed(z)
		}
	})
}

// Browser is the process that shows the page, 0 until it is ready.
func (v *View) Browser() uint32 { return v.browser }

// Resize gives the page its place in the window.
func (v *View) Resize(b Rect) {
	v.bounds = b
	if v.controller != nil {
		v.controller.call(6, rectArgs(&v.bounds)...)
	}
}

// Show draws the page, or lets it rest while the window is minimised.
func (v *View) Show(on bool) {
	v.hidden = !on
	if v.controller != nil {
		n := uintptr(0)
		if on {
			n = 1
		}
		v.controller.call(4, n)
	}
}

// Moved tells that the window moved: the menus and lists of the page are
// windows of their own.
func (v *View) Moved() {
	if v.controller != nil {
		v.controller.call(23)
	}
}

// Focus gives the keyboard to the page.
func (v *View) Focus() {
	if v.controller != nil {
		v.controller.call(12, 0)
	}
}

// Zoom is the zoom of the page (1: 100 %), 0 when it is not known.
func (v *View) Zoom() float64 {
	if v.controller == nil {
		return 0
	}
	var z float64
	if v.controller.call(7, uintptr(unsafe.Pointer(&z))) != sOK {
		return 0
	}
	return z
}

// SetZoom changes the zoom, which stays when the page loads again.
func (v *View) SetZoom(z float64) {
	if v.controller != nil {
		callDouble(v.controller, 8, math.Float64bits(z))
	}
}

// Go shows another address.
func (v *View) Go(url string) {
	if p, err := syscall.UTF16PtrFromString(url); err == nil && v.page != nil {
		v.page.call(5, uintptr(unsafe.Pointer(p)))
	}
}

// Reload loads the page again.
func (v *View) Reload() {
	if v.page != nil {
		v.page.call(31)
	}
}

// Close ends the page; its browser process ends by itself afterwards.
func (v *View) Close() {
	if v.closed {
		return
	}
	v.closed = true
	if v.controller != nil {
		v.controller.call(24)
	}
	v.page.release()
	v.controller.release()
	v.environment.release()
	v.page, v.controller, v.environment = nil, nil, nil
}
