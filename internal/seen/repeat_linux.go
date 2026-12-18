//go:build linux && (amd64 || arm64)

package seen

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func plainMetadata(f *os.File) bool {
	if !replaceableAttributes(statxAttributes(f)) {
		return false
	}
	n, _, err := syscall.Syscall(syscall.SYS_FLISTXATTR, f.Fd(), 0, 0)
	return err == 0 && n == 0
}

// W_OK can allow creation but not replacement in an append-only
// directory. A bind-mounted file can be writable yet refuse a rename
// over it. Require the filesystem to report all three statx attributes.
func replaceableAttributes(flags, reported uint64) bool {
	const (
		immutable  = 0x10   // STATX_ATTR_IMMUTABLE
		appendOnly = 0x20   // STATX_ATTR_APPEND
		mountRoot  = 0x2000 // STATX_ATTR_MOUNT_ROOT
		check      = immutable | appendOnly | mountRoot
	)
	return reported&check == check && flags&check == 0
}

func statxAttributes(f *os.File) (flags, reported uint64) {
	// The frozen syscall package lacks statx on both release targets.
	trap := uintptr(332) // amd64
	if runtime.GOARCH == "arm64" {
		trap = 291
	}
	const (
		emptyPath  = 0x1000 // AT_EMPTY_PATH
		basicStats = 0x7ff  // STATX_BASIC_STATS
	)
	var empty byte
	// linux/stat.h fixes struct statx at 256 bytes. stx_attributes and
	// stx_attributes_mask are 64-bit fields at offsets 8 and 56.
	var buf [32]uint64
	_, _, err := syscall.Syscall6(trap, f.Fd(), uintptr(unsafe.Pointer(&empty)),
		emptyPath, basicStats, uintptr(unsafe.Pointer(&buf)), 0)
	if err != 0 {
		return 0, 0
	}
	return buf[1], buf[7]
}
