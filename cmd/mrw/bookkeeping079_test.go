package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/authoring"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

// ADR-079. Each batch races a writer and then checks its update through the CLI.
func TestSeenNeverPrintsAHalfSavedLedger(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	obs := map[string]seen.Observation{"a.txt": {SHA: "1"}}
	if err := seen.Record(root, obs); err != nil {
		t.Fatal(err)
	}
	var writes sync.WaitGroup
	defer writes.Wait()
	for batch := range 40 {
		path := fmt.Sprintf("change-%d.txt", batch)
		writes.Go(func() {
			if err := seen.Record(root, map[string]seen.Observation{path: {SHA: "2"}}); err != nil {
				t.Errorf("rewrite %d: %v", batch, err)
			}
		})
		for i := range 10 {
			if i == 9 {
				writes.Wait()
			}
			out, code := runIn(t, root, "seen")
			if code != 0 || !strings.Contains(out, "a.txt") || (i == 9 && !strings.Contains(out, path)) {
				t.Fatalf("seen %d/%d (exit %d):\n%s", batch, i, code, out)
			}
		}
	}
}

// Atomic replacement can hide a missing read lock in the concurrent test.
// Keep the ledger readable and make only its lock unavailable.
func TestSeenRefusesAnUnlockedSnapshot(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	if err := seen.Record(root, map[string]seen.Observation{"a.txt": {SHA: "1"}}); err != nil {
		t.Fatal(err)
	}
	dir, err := seen.Dir(root)
	if err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, seen.Name+".lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if l, err := seen.Load(root); err != nil || l["a.txt"].SHA != "1" {
		t.Fatalf("unlocked control: %v, %v", l, err)
	}
	if out, code := runIn(t, root, "seen"); code != 2 || !strings.Contains(out, seen.Name+".lock") || strings.Contains(out, "a.txt") {
		t.Fatalf("seen without its lock (exit %d):\n%s", code, out)
	}
}

// ADR-079. A clean --dry-run was tallied as applied, and counted among the
// landed writes though nothing landed; a refused one is still a refusal.
func TestACleanDryRunRecordsNothing(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readIn(t, root, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if out, code := writeIn(t, root, "--no-check", "--dry-run", planFile(t, "@@ a.txt 1 replace\nb\n")); code != 0 {
		t.Fatalf("clean dry run: exit %d\n%s", code, out)
	}
	if tally, _ := authoring.Load(root); tally.Plans() != 0 {
		t.Errorf("a clean dry run was tallied: %v", tally)
	}
	if _, code := writeIn(t, root, "--no-check", "--dry-run", planFile(t, "@@ a.txt 9 replace\nb\n")); code == 0 {
		t.Fatal("a dry run addressing line 9 of a one-line file applied")
	}
	if tally, _ := authoring.Load(root); tally["refused_apply"] != 1 || tally.Plans() != 1 {
		t.Errorf("a refused dry run is not one refusal: %v", tally)
	}
}
