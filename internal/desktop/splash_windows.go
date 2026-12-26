package desktop

import (
	"bytes"
	"image"
	"image/png"
	"time"
	"unsafe"

	"cinearr/packaging/icons"
)

// The small window of the start (splash.go) on the screen: a layered window,
// whose corners are clear.

const splashClass = "CinearrStart"

var (
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
)

type bitmapHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	imageSize     uint32
	xDots, yDots  int32
	used, useful  uint32
}

// splash shows the small window until end or quit, for limit at most. It
// tells whether end came.
func splash(end, quit <-chan struct{}, limit time.Duration) bool {
	registerClasses()
	on := screen{right: 1920, bottom: 1080, dpi: 96}
	for _, s := range screens() {
		if s.primary {
			on = s
		}
	}
	scale := float64(on.dpi) / 96
	logo, _ := png.Decode(bytes.NewReader(icons.PNG))
	base := splashBase(logo, scale)
	frame := image.NewRGBA(base.Rect)
	side := base.Rect.Dx()

	const (
		popup, layered, appWindow = 0x80000000, 0x00080000, 0x00040000
		premultiplied             = 0x01ff0000 // BLENDFUNCTION: source over, opaque, with its alpha
		useAlpha                  = 2
	)
	hwnd, _, _ := procCreateWindowEx.Call(layered|appWindow, uintptr(unsafe.Pointer(text(splashClass))), uintptr(unsafe.Pointer(text("Cinearr"))), popup,
		0, 0, 0, 0, 0, 0, instance(), 0)
	defer procDestroyWindow.Call(hwnd)
	setIcons(hwnd, on.dpi)

	desk, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, desk)
	dc, _, _ := procCreateCompatibleDC.Call(desk)
	defer procDeleteDC.Call(dc)
	head := bitmapHeader{width: int32(side), height: -int32(side), planes: 1, bits: 32}
	head.size = uint32(unsafe.Sizeof(head))
	var bits unsafe.Pointer
	bitmap, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&head)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		return waitFor(end, quit, limit)
	}
	defer procDeleteObject.Call(bitmap)
	previous, _, _ := procSelectObject.Call(dc, bitmap)
	defer procSelectObject.Call(dc, previous)
	pixels := unsafe.Slice((*byte)(bits), 4*side*side)

	at := [2]int32{on.left + (on.right-on.left-int32(side))/2, on.top + (on.bottom-on.top-int32(side))/2}
	size := [2]int32{int32(side), int32(side)}
	origin := [2]int32{}
	blend := uint32(premultiplied)
	start, shown := time.Now(), false
	for time.Since(start) < limit {
		select {
		case <-end:
			return true
		case <-quit:
			return false
		default:
		}
		splashFrame(frame, base, scale, time.Since(start).Seconds())
		for i := 0; i < len(pixels); i += 4 {
			pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = frame.Pix[i+2], frame.Pix[i+1], frame.Pix[i], frame.Pix[i+3]
		}
		procUpdateLayeredWindow.Call(hwnd, desk, uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), useAlpha)
		if !shown {
			shown = true
			procShowWindow.Call(hwnd, swShowNormal)
			foreground(hwnd)
		}
		pumpWaiting()
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// waitFor is splash without its window.
func waitFor(end, quit <-chan struct{}, limit time.Duration) bool {
	select {
	case <-end:
		return true
	case <-quit:
	case <-time.After(limit):
	}
	return false
}
