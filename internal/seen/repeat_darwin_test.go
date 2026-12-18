//go:build darwin

package seen

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An ACL can allow timestamp changes and file creation but deny the rename
// that publishes a ledger. A repeated read must still report that refusal.
func TestARepeatedReadStillReportsAnACLThatDeniesReplacement(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, right := range []string{"delete", "delete_child", "delete,file_inherit,only_inherit"} {
		t.Run(right, func(t *testing.T) {
			root := t.TempDir()
			path := plant(t, root, header+"\na  -  f\n")
			target := path
			if right != "delete" {
				target = filepath.Dir(path)
			}
			if out, err := exec.Command("/bin/chmod", "+a", "everyone deny "+right, target).CombinedOutput(); err != nil {
				t.Skipf("no ACLs here: %v %s", err, out)
			}
			t.Cleanup(func() {
				// Clear inherited rules on any temp the denied rename left behind.
				if err := exec.Command("/bin/chmod", "-RN", target).Run(); err != nil {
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

// A normal rename would discard these attributes on the old ledger,
// even when they do not prevent replacement.
func TestARepeatedReadReplacesALedgerWithExtraMetadata(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, cmd := range [][]string{
		{"/bin/chmod", "+a", "everyone deny execute"},
		{"/usr/bin/xattr", "-w", "user.mrw_test", "1"},
	} {
		t.Run(filepath.Base(cmd[0]), func(t *testing.T) {
			root := t.TempDir()
			path := plant(t, root, header+"\na  -  f\n")
			if out, err := exec.Command(cmd[0], append(cmd[1:], path)...).CombinedOutput(); err != nil {
				t.Skipf("cannot set test metadata: %v %s", err, out)
			}
			started := BeginRead(root)
			if err := started.Record(Ledger{"f": {SHA: "a"}}); err != nil {
				t.Fatal(err)
			}
			if fi, err := os.Stat(path); err != nil || os.SameFile(started.before, fi) {
				t.Fatalf("kept the old metadata: %v, %v", fi, err)
			}
		})
	}
}

func requirePlainFixture(t *testing.T, f *os.File) {
	t.Helper()
	out, err := exec.Command("/bin/ls", "-lde@", f.Name()).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n")[1:] {
		if !strings.HasPrefix(strings.TrimSpace(line), "com.apple.provenance\t") {
			t.Skipf("test location already has extra metadata: %s", line)
		}
	}
}
