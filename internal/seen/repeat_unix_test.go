//go:build darwin || (linux && (amd64 || arm64))

package seen

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestARepeatedReadKeepsTheFileWhenDescriptorTimestampsWork(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	path := plant(t, root, header+"\na  -  f\n")
	// Probe a separate file on the same filesystem. On Linux, Futimes
	// uses /proc/self/fd, which a chroot need not provide.
	probe, err := os.CreateTemp(filepath.Dir(path), "probe")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Close() }()
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	// Probe independently so an always-false eligibility check fails here.
	requirePlainFixture(t, dir)
	requirePlainFixture(t, probe)
	past := time.Unix(1_700_000_000, 0)
	tv := syscall.NsecToTimeval(past.UnixNano())
	if err := syscall.Futimes(int(probe.Fd()), []syscall.Timeval{tv, tv}); err != nil {
		t.Skipf("descriptor timestamp update unavailable: %v", err)
	}
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	started := BeginRead(root)
	if err := started.Record(Ledger{"f": {SHA: "a"}}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || !os.SameFile(started.before, fi) || !fi.ModTime().After(past) {
		t.Fatalf("identical read should advance the timestamp without replacing the ledger: %v, %v", fi, err)
	}
}

func TestARepeatedReadReplacesLinksWithoutTouchingTheirTargets(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, link := range []func(string, string) error{os.Link, os.Symlink} {
		root := t.TempDir()
		path := plant(t, root, header+"\na  -  f\n")
		target := path + ".target"
		if err := os.Rename(path, target); err != nil {
			t.Fatal(err)
		}
		past := time.Unix(1_700_000_000, 0)
		if err := os.Chtimes(target, past, past); err != nil {
			t.Fatal(err)
		}
		if err := link(target, path); err != nil {
			t.Fatal(err)
		}
		if err := BeginRead(root).Record(Ledger{"f": {SHA: "a"}}); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(target)
		if err != nil || !fi.ModTime().Equal(past) {
			t.Fatalf("changed another name's timestamp: %v, %v", fi, err)
		}
		if now, err := os.Stat(path); err != nil || os.SameFile(fi, now) {
			t.Fatalf("did not replace the link: %v, %v", now, err)
		}
	}
}
