//go:build darwin

package seen

import (
	"os"
	"syscall"
	"unsafe"
)

// An inherit-only ACL can let us change the old file and even delete it,
// yet deny renaming the new temp. Check both file and parent. Ask for the
// full result size, so a truncated ACL can never look like an absent one.
func plainMetadata(f *os.File) bool {
	// sys/attr.h: ATTR_CMN_FLAGS and ATTR_CMN_EXTENDED_SECURITY.
	attrs := struct {
		count, reserved              uint16
		common, vol, dir, file, fork uint32
	}{count: 5, common: 0x00040000 | 0x00400000}
	var result struct {
		size, flags, offset, aclBytes uint32
	}
	const reportFullSize = 4 // FSOPT_REPORT_FULLSIZE
	_, _, err := syscall.Syscall6(syscall.SYS_FGETATTRLIST, f.Fd(),
		uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&result)), unsafe.Sizeof(result), reportFullSize, 0)
	if err != 0 || result.size != 16 || result.flags != 0 || result.aclBytes != 0 {
		return false
	}
	// macOS also marks freshly created files with its own provenance.
	// A longer list overflows this buffer and falls back to replacement.
	const provenance = "com.apple.provenance\x00"
	var names [len(provenance)]byte
	n, _, err := syscall.Syscall6(syscall.SYS_FLISTXATTR, f.Fd(),
		uintptr(unsafe.Pointer(&names)), unsafe.Sizeof(names), 0, 0, 0)
	return err == 0 && (n == 0 || n == unsafe.Sizeof(names) && string(names[:]) == provenance)
}
