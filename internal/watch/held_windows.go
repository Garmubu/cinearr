package watch

import (
	"errors"

	"golang.org/x/sys/windows"
)

// InUse reports whether err is that of a file that another program keeps for itself.
func InUse(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// Held reports whether another program that has the file p open keeps it from being
// renamed, replaced or deleted.
func Held(p string) bool {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return false
	}
	handle, err := windows.CreateFile(name, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil {
		_ = windows.CloseHandle(handle)
	}
	return InUse(err)
}
