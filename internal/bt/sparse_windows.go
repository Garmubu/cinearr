//go:build windows

package bt

import (
	"os"
	"syscall"
)

const fsctlSetSparse = 0x000900c4

// openFile opens a file of a torrent so that other programs may still
// read, rename or delete it while it seeds (the import moves it into the
// library).
func openFile(path string, write bool) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access, mode := uint32(syscall.GENERIC_READ), uint32(syscall.OPEN_EXISTING)
	if write {
		access |= syscall.GENERIC_WRITE
		mode = syscall.OPEN_ALWAYS
	}
	h, err := syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, mode, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// hardLinked reports that a file has other names on the disk.
func hardLinked(path string) bool {
	f, err := openFile(path, false)
	if err != nil {
		return false
	}
	defer f.Close()
	var d syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d) == nil && d.NumberOfLinks > 1
}

// sparse marks a new file sparse (NTFS): writing far in it does not fill
// it with zeros first.
func sparse(f *os.File) {
	var n uint32
	_ = syscall.DeviceIoControl(syscall.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &n, nil)
}
