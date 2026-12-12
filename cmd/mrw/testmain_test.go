package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// Share only the executable. Every runner keeps its own checkout and ledger.
var testCLI func() (string, error)

func buildMrw(t *testing.T) string {
	t.Helper()
	bin, err := testCLI()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestMain isolates the whole package from the user's real state directory.
// Every in-process run passes the root command's Before hook, which asks
// seen.IsStale and so creates the root's state directory even for a read; a
// test tree left there is a dead entry in ~/.local/state/mrw (BACKLOG, ADR-034).
// The per-test helpers that pin XDG_STATE_HOME only when it is unset keep
// working: every root here is its own t.TempDir, and state is keyed by root.
func TestMain(m *testing.M) {
	base, err := os.MkdirTemp("", "mrw-state-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_STATE_HOME", base)
	// ADR-218: a developer's own MRW_SHOWN=off, which a host sets for a session,
	// would make every read here licence-only. The tests that mean it set it.
	os.Unsetenv("MRW_SHOWN")
	// Build on first use. A t.TempDir here would disappear after the first caller.
	testCLI = sync.OnceValues(func() (string, error) {
		bin := filepath.Join(base, "bin", "mrw")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
			return "", fmt.Errorf("go build: %w\n%s", err, out)
		}
		return bin, nil
	})
	code := m.Run()
	os.RemoveAll(base)
	os.Exit(code)
}
