package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestACallNamesAnAllowedRootAndUsesItsLedger is ADR-219's Enforced-by. A
// server launched on root A that the launcher allowed B serves B when a call
// names it, and the call then runs wholly in B: its read is B's, its ack
// licenses B's write and nothing in A, and a root nobody allowed is refused
// before anything is served. The last cases are the launcher's side: an entry
// that cannot name a directory on this machine is dropped with its reason.
func TestACallNamesAnAllowedRootAndUsesItsLedger(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	rootA, rootB, rootC := t.TempDir(), t.TempDir(), t.TempDir()
	for root, body := range map[string]string{rootA: "a1\na2\na3\n", rootB: "b1\nb2\nb3\n", rootC: "c1\nc2\nc3\n"} {
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	allowed, dropped := ResolveAllowed([]string{"$ALLOW_B"}, func(k string) (string, bool) {
		if k == "ALLOW_B" {
			return rootB, true
		}
		return "", false
	})
	if len(allowed) != 1 || len(dropped) != 0 {
		t.Fatalf("ResolveAllowed($ALLOW_B) = %v, dropped %v; want [%s]", allowed, dropped, rootB)
	}
	old := AllowedRoots
	AllowedRoots = allowed
	t.Cleanup(func() { AllowedRoots = old })

	fileOf := func(root string) string {
		b, err := os.ReadFile(filepath.Join(root, "f.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var acksB []any

	t.Run("served_in_allowed_root", func(t *testing.T) {
		text := served0(t, call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}, "root": rootB}))
		if !strings.Contains(text, "| b2") || strings.Contains(text, "| a2") {
			t.Fatalf("a read naming root B did not serve B's file:\n%s", text)
		}
		acksB = checkpointsIn(text)
		if len(acksB) == 0 {
			t.Fatalf("the read of B carried no checkpoints:\n%s", text)
		}
	})
	t.Run("ack_does_not_cross_roots", func(t *testing.T) {
		res := structured(t, call(t, rootA, "mrw_write", map[string]any{"plan": "@@ f.txt 2 replace\nA2\n", "ack": acksB}))
		if n, _ := res["failed"].(float64); n == 0 {
			t.Fatalf("B's ack licensed a write in A: %v", res)
		}
		if got := fileOf(rootA); got != "a1\na2\na3\n" {
			t.Fatalf("A changed: %q", got)
		}
	})
	t.Run("ack_licenses_write_there", func(t *testing.T) {
		res := structured(t, call(t, rootA, "mrw_write", map[string]any{"plan": "@@ f.txt 2 replace\nB2\n", "ack": acksB, "root": rootB}))
		if n, _ := res["failed"].(float64); n != 0 {
			t.Fatalf("B's ack did not license a write in B: %v", res["hunks"])
		}
		if got := fileOf(rootB); got != "b1\nB2\nb3\n" {
			t.Fatalf("B = %q, want the write applied", got)
		}
		if got := fileOf(rootA); got != "a1\na2\na3\n" {
			t.Fatalf("A changed: %q", got)
		}
	})
	t.Run("omitted_root_is_primary", func(t *testing.T) {
		text := served0(t, call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}}))
		if !strings.Contains(text, "| a2") {
			t.Fatalf("a read with no root did not serve the primary root:\n%s", text)
		}
	})
	t.Run("other_root_refused", func(t *testing.T) {
		for _, tool := range []string{"mrw_read", "mrw_write"} {
			args := map[string]any{"specs": []any{"f.txt"}, "root": rootC}
			if tool == "mrw_write" {
				args = map[string]any{"plan": "@@ f.txt 2 replace\nC2\n", "root": rootC}
			}
			res := call(t, rootA, tool, args)
			text := served0(t, res)
			if res["isError"] != true || !containsAll(text, rootC, rootB) || strings.Contains(text, "c2") {
				t.Fatalf("%s with a root nobody allowed was not refused naming the served roots: %v", tool, res)
			}
		}
		if got := fileOf(rootC); got != "c1\nc2\nc3\n" {
			t.Fatalf("C changed: %q", got)
		}
	})

	lookup := func(k string) (string, bool) {
		switch k {
		case "EMPTY":
			return "", true
		case "MISSING":
			return filepath.Join(rootA, "no-such-dir"), true
		}
		return "", false
	}
	for _, tc := range []struct{ name, entry, reason string }{
		{"unset_var_dropped", "$NOT_SET/x", "NOT_SET"},
		{"relative_dropped", "relative/dir", "absolute"},
		{"missing_dir_dropped", "${MISSING}", "directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, dropped := ResolveAllowed([]string{tc.entry, rootB}, lookup)
			if len(got) != 1 || got[0] != rootB {
				t.Fatalf("ResolveAllowed kept %v, want only %s", got, rootB)
			}
			if len(dropped) != 1 || dropped[0].Entry != tc.entry || !strings.Contains(dropped[0].Reason, tc.reason) {
				t.Fatalf("dropped = %+v, want %q dropped for a reason naming %q", dropped, tc.entry, tc.reason)
			}
		})
	}
}
