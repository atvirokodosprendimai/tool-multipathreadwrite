package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

func TestQuietRefusalDoesNotLicenseItsSibling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a line feed is not a legal Windows file name")
	}
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, p := range []string{"good", "bad\nname"} {
		if err := os.WriteFile(filepath.Join(root, p), []byte("line\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, code := runIn(t, root, "read", "--quiet", "good", "bad\nname"); code != 2 {
		t.Fatalf("quiet: %d %s", code, out)
	}
	if l, err := seen.Load(root); err != nil || len(l) != 0 {
		t.Errorf("failed quiet read left %v (%v)", l, err)
	}
	if out, code := runIn(t, root, "read", "--quiet", "good"); code != 0 {
		t.Fatalf("retry: %d %s", code, out)
	}
	if l, err := seen.Load(root); err != nil || l["good"].SHA == "" || !l["good"].Whole() {
		t.Errorf("retry: %v (%v)", l, err)
	}
}

func TestEmptyPathOperationsNeedWholeFileEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
	}{
		{"stat", []string{"--stat", "left", "right"}, 0},
		{"miss", []string{"left:900", "right:900"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range []string{"left", "right", "z"} {
				if err := os.WriteFile(filepath.Join(root, name), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if out, code := runIn(t, root, append([]string{"read"}, tc.args...)...); code != tc.code || tc.name == "miss" && strings.Count(out, "no match for 900 (file has 0 lines)") != 2 {
				t.Fatalf("read: %d %s", code, out)
			}
			if out, code := runIn(t, root, "read", "z"); code != 0 {
				t.Fatal(out)
			}
			plan := filepath.Join(t.TempDir(), "move")
			if err := os.WriteFile(plan, []byte("@@ left - unlink\n@@ right - rename\nmoved\n@@ z - unlink\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, code := runIn(t, root, "write", plan); code != 1 || strings.Count(out, "has not been fully read") != 2 {
				t.Fatalf("want two refusals and a skipped sibling, exit %d: %s", code, out)
			}
			for _, name := range []string{"left", "right", "z"} {
				if _, err := os.Stat(filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			}
			if out, code := runIn(t, root, "read", "left", "right"); code != 0 {
				t.Fatal(out)
			}
			if out, code := runIn(t, root, "write", plan); code != 0 {
				t.Fatalf("whole empty files: %d %s", code, out)
			}
			if _, err := os.Stat(filepath.Join(root, "moved")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Hold the old answer in a pipe after its header. A reader must not hold
// the ledger lock across output, nor replace a newer record after flushing.
func TestALateReadPreservesAWriteAndADrop(t *testing.T) {
	bin := buildMrw(t)
	root := t.TempDir()
	for _, name := range []string{"changed", "gone", "other"} {
		contents := "first\n"
		if name == "gone" {
			contents += strings.Repeat("hello-world\n", 26000)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, code := runIn(t, root, "read", "changed", "gone"); code != 0 {
		t.Fatal(out)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, bin, "--root", root, "read", "changed", "gone", "other")
	stdout, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var diag bytes.Buffer
	c.Stderr = &diag
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if c.ProcessState == nil {
			cancel()
			_ = c.Wait()
		}
	}()
	r := bufio.NewReader(stdout)
	if header, err := r.ReadString('\n'); err != nil || !strings.Contains(header, "changed") {
		t.Fatalf("reader header %q: %v", header, err)
	}
	plan := filepath.Join(t.TempDir(), "p")
	if err := os.WriteFile(plan, []byte("@@ changed 1 replace anchor=\"first\"\nsecond\n@@ gone - unlink\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := runIn(t, root, "write", plan); code != 0 {
		t.Fatalf("write: %d %s", code, out)
	}
	before, err := seen.Load(root)
	if err != nil || before["changed"].SHA == "" || len(before) != 1 {
		t.Fatalf("after write: %v, %v", before, err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(); err != nil {
		t.Fatalf("read: %v %s", err, diag.String())
	}
	after, err := seen.Load(root)
	if err != nil || after["changed"].SHA != before["changed"].SHA || after["gone"].SHA != "" || after["other"].SHA == "" {
		t.Fatalf("late read changed the writer's records or lost its own sibling: before %v, after %v, err %v", before, after, err)
	}
}
