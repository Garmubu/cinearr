package webview2

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// The component is installed and updated by the updater of Edge, which
// keeps what it installed in the registry, for the computer or for the
// user. The key of WebView2 is given by the documentation of Microsoft.
const (
	clientsKey = `Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	stateKey   = `Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
)

// Installed returns the version of WebView2 on this computer, "" when it is
// missing.
func Installed() string {
	v, _ := installed()
	return v
}

// installed returns the version of WebView2 and its library.
func installed() (version, dll string) {
	arch := map[string]string{"amd64": "x64", "386": "x86", "arm64": "arm64"}[runtime.GOARCH]
	for _, root := range []syscall.Handle{syscall.HKEY_LOCAL_MACHINE, syscall.HKEY_CURRENT_USER} {
		version = registryText(root, clientsKey, "pv")
		folder := registryText(root, stateKey, "EBWebView")
		if version == "" || version == "0.0.0.0" || !filepath.IsAbs(folder) {
			continue
		}
		dll = filepath.Join(folder, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
		if st, err := os.Stat(dll); err == nil && !st.IsDir() {
			return version, dll
		}
	}
	return "", ""
}

// registryText reads a text of the registry of the 32-bit programs, the one
// of the updater of Edge ("" when absent).
func registryText(root syscall.Handle, key, name string) string {
	path := `SOFTWARE\WOW6432Node\` + key
	if root == syscall.HKEY_CURRENT_USER {
		path = `Software\` + key
	}
	k, err1 := syscall.UTF16PtrFromString(path)
	n, err2 := syscall.UTF16PtrFromString(name)
	if err1 != nil || err2 != nil {
		return ""
	}
	var h syscall.Handle
	if syscall.RegOpenKeyEx(root, k, 0, syscall.KEY_READ, &h) != nil {
		return ""
	}
	defer syscall.RegCloseKey(h)
	var typ uint32
	buf := make([]uint16, 1024)
	size := uint32(2 * len(buf))
	if syscall.RegQueryValueEx(h, n, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil || typ != syscall.REG_SZ {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}
