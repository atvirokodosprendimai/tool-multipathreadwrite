package mcp

import (
	"os"
	"testing"
)

// Win32 may find the directory by all these spellings. Only the name that
// rooted.Abs accepts can be used as the root of a read or a write.
func TestAllowedRootsDropWindowsAliases(t *testing.T) {
	root := t.TempDir()
	sep := string(os.PathSeparator)
	for _, alias := range []string{root + ".", root + " ", root + sep + "bad." + sep + ".."} {
		got, dropped := ResolveAllowed([]string{alias, root}, os.LookupEnv)
		if len(got) != 1 || got[0] != root || len(dropped) != 1 || dropped[0].Entry != alias || dropped[0].Reason == "" {
			t.Errorf("ResolveAllowed(%q, %q) kept %q, dropped %+v", alias, root, got, dropped)
		}
	}
}
