//go:build linux && (amd64 || arm64)

package seen

import (
	"os"
	"syscall"
	"unsafe"
)

// W_OK permits creation in an append-only directory but not replacement.
// Leave any extended attributes (including default ACLs) and filesystems
// without these queries to the normal save.
func plainMetadata(f *os.File) bool {
	const (
		getFlags   = 0x80086601 // FS_IOC_GETFLAGS on amd64 and arm64
		immutable  = 0x10       // FS_IMMUTABLE_FL
		appendOnly = 0x20       // FS_APPEND_FL
	)
	var flags uint64
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), getFlags, uintptr(unsafe.Pointer(&flags)))
	if err != 0 || flags&(immutable|appendOnly) != 0 {
		return false
	}
	n, _, err := syscall.Syscall(syscall.SYS_FLISTXATTR, f.Fd(), 0, 0)
	return err == 0 && n == 0
}
