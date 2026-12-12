package seen

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// hangGuard bounds a wait that only a deadlock can exceed: it is a hang
// guard, not a performance bar. It was 3 s, and on a loaded Windows CI runner
// (run 39942406446, the package taking 254 s) a Record that had not deadlocked
// took longer; a real deadlock waits forever, so a minute still catches it.
const hangGuard = time.Minute

// ADR-075. A second holder of the write lock waits until the first releases,
// and a release may be called twice.
func TestAWriteLockExcludesASecondWriter(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	release, err := LockWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func(), 1)
	go func() {
		r, err := LockWrites(root)
		if err != nil {
			t.Error(err)
			r = func() {}
		}
		got <- r
	}()
	select {
	case r := <-got:
		r()
		release()
		t.Fatal("a second writer took the write lock while the first held it")
	case <-time.After(300 * time.Millisecond):
	}
	release()
	select {
	case r := <-got:
		r()
	case <-time.After(hangGuard):
		t.Fatal("the second writer never got the write lock after the first released it")
	}
	release()
}

// ADR-075. Record and Drop take seen.lock inside the write lock, so the two are
// different files: one process opening the same lock a second time waits on
// itself.
func TestTheLedgerCanBeWrittenUnderTheWriteLock(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	release, err := LockWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() { done <- Record(root, map[string]Observation{"a.go": {SHA: "aaa"}}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(hangGuard):
		t.Fatal("Record waited on the write lock: the two locks are one file")
	}
}

// A snapshot must retain every original entry across concurrent rewrites (#233).
// ADR-105 also makes saves atomic, so a missing lock needs a separate check.
func TestASnapshotNeverSeesAHalfSavedLedger(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	base := map[string]Observation{}
	for i := 0; i < 200; i++ {
		base[fmt.Sprintf("f%03d.go", i)] = Observation{SHA: "aaa"}
	}
	if err := Record(root, base); err != nil {
		t.Fatal(err)
	}
	// Bound the number of synced writes. Each batch ends with a read that
	// must see that batch's update, even if the writer never got scheduled earlier.
	var writes sync.WaitGroup
	defer writes.Wait()
	for batch := range 200 {
		sha := fmt.Sprint(batch)
		writes.Go(func() {
			if err := Record(root, map[string]Observation{"g.go": {SHA: sha}}); err != nil {
				t.Errorf("rewrite %d: %v", batch, err)
			}
		})
		for i := range 10 {
			if i == 9 {
				writes.Wait()
			}
			l, err := Snapshot(root)
			if err != nil {
				t.Fatal(err)
			}
			for path, entry := range base {
				if l[path].SHA != entry.SHA {
					t.Fatalf("snapshot %d/%d lost %s", batch, i, path)
				}
			}
			if i == 9 && l["g.go"].SHA != sha {
				t.Fatalf("snapshot after rewrite %d has g.go at %q", batch, l["g.go"].SHA)
			}
		}
	}
}
