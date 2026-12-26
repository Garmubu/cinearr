package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"cinearr/internal/webview2"
	"cinearr/packaging/icons"
)

// What the window of Cinearr uses of Windows.

var (
	gdi32  = syscall.NewLazyDLL("gdi32.dll")
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")
	shcore = syscall.NewLazyDLL("shcore.dll")

	procRegisterClassEx     = user32.NewProc("RegisterClassExW")
	procCreateWindowEx      = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procDefWindowProc       = user32.NewProc("DefWindowProcW")
	procGetMessage          = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessage     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procSendMessage         = user32.NewProc("SendMessageW")
	procUpdateWindow        = user32.NewProc("UpdateWindow")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procIsZoomed            = user32.NewProc("IsZoomed")
	procSetFocus            = user32.NewProc("SetFocus")
	procGetFocus            = user32.NewProc("GetFocus")
	procGetKeyState         = user32.NewProc("GetKeyState")
	procSetWindowText       = user32.NewProc("SetWindowTextW")
	procSetTimer            = user32.NewProc("SetTimer")
	procKillTimer           = user32.NewProc("KillTimer")
	procGetWindowLong       = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLong       = user32.NewProc("SetWindowLongPtrW")
	procGetWindowPlacement  = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement  = user32.NewProc("SetWindowPlacement")
	procMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procLoadImage           = user32.NewProc("LoadImageW")
	procLoadCursor          = user32.NewProc("LoadCursorW")
	procCreateIcon          = user32.NewProc("CreateIconFromResourceEx")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetricsForDpi")
	procSetThreadDPIContext = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procSetWindowAttribute  = dwmapi.NewProc("DwmSetWindowAttribute")
	procGetDPIForMonitor    = shcore.NewProc("GetDpiForMonitor")
	procSetProcessAppID     = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	windowProcCallback      = sync.OnceValue(func() uintptr { return syscall.NewCallback(windowProc) })
	registerClasses         = sync.OnceFunc(registerWindowClasses)
	enumScreensCallback     = sync.OnceValue(func() uintptr { return syscall.NewCallback(enumScreen) })
	screensFound            []screen
	screensMu               sync.Mutex
	dpiPerMonitorV2         = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, -4
	anyProcess              = ^uintptr(0) // ASFW_ANY
)

const (
	wmDestroy       = 0x0002
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmSetFocus      = 0x0007
	wmEndSession    = 0x0016
	wmSettingChange = 0x001a
	wmSetIcon       = 0x0080
	wmNCActivate    = 0x0086
	wmTimer         = 0x0113
	wmExitSizeMove  = 0x0232
	wmDPIChanged    = 0x02e0
	wmPending       = 0x8001 // WM_APP and up: ours

	timerReady = 1

	// colours of the title bar, 0xRRGGBB, as the browser drew it: with light
	// or dark applications, in front or not
	lightFront, lightBehind = 0xd3e3fd, 0xdde3e9
	darkFront, darkBehind   = 0x000000, 0x161616

	sizeMinimized = 1
	sizeMaximized = 2

	swShowNormal    = 1
	swShowMaximized = 3

	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	wsOverlappedWindow = 0x00cf0000
	wsClipChildren     = 0x02000000
	gwlStyle           = ^uintptr(15) // -16

	vkControl = 0x11
	vkMenu    = 0x12 // Alt
	vkEscape  = 0x1b
	vkNumpad0 = 0x60
	vkF11     = 0x7a
)

type windowClassEx struct {
	size, style             uint32
	proc                    uintptr
	classExtra, windowExtra int32
	instance                uintptr
	icon, cursor, brush     uintptr
	menu, name              *uint16
	smallIcon               uintptr
}

type windowPlacement struct {
	length, flags, show uint32
	min, max            [2]int32
	normal              webview2.Rect
}

type monitorInfo struct {
	size    uint32
	monitor webview2.Rect
	work    webview2.Rect
	flags   uint32
}

type windowMessage struct {
	hwnd    uintptr
	message uint32
	wp, lp  uintptr
	time    uint32
	x, y    int32
	private uint32
}

// text converts a string for Windows.
func text(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p = new(uint16)
	}
	return p
}

func instance() uintptr {
	h, _, _ := procGetModuleHandle.Call(0)
	return h
}

func registerWindowClasses() {
	const (
		redraw = 0x0003 // CS_HREDRAW | CS_VREDRAW
		arrow  = 32512
	)
	cursor, _, _ := procLoadCursor.Call(0, arrow)
	brush, _, _ := procCreateSolidBrush.Call(uintptr(colourRef(background)))
	for _, name := range []string{windowClass, markClass, splashClass} {
		c := windowClassEx{proc: windowProcCallback(), instance: instance(), cursor: cursor, name: text(name)}
		c.size = uint32(unsafe.Sizeof(c))
		if name == windowClass {
			c.style, c.brush = redraw, brush
		}
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&c)))
	}
}

// windowProc receives the messages of our windows.
func windowProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	w := own.Load()
	if w == nil || windowClassOf(hwnd) != windowClass {
		if msg == wmClose {
			return 0 // the small window of the start, the hidden one
		}
		return defaultProc(hwnd, msg, wp, lp)
	}
	return w.message(hwnd, msg, wp, lp)
}

func defaultProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProc.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

// pump runs the thread of the window until PostQuitMessage.
func pump() {
	var m windowMessage
	for {
		if r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// pumpWaiting handles the messages already there.
func pumpWaiting() {
	const remove = 1
	var m windowMessage
	for {
		if r, _, _ := procPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, remove); r == 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// waitProcess waits up to timeout for a process to end, on the thread of
// the window.
func waitProcess(pid uint32, timeout time.Duration) {
	if pid == 0 {
		return
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	for end := time.Now().Add(timeout); time.Now().Before(end); {
		pumpWaiting()
		if ev, _ := syscall.WaitForSingleObject(h, 20); ev == syscall.WAIT_OBJECT_0 {
			return
		}
	}
}

func clientRect(hwnd uintptr) webview2.Rect {
	var r webview2.Rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

// monitorOf is the whole screen a window is on.
func monitorOf(hwnd uintptr) webview2.Rect {
	const nearest = 2
	m, _, _ := procMonitorFromWindow.Call(hwnd, nearest)
	var info monitorInfo
	info.size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfo.Call(m, uintptr(unsafe.Pointer(&info)))
	return info.monitor
}

// screens lists the screens, in pixels (on a thread that sees them so).
func screens() []screen {
	screensMu.Lock()
	defer screensMu.Unlock()
	screensFound = nil
	procEnumDisplayMonitors.Call(0, 0, enumScreensCallback(), 0)
	return screensFound
}

func enumScreen(monitor, _, _, _ uintptr) uintptr {
	var info monitorInfo
	info.size = uint32(unsafe.Sizeof(info))
	if r, _, _ := procGetMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info))); r == 0 {
		return 1
	}
	x, y := uint32(96), uint32(96)
	procGetDPIForMonitor.Call(monitor, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
	screensFound = append(screensFound, screen{info.work.Left, info.work.Top, info.work.Right, info.work.Bottom, int32(x), info.flags&1 != 0})
	return 1
}

// colourRef converts 0xRRGGBB to a COLORREF.
func colourRef(rgb uint32) uint32 { return rgb>>16&0xff | rgb&0xff00 | rgb&0xff<<16 }

// setIcons gives a window the logo of Cinearr: the icon of the program, or
// the one built in (a build without the Windows resources has none).
func setIcons(hwnd uintptr, dpi int32) {
	const (
		smallWidth, bigWidth = 49, 11 // SM_CXSMICON, SM_CXICON
		imageIcon            = 1
		version              = 0x00030000
	)
	for kind, metric := range []uintptr{smallWidth, bigWidth} {
		side, _, _ := procGetSystemMetrics.Call(metric, uintptr(dpi))
		h, _, _ := procLoadImage.Call(instance(), uintptr(unsafe.Pointer(text("APP"))), imageIcon, side, side, 0)
		if h == 0 {
			h, _, _ = procCreateIcon.Call(uintptr(unsafe.Pointer(&icons.PNG[0])), uintptr(len(icons.PNG)), 1, version, side, side, 0)
		}
		if h != 0 {
			procSendMessage.Call(hwnd, wmSetIcon, uintptr(kind), h)
		}
	}
}

// paint gives the title bar the colours the browser gave it, light or dark
// as the applications of the user; the accent colour is kept when the user
// wants it on the title bars.
func (w *Window) paint(active bool) {
	const darkMode, captionColour = 20, 35 // DWMWA_USE_IMMERSIVE_DARK_MODE, DWMWA_CAPTION_COLOR
	const themes = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	set := func(attribute uintptr, v uint32) {
		procSetWindowAttribute.Call(w.hwnd.Load(), attribute, uintptr(unsafe.Pointer(&v)), 4)
	}
	isDark := userNumber(themes, "AppsUseLightTheme", 1) == 0
	front, behind, mode := uint32(lightFront), uint32(lightBehind), uint32(0)
	if isDark {
		front, behind, mode = darkFront, darkBehind, 1
	}
	set(darkMode, mode)
	switch {
	case active && userNumber(`Software\Microsoft\Windows\DWM`, "ColorPrevalence", 0) == 1:
		set(captionColour, 0xffffffff) // DWMWA_COLOR_DEFAULT
	case active:
		set(captionColour, colourRef(front))
	default:
		set(captionColour, colourRef(behind))
	}
}

// userNumber reads a number of the settings of the user.
func userNumber(key, name string, missing uint32) uint32 {
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, text(key), 0, syscall.KEY_READ, &h) != nil {
		return missing
	}
	defer syscall.RegCloseKey(h)
	var typ, v uint32
	size := uint32(4)
	if syscall.RegQueryValueEx(h, text(name), nil, &typ, (*byte)(unsafe.Pointer(&v)), &size) != nil || typ != syscall.REG_DWORD {
		return missing
	}
	return v
}

// makeMark makes the hidden window that names the data folder whose window
// this process draws.
func makeMark(dataDir string) uintptr {
	registerClasses()
	h, _, _ := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(text(markClass))), uintptr(unsafe.Pointer(text(markOf(dataDir)))), 0, 0, 0, 0, 0, hwndMessage, 0, 0, 0)
	return h
}

func markOf(dataDir string) string {
	if d, err := filepath.Abs(dataDir); err == nil {
		dataDir = d
	}
	return filepath.Clean(dataDir)
}

// drawer returns the other process that draws the window of dataDir, or 0.
func drawer(dataDir string) uint32 {
	want := markOf(dataDir)
	var h uintptr
	for {
		h, _, _ = procFindWindowEx.Call(hwndMessage, h, uintptr(unsafe.Pointer(text(markClass))), 0)
		if h == 0 {
			return 0
		}
		if pid := windowPID(h); strings.EqualFold(windowName(h), want) && pid != uint32(os.Getpid()) {
			return pid
		}
	}
}
