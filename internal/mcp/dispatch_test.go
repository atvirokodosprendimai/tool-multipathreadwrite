package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A typo stops at argument validation, before filesystem work. Leave room
// for the JSON decoder and refusal text, but not a fresh tools/list per call.
func TestMCPValidationDoesNotRebuildTheSchemas(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, name := range []string{"mrw_read", "mrw_write"} {
		raw := json.RawMessage(`{"name":"` + name + `","arguments":{"Root":null}}`)
		n := testing.AllocsPerRun(10, func() {
			res, err := callTool(root, raw, false, nil)
			if err != nil || !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, name+` does not take "Root"`) {
				t.Fatalf("wrong refusal for %s: %v, %v", name, res, err)
			}
		})
		if n > 256 {
			t.Errorf("%s refused a key in %.0f allocs, want at most 256", name, n)
		}
	}
}

// A null still has a name for ADR-093. For finder and count options the
// last value decides presence, even when it is empty, zero or false.
func TestPresentKeysKeepTheLastValueAndTheNameOfANull(t *testing.T) {
	keys := presentKeys(json.RawMessage(`{"grep":null,"grep":"","max_cols":1,"max_cols": null, "check":false,"echo_pad":0,"plan":"null","ack":[],"if_changed":{}}`))
	for _, name := range []string{"grep", "max_cols", "check", "echo_pad", "plan", "ack", "if_changed"} {
		value, ok := keys[name]
		if !ok || bool(value) != (name != "max_cols") {
			t.Errorf("%s: got present=%t, key exists=%t", name, value, ok)
		}
	}
}

// BenchmarkMCPDispatch includes validation and the tool's work in a running
// server. A small read exposes fixed costs. A large plan exposes extra copies.
func BenchmarkMCPDispatch(b *testing.B) {
	root := b.TempDir()
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	b.Run("Stat", func(b *testing.B) {
		data := []byte("tiny\n")
		if err := os.WriteFile(filepath.Join(root, "tiny.txt"), data, 0o600); err != nil {
			b.Fatal(err)
		}
		raw := json.RawMessage(`{"name":"mrw_read","arguments":{"specs":["tiny.txt"],"stat":true}}`)
		sha := fmt.Sprintf("%x", sha256.Sum256(data))
		want := "==> tiny.txt  1L  5B  sha " + sha[:8] + "\n"
		b.ReportAllocs()
		for b.Loop() {
			res, err := callTool(root, raw, false, nil)
			if err != nil || res.IsError || len(res.Content) != 2 || res.Content[0].Text != want || !strings.Contains(res.Content[1].Text, sha) {
				b.Fatalf("wrong stat: %v, %v", res, err)
			}
		}
	})

	extra := b.TempDir()
	old := AllowedRoots
	AllowedRoots = []string{extra}
	b.Cleanup(func() { AllowedRoots = old })
	for _, tc := range []struct{ name, dir string }{{"DryRun1MiB", root}, {"NamedDryRun1MiB", extra}} {
		b.Run(tc.name, func(b *testing.B) {
			body := strings.Repeat("x", (1<<20)-1) + "\n"
			args := map[string]any{"plan": "@@ new.txt 0 create\n" + body, "dry_run": true}
			if tc.dir != root {
				args["root"] = tc.dir
			}
			raw, err := json.Marshal(map[string]any{"name": "mrw_write", "arguments": args})
			if err != nil {
				b.Fatal(err)
			}
			sha := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			var receipt string
			for b.Loop() {
				res, err := callTool(root, raw, false, nil)
				if err != nil || res.IsError || len(res.Content) != 2 || !strings.Contains(res.Content[1].Text, sha) {
					b.Fatalf("wrong dry run: %v, %v", res, err)
				}
				receipt = res.Content[1].Text
			}
			var got writeReceipt
			if err := json.Unmarshal([]byte(receipt), &got); err != nil || !got.DryRun || got.Applied || got.Failed != 0 || got.Root != tc.dir || len(got.Files) != 1 || got.Files[0].SHAAfter != sha {
				b.Fatalf("unexpected receipt: %v, %s", err, receipt)
			}
			if _, err := os.Stat(filepath.Join(tc.dir, "new.txt")); !os.IsNotExist(err) {
				b.Fatalf("dry run must leave no file, stat got %v", err)
			}
		})
	}
}
