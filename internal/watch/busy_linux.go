package watch

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Busy reports whether a program is writing the file p: the system then refuses a
// lease for reading. It is false when the system cannot tell (a file of someone else, a
// network folder).
func Busy(p string) bool {
	f, err := os.OpenFile(p, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if _, err = unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_RDLCK); err == nil {
		_, _ = unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_UNLCK)
		return false
	}
	var disk unix.Statfs_t
	if !errors.Is(err, unix.EAGAIN) || unix.Fstatfs(int(f.Fd()), &disk) != nil {
		return false
	}
	switch uint32(disk.Type) { // these refuse it for reasons of their own
	case unix.CIFS_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.NFS_SUPER_MAGIC:
		return false
	}
	return true
}
