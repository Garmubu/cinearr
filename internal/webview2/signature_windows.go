package webview2

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	wintrust               = syscall.NewLazyDLL("wintrust.dll")
	crypt32                = syscall.NewLazyDLL("crypt32.dll")
	procWinVerifyTrust     = wintrust.NewProc("WinVerifyTrust")
	procProviderData       = wintrust.NewProc("WTHelperProvDataFromStateData")
	procSigner             = wintrust.NewProc("WTHelperGetProvSignerFromChain")
	procSignerCertificate  = wintrust.NewProc("WTHelperGetProvCertFromChain")
	procCertificateName    = crypt32.NewProc("CertGetNameStringW")
	procVerifyChainPolicy  = crypt32.NewProc("CertVerifyCertificateChainPolicy")
	genericVerify          = guid{0x00aac56b, 0xcd44, 0x11d0, [8]byte{0x8c, 0xc2, 0x00, 0xc0, 0x4f, 0xc2, 0x95, 0xee}}
	organisation           = []byte("2.5.4.10\x00") // X.520, "O" of a certificate
	policyMicrosoftRoot    = uintptr(7)             // CERT_CHAIN_POLICY_MICROSOFT_ROOT
	microsoftProductsRoots = uint32(0x00020000)     // MICROSOFT_ROOT_CERT_CHAIN_POLICY_CHECK_APPLICATION_ROOT_FLAG
)

// trustFile and trustData are WINTRUST_FILE_INFO and WINTRUST_DATA.
type trustFile struct {
	size uint32
	path *uint16
	file syscall.Handle
	_    *guid
}

type trustData struct {
	size                uint32
	policy, sip         uintptr
	ui, revocation      uint32
	choice              uint32
	file                *trustFile
	action              uint32
	state               uintptr
	url                 *uint16
	flags, context      uint32
	signatureParameters uintptr
}

// signer is the start of CRYPT_PROVIDER_SGNR.
type signer struct {
	size         uint32
	verified     [2]uint32
	certificates uint32
	chain        unsafe.Pointer
	kind         uint32
	info         unsafe.Pointer
	err          uint32
	counters     uint32
	counter      unsafe.Pointer
	context      unsafe.Pointer // PCCERT_CHAIN_CONTEXT
}

// certificate is the start of CRYPT_PROVIDER_CERT.
type certificate struct {
	_       uint32
	context unsafe.Pointer // PCCERT_CONTEXT
}

// signedByMicrosoft checks the signature of the program path, open as f: it
// is whole, and signed by Microsoft with a certificate that comes from the
// own authority of Microsoft.
func signedByMicrosoft(path string, f syscall.Handle) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	file := &trustFile{path: p, file: f}
	file.size = uint32(unsafe.Sizeof(*file))
	const (
		uiNone, choiceFile         = 2, 1
		actionVerify, actionClose  = 1, 2
		noWindow                   = ^uintptr(0)
		offlineRevocation          = 0x1000 // WTD_CACHE_ONLY_URL_RETRIEVAL
		nameAttribute, nameMaximum = 3, 256
	)
	d := &trustData{ui: uiNone, choice: choiceFile, file: file, action: actionVerify, flags: offlineRevocation}
	d.size = uint32(unsafe.Sizeof(*d))
	hr, _, _ := procWinVerifyTrust.Call(noWindow, uintptr(unsafe.Pointer(&genericVerify)), uintptr(unsafe.Pointer(d)))
	defer func() {
		d.action = actionClose
		procWinVerifyTrust.Call(noWindow, uintptr(unsafe.Pointer(&genericVerify)), uintptr(unsafe.Pointer(d)))
		runtime.KeepAlive(file)
	}()
	if uint32(hr) != 0 {
		return &Error{"signature", uint32(hr)}
	}
	var s *signer
	provider, _, _ := procProviderData.Call(d.state)
	if provider != 0 {
		r, _, _ := procSigner.Call(provider, 0, 0, 0)
		s = *(**signer)(unsafe.Pointer(&r))
	}
	if s == nil || s.context == nil {
		return fmt.Errorf("signature: no signer")
	}
	r, _, _ := procSignerCertificate.Call(uintptr(unsafe.Pointer(s)), 0)
	c := *(**certificate)(unsafe.Pointer(&r))
	if c == nil || c.context == nil {
		return fmt.Errorf("signature: no certificate")
	}
	name := make([]uint16, nameMaximum)
	procCertificateName.Call(uintptr(c.context), nameAttribute, 0, uintptr(unsafe.Pointer(&organisation[0])), uintptr(unsafe.Pointer(&name[0])), nameMaximum)
	if o := syscall.UTF16ToString(name); o != "Microsoft Corporation" {
		return fmt.Errorf("signature: signed by %q", o)
	}
	para := struct {
		size, flags uint32
		extra       uintptr
	}{flags: microsoftProductsRoots}
	para.size = uint32(unsafe.Sizeof(para))
	status := struct {
		size, err      uint32
		chain, element int32
		extra          uintptr
	}{}
	status.size = uint32(unsafe.Sizeof(status))
	ok, _, _ := procVerifyChainPolicy.Call(policyMicrosoftRoot, uintptr(s.context), uintptr(unsafe.Pointer(&para)), uintptr(unsafe.Pointer(&status)))
	if ok == 0 || status.err != 0 {
		return &Error{"signature: not from the authority of Microsoft", status.err}
	}
	return nil
}
