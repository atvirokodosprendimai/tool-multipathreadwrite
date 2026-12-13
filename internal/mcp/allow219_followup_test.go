package mcp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAllowedRootsMustRoundTripThroughJSON(t *testing.T) {
	dir := t.TempDir()
	got, dropped := ResolveAllowed([]string{"$BAD", dir}, func(string) (string, bool) {
		return filepath.Join(dir, "bad-\xff"), true
	})
	if len(got) != 1 || got[0] != dir || len(dropped) != 1 || dropped[0].Entry != "$BAD" || !strings.Contains(dropped[0].Reason, "UTF-8") {
		t.Fatalf("kept %q, dropped %+v", got, dropped)
	}
}

// A host can cache both the routing instructions and the absolute paths.
// Only the original single-root surface carries the old public hints.
func TestExtraRootsMakeDiscoveryAndTheToolListPrivate(t *testing.T) {
	root := t.TempDir()
	old := AllowedRoots
	t.Cleanup(func() { AllowedRoots = old })
	for _, tc := range []struct {
		roots []string
		scope string
		ttl   float64
	}{
		{[]string{t.TempDir()}, "private", 0},
		{nil, "public", 3600000},
	} {
		AllowedRoots = tc.roots
		results := session(t, root,
			`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+modernMeta+`}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+modernMeta+`}}`,
			`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
		if len(results) != 3 {
			t.Fatalf("got %d answers, want 3", len(results))
		}
		for i, r := range results {
			res, ok := r["result"].(map[string]any)
			if !ok {
				t.Fatalf("no result for request %d: %v", i+1, r)
			}
			if i == 2 {
				_, hasScope := res["cacheScope"]
				_, hasTTL := res["ttlMs"]
				if hasScope || hasTTL {
					t.Error("legacy tools/list gained cache hints")
				}
				continue
			}
			if res["cacheScope"] != tc.scope || res["ttlMs"] != tc.ttl {
				t.Errorf("request %d with roots %q: scope %v, ttl %v, want %s and %.0f", i+1, tc.roots, res["cacheScope"], res["ttlMs"], tc.scope, tc.ttl)
			}
		}
	}
}
