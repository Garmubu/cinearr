package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"cinearr/internal/diag"
)

// Notifications of Windows, through the interfaces of the Windows Runtime
// (Windows.UI.Notifications), without cgo nor DLL. Windows shows them, with
// its sound, by the rules of its settings and of "Do not disturb".

var (
	combase                    = syscall.NewLazyDLL("combase.dll")
	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoActivateInstance     = combase.NewProc("RoActivateInstance")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
)

var (
	iidUnknown             = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidAgileObject         = guid{0x94EA2B94, 0xE9CC, 0x49E0, [8]byte{0xC0, 0xFF, 0xEE, 0x64, 0xCA, 0x8F, 0x5B, 0x90}}
	iidXMLDocument         = guid{0xF7F3A506, 0x1E87, 0x42D6, [8]byte{0xBC, 0xFB, 0xB8, 0xC8, 0x09, 0xFA, 0x54, 0x94}}
	iidXMLDocumentIO       = guid{0x6CD0E74E, 0xEE65, 0x4489, [8]byte{0x9E, 0xBF, 0xCA, 0x43, 0xE8, 0x7B, 0xA6, 0x37}}
	iidNotificationManager = guid{0x50AC103F, 0xD235, 0x4598, [8]byte{0xBB, 0xEF, 0x98, 0xFE, 0x4D, 0x1A, 0x3A, 0xD4}} // IToastNotificationManagerStatics
	iidNotificationFactory = guid{0x04124B20, 0x82C6, 0x4229, [8]byte{0xB1, 0x09, 0xFD, 0x9E, 0xD4, 0x66, 0x2B, 0x53}} // IToastNotificationFactory
	iidActivated           = guid{0xAB54DE2D, 0x97D9, 0x5528, [8]byte{0xB6, 0xAD, 0x10, 0x5A, 0xFE, 0x15, 0x65, 0x30}} // TypedEventHandler<ToastNotification, Object>
	iidFailed              = guid{0x95E3E803, 0xC969, 0x5E3A, [8]byte{0x97, 0x53, 0xEA, 0x2A, 0xD2, 0x2A, 0x9A, 0x33}} // TypedEventHandler<ToastNotification, ToastFailedEventArgs>
)

// The methods used, by their place in the table of their interface: the first
// three are those of IUnknown, the next three those of IInspectable.
const (
	loadXML          = 6  // IXmlDocumentIO
	createNotifier   = 7  // IToastNotificationManagerStatics.CreateToastNotifierWithId
	createToast      = 6  // IToastNotificationFactory
	showToast        = 6  // IToastNotifier
	addActivated     = 11 // IToastNotification
	addFailed        = 13
	failureErrorCode = 6 // IToastFailedEventArgs
)

// CanNotify reports whether Windows shows the notifications of Cinearr: it
// must know its identity (AppID), that the installer gives to the shortcut of
// the Start menu. The portable version has none.
func CanNotify() bool {
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Programs, windows.FOLDERID_CommonPrograms} {
		if dir, err := windows.KnownFolderPath(folder, 0); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "Cinearr.lnk")); err == nil {
				return true
			}
		}
	}
	return false
}

// notifications gives the requests to the thread of the notifications: it
// stays for as long as Cinearr runs, as Windows calls it back for the clicks.
var notifications = sync.OnceValue(func() chan<- func() {
	requests := make(chan func())
	go func() {
		runtime.LockOSThread()
		const multithreaded = 1
		procRoInitialize.Call(multithreaded)
		for f := range requests {
			f()
		}
	}()
	return requests
})

// Notify shows a notification; clicked is called when the user clicks on it.
func Notify(title, text string, clicked func()) error {
	done := make(chan error, 1)
	notifications() <- func() { done <- notify(notificationXML(title, text), clicked) }
	return <-done
}

func notify(content string, clicked func()) error {
	doc, err := activate("Windows.Data.Xml.Dom.XmlDocument", &iidXMLDocumentIO)
	if err != nil {
		return err
	}
	defer doc.release()
	s := newHString(content)
	defer s.delete()
	if err := failure("content", doc.call(loadXML, uintptr(s))); err != nil {
		return err
	}
	var xml *comObject
	if err := failure("content", doc.call(0, uintptr(unsafe.Pointer(&iidXMLDocument)), uintptr(unsafe.Pointer(&xml)))); err != nil {
		return err
	}
	defer xml.release()
	factory, err := factoryOf("Windows.UI.Notifications.ToastNotification", &iidNotificationFactory)
	if err != nil {
		return err
	}
	defer factory.release()
	var toast *comObject // never released: the clicks come through it
	if err := failure("notification", factory.call(createToast, uintptr(unsafe.Pointer(xml)), uintptr(unsafe.Pointer(&toast)))); err != nil {
		return err
	}
	var token int64
	if err := failure("click", toast.call(addActivated, newDelegate(&iidActivated, func(*comObject) { clicked() }), uintptr(unsafe.Pointer(&token)))); err != nil {
		return err
	}
	refused := newDelegate(&iidFailed, func(args *comObject) {
		var code uint32
		if args != nil {
			args.call(failureErrorCode, uintptr(unsafe.Pointer(&code)))
		}
		diag.Printf("notification: refused by Windows: %v", failure("notification", uintptr(code)))
	})
	if err := failure("failure", toast.call(addFailed, refused, uintptr(unsafe.Pointer(&token)))); err != nil {
		return err
	}
	manager, err := factoryOf("Windows.UI.Notifications.ToastNotificationManager", &iidNotificationManager)
	if err != nil {
		return err
	}
	defer manager.release()
	id := newHString(AppID)
	defer id.delete()
	var notifier *comObject
	if err := failure("identity", manager.call(createNotifier, uintptr(id), uintptr(unsafe.Pointer(&notifier)))); err != nil {
		return err
	}
	defer notifier.release()
	return failure("display", notifier.call(showToast, uintptr(unsafe.Pointer(toast))))
}

// ShowPage shows a page of the interface in front: in the window of this
// process, or in the default browser when it has none.
func ShowPage(url string) {
	w := own.Load()
	if w == nil || w.hwnd.Load() == 0 {
		_ = OpenBrowser(url)
		return
	}
	w.later(func() {
		if w.view != nil {
			w.view.Go(url)
		}
	})
	foreground(w.hwnd.Load())
}

// failure is the error of a call to the Windows Runtime, nil when it worked.
func failure(what string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s: %w (0x%08x)", what, syscall.Errno(uint32(hr)), uint32(hr))
}

// hstring is a string of the Windows Runtime.
type hstring uintptr

func newHString(s string) hstring {
	var h hstring
	u := utf16.Encode([]rune(s))
	if len(u) > 0 {
		procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&h)))
	}
	return h
}

func (h hstring) delete() { procWindowsDeleteString.Call(uintptr(h)) }

// comObject is an object of the Windows Runtime, called through the table of
// its methods.
type comObject struct{ methods *[32]uintptr }

//go:uintptrescapes
func (o *comObject) call(i int, args ...uintptr) uintptr {
	hr, _, _ := syscall.SyscallN(o.methods[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return hr
}

func (o *comObject) release() { o.call(2) }

// activate makes an object of a class, seen through one of its interfaces.
func activate(class string, iid *guid) (*comObject, error) {
	name := newHString(class)
	defer name.delete()
	var o, as *comObject
	hr, _, _ := procRoActivateInstance.Call(uintptr(name), uintptr(unsafe.Pointer(&o)))
	if err := failure(class, hr); err != nil {
		return nil, err
	}
	defer o.release()
	return as, failure(class, o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&as))))
}

// factoryOf returns what makes the objects of a class.
func factoryOf(class string, iid *guid) (*comObject, error) {
	name := newHString(class)
	defer name.delete()
	var o *comObject
	hr, _, _ := procRoGetActivationFactory.Call(uintptr(name), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&o)))
	return o, failure(class, hr)
}

// delegate is an object of ours that Windows calls for an event. They are few
// and live as long as the program: they are not counted.
type delegate struct {
	methods *[4]uintptr
	iid     *guid
	call    func(args *comObject)
}

var (
	delegates       []*delegate // kept from the garbage collector; used by the thread of the notifications only
	delegateMethods = sync.OnceValue(func() *[4]uintptr {
		return &[4]uintptr{
			syscall.NewCallback(func(d *delegate, iid *guid, out *unsafe.Pointer) uintptr {
				if out == nil {
					return 0x80004003 // E_POINTER
				}
				if *iid != iidUnknown && *iid != iidAgileObject && *iid != *d.iid {
					*out = nil
					return 0x80004002 // E_NOINTERFACE
				}
				*out = unsafe.Pointer(d)
				return 0
			}),
			syscall.NewCallback(func(*delegate) uintptr { return 1 }),
			syscall.NewCallback(func(*delegate) uintptr { return 1 }),
			syscall.NewCallback(func(d *delegate, _, args *comObject) uintptr {
				d.call(args)
				return 0
			}),
		}
	})
)

func newDelegate(iid *guid, call func(args *comObject)) uintptr {
	d := &delegate{delegateMethods(), iid, call}
	delegates = append(delegates, d)
	return uintptr(unsafe.Pointer(d))
}
