//go:build windows

package desktop

import (
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// The window of Cinearr is a window of the browser (Edge, Chrome, Brave…):
// left as it is, the taskbar shows it as the browser, and pinning it pins
// the browser. Each window of the profile of Cinearr gets its own
// application identity instead (an AppUserModelID, the one of the shortcut
// the installer creates), with the command that starts Cinearr again: the
// taskbar shows it apart, and once pinned it starts Cinearr, as Chromium
// does for the web applications it installs.

var (
	shell32                         = syscall.NewLazyDLL("shell32.dll")
	ole32                           = syscall.NewLazyDLL("ole32.dll")
	procSHGetPropertyStoreForWindow = shell32.NewProc("SHGetPropertyStoreForWindow")
	procCoInitializeEx              = ole32.NewProc("CoInitializeEx")
	procCoUninitialize              = ole32.NewProc("CoUninitialize")
	procPropVariantClear            = ole32.NewProc("PropVariantClear")
)

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

// propertyKey is a PROPERTYKEY.
type propertyKey struct {
	fmtid guid
	pid   uint32
}

// propVariant is a PROPVARIANT holding a string (VT_LPWSTR) or nothing.
type propVariant struct {
	vt       uint16
	reserved [3]uint16
	val      unsafe.Pointer
	pad      uintptr
}

const (
	vtLPWSTR              = 31
	coinitApartmentThread = 0x2
)

var (
	iidIPropertyStore = guid{0x886D8EEB, 0x8CF2, 0x4446, [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}
	appUserModelFmtid = guid{0x9F4C2855, 0x9F79, 0x4B39, [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}

	pkeyRelaunchCommand     = propertyKey{appUserModelFmtid, 2}
	pkeyRelaunchIcon        = propertyKey{appUserModelFmtid, 3}
	pkeyRelaunchDisplayName = propertyKey{appUserModelFmtid, 4}
	pkeyAppID               = propertyKey{appUserModelFmtid, 5}
)

// propertyStore is the IPropertyStore of a window.
type propertyStore struct{ p unsafe.Pointer }

// method returns the i-th function of the interface (0 to 2 are the ones
// of IUnknown).
func (s propertyStore) method(i uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(s.p)
	return *(*uintptr)(unsafe.Add(vtbl, i*unsafe.Sizeof(uintptr(0))))
}

func (s propertyStore) release() { syscall.SyscallN(s.method(2), uintptr(s.p)) }

// get reads a string property ("" when absent).
func (s propertyStore) get(key *propertyKey) string {
	var v propVariant
	if hr, _, _ := syscall.SyscallN(s.method(5), uintptr(s.p), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))); hr != 0 {
		return ""
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.vt != vtLPWSTR || v.val == nil {
		return ""
	}
	return utf16PtrToString(v.val)
}

// set writes a string property.
func (s propertyStore) set(key *propertyKey, value string) bool {
	p, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return false
	}
	v := propVariant{vt: vtLPWSTR, val: unsafe.Pointer(p)}
	hr, _, _ := syscall.SyscallN(s.method(6), uintptr(s.p), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(p)
	return hr == 0
}

func (s propertyStore) commit() bool {
	hr, _, _ := syscall.SyscallN(s.method(7), uintptr(s.p))
	return hr == 0
}

// windowStore returns the property store of a window, to release.
func windowStore(hwnd uintptr) (propertyStore, bool) {
	var p unsafe.Pointer
	hr, _, _ := procSHGetPropertyStoreForWindow.Call(hwnd, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&p)))
	if hr != 0 || p == nil {
		return propertyStore{}, false
	}
	return propertyStore{p}, true
}

// utf16PtrToString reads a string ending with a zero.
func utf16PtrToString(p unsafe.Pointer) string {
	n := 0
	for *(*uint16)(unsafe.Add(p, 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(p), n))
}

// withCOM runs fn on a thread of its own where COM is initialised, as the
// property stores of the windows want.
func withCOM(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThread); int32(hr) >= 0 {
		defer procCoUninitialize.Call()
	}
	fn()
}

// setIdentity gives a window the identity of Cinearr: the command that
// starts it again, its name and icon once pinned, and its AppUserModelID
// (set last, once the others are there). It must run on a thread where
// COM is initialised.
func setIdentity(hwnd uintptr, exe string) bool {
	s, ok := windowStore(hwnd)
	if !ok {
		return false
	}
	defer s.release()
	if s.get(&pkeyAppID) == AppID {
		return true
	}
	ok = s.set(&pkeyRelaunchCommand, `"`+exe+`"`) &&
		s.set(&pkeyRelaunchDisplayName, "Cinearr") &&
		s.set(&pkeyRelaunchIcon, exe+",0") &&
		s.set(&pkeyAppID, AppID)
	return s.commit() && ok
}

// appWindows lists the windows of the browser of profileDir that can have a
// taskbar button. The browser is found through its profile, never through
// the process Cinearr started: that one may hand the window over and end,
// and its number go to another program.
func appWindows(profileDir string) []uintptr {
	pid := profileBrowser(profileDir)
	if pid == 0 {
		return nil
	}
	var out []uintptr
	for _, h := range topWindows() {
		if windowPID(h) != pid || windowClass(h) != "Chrome_WidgetWin_1" {
			continue
		}
		if o, _, _ := procGetWindow.Call(h, gwOwner); o != 0 {
			continue // a menu, a popup
		}
		out = append(out, h)
	}
	return out
}

// keepIdentity gives the identity of Cinearr to the windows of its profile
// as they appear, for as long as Cinearr runs: often while the window is
// being created (the browser sets its own identity on it), then every few
// seconds (a window the browser shows later).
func keepIdentity(profileDir string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	go withCOM(func() {
		start := time.Now()
		for {
			for _, h := range appWindows(profileDir) {
				setIdentity(h, exe)
			}
			if time.Since(start) < 30*time.Second {
				time.Sleep(300 * time.Millisecond)
			} else {
				time.Sleep(5 * time.Second)
			}
		}
	})
}

// ShowProfileWindow brings forward the window of the browser that uses
// profileDir (the window of a Cinearr already running) and reports whether
// there was one: Cinearr started again from its shortcut shows it rather
// than opening a second window.
func ShowProfileWindow(profileDir string) bool {
	pid := profileBrowser(profileDir)
	if pid == 0 {
		return false
	}
	h := mainWindow(map[uint32]bool{pid: true})
	if h == 0 {
		return false
	}
	foreground(h)
	return true
}
