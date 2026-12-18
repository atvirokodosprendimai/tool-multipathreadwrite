//go:build linux && (amd64 || arm64)

package seen

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func requirePlainFixture(t *testing.T, f *os.File) {
	t.Helper()
	if n, err := syscall.Listxattr(f.Name(), nil); err != nil || n != 0 {
		t.Skipf("need a test location without extended attributes: %d bytes, %v", n, err)
	}
	// Probe by name, independently of the descriptor query under test.
	// A broken descriptor lookup must fail the test, not skip it.
	path, err := syscall.BytePtrFromString(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	trap := map[string]uintptr{"amd64": 332, "arm64": 291}[runtime.GOARCH]
	const atFDCWD = ^uintptr(99)
	var buf [256]byte
	if _, _, errno := syscall.Syscall6(trap, atFDCWD, uintptr(unsafe.Pointer(path)),
		0, 0x7ff, uintptr(unsafe.Pointer(&buf)), 0); errno != 0 {
		t.Skipf("statx unavailable: %v", errno)
	}
	flags := binary.LittleEndian.Uint64(buf[8:])
	reported := binary.LittleEndian.Uint64(buf[56:])
	if reported&0x2030 != 0x2030 {
		t.Skipf("test filesystem lacks statx attribute support: %#x", reported)
	}
	if got, mask := statxAttributes(f); got != flags || mask != reported {
		t.Fatalf("descriptor attributes %#x/%#x, path %#x/%#x", got, mask, flags, reported)
	}
}

// A normal mode and link count say nothing about a file bind mount.
// Check reported bits separately from the attributes the filesystem sets.
func TestReplaceableLedgerAttributes(t *testing.T) {
	const (
		immutable  = 0x10
		appendOnly = 0x20
		mountRoot  = 0x2000
		all        = immutable | appendOnly | mountRoot
	)
	if !replaceableAttributes(0, all) {
		t.Fatal("a checked ordinary file should permit a repeat")
	}
	for _, flag := range []uint64{immutable, appendOnly, mountRoot} {
		if replaceableAttributes(flag, all) || replaceableAttributes(0, all&^flag) {
			t.Errorf("permitted replacement with attribute %#x set or unknown", flag)
		}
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
