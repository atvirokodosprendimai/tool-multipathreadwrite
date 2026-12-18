//go:build darwin

package seen

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// An ACL can allow timestamp changes and file creation but deny the rename
// that publishes a ledger. A repeated read must still report that refusal.
func TestARepeatedReadStillReportsAnACLThatDeniesReplacement(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, right := range []string{"delete", "delete_child"} {
		t.Run(right, func(t *testing.T) {
			root := t.TempDir()
			path := plant(t, root, header+"\na  -  f\n")
			target := path
			if right == "delete_child" {
				target = filepath.Dir(path)
			}
			if out, err := exec.Command("/bin/chmod", "+a", "everyone deny "+right, target).CombinedOutput(); err != nil {
				t.Skipf("no ACLs here: %v %s", err, out)
			}
			t.Cleanup(func() {
				if err := exec.Command("/bin/chmod", "-N", target).Run(); err != nil {
					t.Error(err)
				}
			})
			past := time.Unix(1_700_000_000, 0)
			if err := os.Chtimes(path, past, past); err != nil {
				t.Fatal(err)
			}
			if err := BeginRead(root).Record(Ledger{"f": {SHA: "a"}}); !errors.Is(err, fs.ErrPermission) {
				t.Errorf("replacement denied but recording returned %v", err)
			}
			if fi, err := os.Stat(path); err != nil || !fi.ModTime().Equal(past) {
				t.Errorf("changed the protected ledger: %v, %v", fi, err)
			}
		})
	}
}
