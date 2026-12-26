package webview2

import (
	"fmt"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	ole32             = syscall.NewLazyDLL("ole32.dll")
	procCoTaskMemFree = ole32.NewProc("CoTaskMemFree")
)

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

var (
	iidUnknown      = guid{0, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidEnvironment  = guid{0xb96d755e, 0x0319, 0x4e92, [8]byte{0xa2, 0x96, 0x23, 0x43, 0x6f, 0x46, 0xa1, 0xfc}}
	iidController2  = guid{0xc979903e, 0xd4ca, 0x4228, [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}
	iidEnvironmentH = guid{0x4e8a3389, 0xc9d8, 0x4bd2, [8]byte{0xb6, 0xb5, 0x12, 0x4f, 0xee, 0x6c, 0xc1, 0x4d}}
	iidControllerH  = guid{0x6c4819f3, 0xc9b7, 0x4260, [8]byte{0x81, 0x27, 0xc9, 0xf5, 0xbd, 0xe7, 0xf6, 0x8c}}
	iidNavigationH  = guid{0x9adbe429, 0xf36d, 0x432b, [8]byte{0x9d, 0xdc, 0xf8, 0x88, 0x1f, 0xbd, 0x76, 0xe3}}
	iidSourceH      = guid{0x3c067f9f, 0x5388, 0x4772, [8]byte{0x8b, 0x48, 0x79, 0xf7, 0xef, 0x1a, 0xb3, 0x7c}}
	iidNewWindowH   = guid{0xd4c185fe, 0xc81c, 0x4989, [8]byte{0x97, 0xaf, 0x2d, 0x3f, 0xa7, 0xab, 0x56, 0x51}}
	iidFailedH      = guid{0x79e0aea4, 0x990b, 0x42d9, [8]byte{0xaa, 0x1d, 0x0f, 0xcc, 0x2e, 0x5b, 0xc7, 0xf1}}
	iidTitleH       = guid{0xf5f2b923, 0x953e, 0x4042, [8]byte{0x9f, 0x95, 0xf3, 0xa1, 0x18, 0xe1, 0xaf, 0xd4}}
	iidKeyH         = guid{0xb29c7e28, 0xfa79, 0x41a8, [8]byte{0x8e, 0x44, 0x65, 0x81, 0x1c, 0x76, 0xdc, 0xb2}}
	iidZoomH        = guid{0xb52d71d6, 0xc4df, 0x4543, [8]byte{0xa9, 0x0c, 0x64, 0xa3, 0xe6, 0x0f, 0x38, 0xcb}}
)

// Results of the COM functions.
const (
	sOK          = 0
	eNoInterface = 0x80004002
	ePointer     = 0x80004003
)

// Error is a failure of WebView2, as the system numbers it.
type Error struct {
	What string
	Code uint32
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %v (0x%08x)", e.What, syscall.Errno(e.Code), e.Code)
}

func check(what string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return &Error{what, uint32(hr)}
}

// object is a COM object of WebView2, called through the table of its
// methods.
type object struct{ methods *[128]uintptr }

// call calls the i-th method, the first three being those of IUnknown.
//
//go:uintptrescapes
func (o *object) call(i int, args ...uintptr) uintptr {
	hr, _, _ := syscall.SyscallN(o.methods[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return hr
}

func (o *object) release() {
	if o != nil {
		o.call(2)
	}
}

// as asks for another interface of the object, to release (nil: this
// version of WebView2 does not have it).
func (o *object) as(iid *guid) *object {
	var out *object
	if hr := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))); hr != sOK {
		return nil
	}
	return out
}

// text reads a string property.
func (o *object) text(method int) string {
	var p *uint16
	if hr := o.call(method, uintptr(unsafe.Pointer(&p))); hr != sOK || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return string(utf16.Decode(unsafe.Slice(p, n)))
}

// number reads a property of 32 bits (a BOOL, an enumeration, an UINT32).
func (o *object) number(method int) uint32 {
	var v uint32
	o.call(method, uintptr(unsafe.Pointer(&v)))
	return v
}

// handler is a COM object of ours, called by WebView2 for an event or the
// end of an operation. The handlers are few and live as long as the
// program: they are not counted.
type handler struct {
	methods *[4]uintptr
	iid     *guid
	call    func(a uintptr, b *object)
}

var (
	handlers       []*handler // kept from the garbage collector
	handlerMethods = [4]uintptr{
		syscall.NewCallback(func(h *handler, iid *guid, out *unsafe.Pointer) uintptr {
			if out == nil {
				return ePointer
			}
			if *iid != iidUnknown && *iid != *h.iid {
				*out = nil
				return eNoInterface
			}
			*out = unsafe.Pointer(h)
			return sOK
		}),
		syscall.NewCallback(func(*handler) uintptr { return 1 }),
		syscall.NewCallback(func(*handler) uintptr { return 1 }),
		syscall.NewCallback(func(h *handler, a uintptr, b *object) uintptr {
			h.call(a, b)
			return sOK
		}),
	}
)

// newHandler makes a handler: a and b are the arguments of its method
// Invoke, the sender and what it tells for an event, the result and the
// object made for the end of an operation.
func newHandler(iid *guid, call func(a uintptr, b *object)) uintptr {
	h := &handler{&handlerMethods, iid, call}
	handlers = append(handlers, h)
	return uintptr(unsafe.Pointer(h))
}
