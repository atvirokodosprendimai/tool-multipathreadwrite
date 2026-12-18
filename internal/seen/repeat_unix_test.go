//go:build darwin || (linux && (amd64 || arm64))

package seen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Once the scanner refuses a record, a retry can return the rejected bytes
// as its last line. Never expand their ranges while holding the ledger lock.
func TestOneReadDoesNotParseARejectedRecord(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	old := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = old })
	maxRecordBytes = 4096
	const commas = 4090
	wire := header + "\na  -  a\nb  -  b\nz  " + strings.Repeat(",", commas) + "  z\n"
	obs := Ledger{"a": {SHA: "a"}}
	var path string
	allocs := testing.AllocsPerRun(3, func() {
		path = plant(t, root, wire)
		if err := BeginRead(root).Record(obs); err != nil {
			t.Fatal(err)
		}
	})
	if got, err := os.ReadFile(path); err != nil || string(got) != header+"\na  -  a\n" {
		t.Fatalf("the oversized ledger was not discarded: %v", err)
	}
	if allocs >= commas {
		t.Fatalf("%.0f allocations discarding a record with %d commas", allocs, commas)
	}
}

// A one-file read still validates the other records. It need not keep
// a pair of span slices per unrelated file until the ledger is published.
func TestOneReadDoesNotAllocateRangesForEveryOtherFile(t *testing.T) {
	const entries = 9000 // beyond the bounded map estimate
	root, want := savedLedger(t, entries)
	for key, o := range want {
		if o.Whole() {
			continue // Alternate partial and whole-file reads.
		}
		o.Written = true
		o.Shown = [][2]int{{1, 2}}
		o.Spans = [][2]int{{1, 2}, {5, 6}}
		want[key] = o
	}
	wire := encodeLedger(want)
	path := plant(t, root, string(wire))
	const key = "2920  ą "
	obs := Ledger{key: {SHA: want[key].SHA, Spans: [][2]int{{2, 2}}}}
	started := BeginRead(root)
	allocs := testing.AllocsPerRun(3, func() {
		if err := BeginRead(root).Record(obs); err != nil {
			t.Fatal(err)
		}
	})
	if !started.changed() {
		t.Fatal("the read did not publish its observation")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, wire) {
		t.Fatalf("repeated read changed the ledger: %v", err)
	}
	if allocs >= entries/2 {
		t.Fatalf("%.0f allocations checking one path among %d mixed records", allocs, entries)
	}
}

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
