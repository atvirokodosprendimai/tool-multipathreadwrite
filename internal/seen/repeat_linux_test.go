//go:build linux && (amd64 || arm64)

package seen

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

func requirePlainFixture(t *testing.T, f *os.File) {
	t.Helper()
	if n, err := syscall.Listxattr(f.Name(), nil); err != nil || n != 0 {
		t.Skipf("need a test location without extended attributes: %d bytes, %v", n, err)
	}
	var flags uint64
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x80086601, uintptr(unsafe.Pointer(&flags))); err != 0 {
		t.Skipf("test filesystem lacks FS_IOC_GETFLAGS: %v", err)
	}
}

// Replacing the ledger drops its own xattrs. Directory attributes can
// also change the permissions inherited by the replacement.
func TestARepeatedReadReplacesTheLedgerWithExtendedAttributes(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, parent := range []bool{false, true} {
		root := t.TempDir()
		path := plant(t, root, header+"\na  -  f\n")
		target := path
		if parent {
			target = filepath.Dir(path)
		}
		if err := syscall.Setxattr(target, "user.mrw_test", []byte("1"), 0); err != nil {
			t.Skipf("cannot set a test attribute: %v", err)
		}
		started := BeginRead(root)
		if err := started.Record(Ledger{"f": {SHA: "a"}}); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(path); err != nil || os.SameFile(started.before, fi) {
			t.Fatalf("did not replace ledger with attributes on %s: %v, %v", target, fi, err)
		}
	}
}
