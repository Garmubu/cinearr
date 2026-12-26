//go:build windows

package desktop

import (
	"runtime"
	"syscall"
	"unsafe"
)

// The window of Cinearr has an application identity (an AppUserModelID, the
// one of the shortcut the installer creates), with the command that starts
// Cinearr again: the taskbar groups them, and once pinned the window starts
// Cinearr. The pins made when a browser drew the window have the same.

var (
	shell32                         = syscall.NewLazyDLL("shell32.dll")
	ole32                           = syscall.NewLazyDLL("ole32.dll")
	procSHGetPropertyStoreForWindow = shell32.NewProc("SHGetPropertyStoreForWindow")
	procCoInitializeEx              = ole32.NewProc("CoInitializeEx")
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
