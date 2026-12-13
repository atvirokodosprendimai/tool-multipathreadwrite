package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	// f.txt differs per root, so a read says which root served it; same.txt is
	// byte-identical in A and B, so an ack served under B could only be refused
	// in A because it belongs to B's store, never because the file differs.
	for root, body := range map[string]string{rootA: "a1\na2\na3\n", rootB: "b1\nb2\nb3\n", rootC: "c1\nc2\nc3\n"} {
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "same.txt"), []byte("s1\ns2\ns3\n"), 0o644); err != nil {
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

	fileOf := func(root, name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	absA, err := filepath.Abs(rootA)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("served_in_allowed_root", func(t *testing.T) {
		text := served0(t, call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}, "root": rootB}))
		if !strings.Contains(text, "| b2") || strings.Contains(text, "| a2") {
			t.Fatalf("a read naming root B did not serve B's file:\n%s", text)
		}
	})
	// One self-contained case: B's ack is refused in A for the same bytes, and
	// the same ack then licenses the write in B.
	t.Run("ack_licenses_only_its_root", func(t *testing.T) {
		text := served0(t, call(t, rootA, "mrw_read", map[string]any{"specs": []any{"same.txt"}, "root": rootB}))
		acksB := checkpointsIn(text)
		if len(acksB) == 0 {
			t.Fatalf("the read of B carried no checkpoints:\n%s", text)
		}
		res := structured(t, call(t, rootA, "mrw_write", map[string]any{"plan": "@@ same.txt 2 replace\nA2\n", "ack": acksB}))
		if n, _ := res["failed"].(float64); n == 0 {
			t.Fatalf("B's ack licensed a write to the same bytes in A: %v", res)
		}
		if got := fileOf(rootA, "same.txt"); got != "s1\ns2\ns3\n" {
			t.Fatalf("A changed: %q", got)
		}
		res = structured(t, call(t, rootA, "mrw_write", map[string]any{"plan": "@@ same.txt 2 replace\nB2\n", "ack": acksB, "root": rootB}))
		if n, _ := res["failed"].(float64); n != 0 {
			t.Fatalf("B's ack did not license a write in B: %v", res["hunks"])
		}
		if got := fileOf(rootB, "same.txt"); got != "s1\nB2\ns3\n" {
			t.Fatalf("B = %q, want the write applied", got)
		}
		if got := fileOf(rootA, "same.txt"); got != "s1\ns2\ns3\n" {
			t.Fatalf("A changed: %q", got)
		}
	})
	// A page's next_read names a path, not a root: followed with the same root
	// every page is B's file, and its header carries B's sha.
	t.Run("paging_keeps_its_root", func(t *testing.T) {
		const lines = 12000
		var a, b strings.Builder
		for i := 1; i <= lines; i++ {
			fmt.Fprintf(&a, "A line %d padding padding padding padding padding\n", i)
			fmt.Fprintf(&b, "B line %d padding padding padding padding padding\n", i)
		}
		if err := os.WriteFile(filepath.Join(rootA, "mp.txt"), []byte(a.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(rootB, "mp.txt"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		shaB := fmt.Sprintf("sha %x", sha256.Sum256([]byte(b.String())))[:12]
		var got []string
		spec := "mp.txt"
		for page := 0; ; page++ {
			if page > 40 {
				t.Fatalf("still paging after %d pages", page)
			}
			res := call(t, rootA, "mrw_read", map[string]any{"specs": []any{spec}, "root": rootB})
			body := served0(t, res)
			if !strings.Contains(body, shaB) {
				t.Fatalf("page %d is not B's file (want %q in its header):\n%.300s", page, shaB, body)
			}
			got = append(got, numberedLines(t, body)...)
			next := nextOf(t, res)
			if next == "" {
				break
			}
			spec = next
		}
		if len(got) != lines {
			t.Fatalf("reassembled %d lines, want %d", len(got), lines)
		}
		for i, l := range got {
			if want := fmt.Sprintf("B line %d padding padding padding padding padding", i+1); l != want {
				t.Fatalf("line %d is %q, want %q", i+1, l, want)
			}
		}
	})
	t.Run("null_root_is_primary", func(t *testing.T) {
		text := served0(t, call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}, "root": nil}))
		if !strings.Contains(text, "| a2") {
			t.Fatalf("a read with root null did not serve the primary root:\n%s", text)
		}
	})
	// The served roots are compared as spelled: a spelling that only cleans to
	// one of them is refused, never resolved.
	t.Run("spelling_is_exact", func(t *testing.T) {
		sep := string(filepath.Separator)
		alias := filepath.Join(filepath.Dir(rootB), "missing") + sep + ".." + sep + filepath.Base(rootB)
		if filepath.Clean(alias) != rootB {
			t.Fatalf("bad fixture: %q must clean to %q", alias, rootB)
		}
		for _, root := range []string{alias, rootB + sep} {
			res := call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}, "root": root})
			if res["isError"] != true {
				t.Fatalf("root %q, a spelling that is not listed, was served: %v", root, res)
			}
		}
	})
	t.Run("cleaning_preserves_the_directory", func(t *testing.T) {
		// Cleaning is fine when the spelling still selects the same directory.
		same := rootB + string(filepath.Separator) + "."
		got, dropped := ResolveAllowed([]string{same, rootB}, os.LookupEnv)
		if len(got) != 1 || got[0] != rootB || len(dropped) != 0 {
			t.Fatalf("ResolveAllowed(%q, %q) = %v, dropped %v", same, rootB, got, dropped)
		}
		if runtime.GOOS == "windows" {
			return // Win32 normalises .. before the filesystem walk.
		}
		// link/.. reaches the parent of B. Cleaning the name first would
		// grant access to C, as would erasing a missing component.
		if err := os.Symlink(rootB, filepath.Join(rootC, "link")); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{rootC + "/missing/..", rootC + "/link/.."} {
			got, dropped := ResolveAllowed([]string{path}, os.LookupEnv)
			if len(got) != 0 || len(dropped) != 1 || dropped[0].Entry != path {
				t.Errorf("ResolveAllowed(%q) = %v, dropped %v; want a drop", path, got, dropped)
			}
		}
	})
	t.Run("omitted_root_is_primary", func(t *testing.T) {
		text := served0(t, call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}}))
		if !strings.Contains(text, "| a2") {
			t.Fatalf("a read with no root did not serve the primary root:\n%s", text)
		}
	})
	t.Run("primary_root_named", func(t *testing.T) {
		res := call(t, rootA, "mrw_read", map[string]any{"specs": []any{"f.txt"}, "root": absA})
		if text := served0(t, res); res["isError"] == true || !strings.Contains(text, "| a2") {
			t.Fatalf("a read naming the primary root as listed did not serve it: %v", res)
		}
	})
	t.Run("other_root_refused", func(t *testing.T) {
		listed, err := json.Marshal([]string{absA, rootB})
		if err != nil {
			t.Fatal(err)
		}
		for _, root := range []any{rootC, "", 5, []any{rootB}} {
			for _, tool := range []string{"mrw_read", "mrw_write"} {
				args := map[string]any{"specs": []any{"f.txt"}, "root": root}
				if tool == "mrw_write" {
					args = map[string]any{"plan": "@@ f.txt 2 replace\nC2\n", "root": root}
				}
				res := call(t, rootA, tool, args)
				text := served0(t, res)
				if res["isError"] != true || !strings.Contains(text, string(listed)) || strings.Contains(text, "| c2") {
					t.Fatalf("%s with root %v was not refused naming the served roots: %v", tool, root, res)
				}
			}
		}
		if got := fileOf(rootC, "f.txt"); got != "c1\nc2\nc3\n" {
			t.Fatalf("C changed: %q", got)
		}
	})

	lookup := func(k string) (string, bool) {
		switch k {
		case "EMPTY":
			return "", true
		case "MISSING":
			return filepath.Join(rootA, "no-such-dir"), true
		case "B":
			return rootB, true
		}
		return "", false
	}
	cases := []struct{ name, entry, reason string }{
		{"unset_var_dropped", "$NOT_SET/x", "NOT_SET"},
		{"empty_var_dropped", "${EMPTY}/x", "EMPTY"},
		{"relative_dropped", "relative/dir", "absolute"},
		{"missing_dir_dropped", "${MISSING}", "directory"},
		// os.Expand would turn each of these into a directory nobody wrote.
		{"positional_var_dropped", "$B/$1", "$NAME"},
		{"special_var_dropped", "$B/$@", "$NAME"},
		{"open_brace_dropped", "${B", "$NAME"},
	}
	if runtime.GOOS == "windows" {
		// Rooted but not fully qualified: each depends on the current drive or
		// its working directory, so none is a directory the launcher named.
		cases = append(cases,
			struct{ name, entry, reason string }{"drive_relative_dropped", `C:dir`, "absolute"},
			struct{ name, entry, reason string }{"rooted_backslash_dropped", `\dir`, "absolute"},
			struct{ name, entry, reason string }{"rooted_slash_dropped", `/dir`, "absolute"})
	}
	for _, tc := range cases {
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
