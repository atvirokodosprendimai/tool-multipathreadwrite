package writer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/apply"
)

// ADR-127. Every write that lands moves the checkout's write counter, under
// the write lock; a refused write and a dry run do not.
func TestEveryLandedWriteBumpsTheCounter(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte(n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(name, body string, opt apply.Options) {
		t.Helper()
		opt.Force = true
		if _, err := Apply(root, []apply.Input{{Path: name, Start: 1, End: 1, Op: "replace", Body: []string{body}, Lines: -1}}, opt); err != nil {
			t.Fatal(err)
		}
	}
	start := Writes(root)
	edit("a.txt", "A", apply.Options{})
	edit("b.txt", "B", apply.Options{})
	if got := Writes(root) - start; got != 2 {
		t.Errorf("two landed writes moved the counter by %d, want 2", got)
	}
	edit("a.txt", "AA", apply.Options{DryRun: true})
	// Refused on its hunk: nothing lands, so nothing is counted.
	_, _ = Apply(root, []apply.Input{{Path: "a.txt", Start: 99, End: 99, Op: "replace", Body: []string{"x"}, Lines: -1}}, apply.Options{Force: true})
	if got := Writes(root) - start; got != 2 {
		t.Errorf("a dry run or a refused write moved the counter: %d, want 2", got)
	}
}

// ADR-127. A write's check runs after the write lock is released (ADR-075
// §5), so another writer can land while it runs; ADR-112's drift named only
// the files this write touched. The check here waits on a gate while a second
// write lands on another file; the first write's Verify counts it.
func TestAWriteThatLandsDuringTheCheckIsCounted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check is a POSIX shell line")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	verify := func(other bool) Verified {
		t.Helper()
		// A landed write consumes the showing for the old version (ADR-203).
		// The control must land a real edit and run its own check too.
		root := flowTree(t, `{"check":"touch started && while [ ! -e go ]; do sleep 0.02; done"}`)
		p, err := Prepare(Request{Root: root, In: goEdit, Check: CheckDemand})
		if err != nil {
			t.Fatal(err)
		}
		l, err := p.Land()
		if err != nil {
			t.Fatal(err)
		}
		if l.Err != nil || !l.Res.Applied {
			t.Fatalf("other=%t: did not land: %v %+v", other, l.Err, l.Res.Hunks)
		}

		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		var v Verified
		done := make(chan struct{})
		go func() {
			defer close(done)
			v = l.Verify(ctx)
		}()
		defer func() {
			cancel()
			<-done
		}()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			if _, err := os.Stat(filepath.Join(root, "started")); err == nil {
				break
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			select {
			case <-done:
				t.Fatalf("other=%t: check finished before signalling: %+v", other, v)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-tick.C:
			}
		}
		if other {
			res, err := Apply(root, []apply.Input{{Path: "other.txt", Op: "create", Body: []string{"changed"}, Lines: -1}}, apply.Options{})
			if err != nil || !res.Applied {
				t.Fatalf("second write did not land: %v %+v", err, res.Hunks)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "go"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		<-done
		if v.CheckErr != nil || v.Check == nil || !v.Check.Ran || !v.Check.OK() {
			t.Fatalf("other=%t: check did not pass: %v %+v", other, v.CheckErr, v.Check)
		}
		return v
	}
	if v := verify(true); v.DriftWriters != 1 {
		t.Errorf("a write landed during the check was not counted: %+v", v)
	}
	if v := verify(false); v.DriftWriters != 0 {
		t.Errorf("with no other write, DriftWriters is %d", v.DriftWriters)
	}
}
