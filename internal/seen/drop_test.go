package seen

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestDropRemovesThePath(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	if err := Record(root, map[string]Observation{
		"gone.go": {SHA: "aaa"},
		"keep.go": {SHA: "bbb"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := Record(root, nil, "gone.go"); err != nil {
		t.Fatal(err)
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l["gone.go"]; ok {
		t.Fatalf("Drop left gone.go in the ledger: %v", l)
	}
	if l["keep.go"].SHA != "bbb" {
		t.Fatalf("Drop disturbed keep.go: %v", l)
	}
}

// Even a removal with no stored entry must replace the ledger. Otherwise
// the read that started before the removal can put the missing file back.
func TestALateReadCannotRestoreAnUnrecordedRemoval(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "gone")
	body := []byte("served\n")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	// Removing "gone" leaves these bytes unchanged. The ledger identity
	// must still change before the delayed reader commits.
	if err := Record(root, map[string]Observation{"keep": {SHA: SHA(body)}}); err != nil {
		t.Fatal(err)
	}
	late := BeginRead(root)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := Record(root, nil, "gone"); err != nil {
		t.Fatal(err)
	}
	if err := late.Record(map[string]Observation{"gone": {SHA: SHA(body)}}); err != nil {
		t.Fatal(err)
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l["gone"]; ok {
		t.Fatalf("the late read restored a removed path: %v", l)
	}
	if l["keep"].SHA != SHA(body) {
		t.Fatalf("the unrelated record changed: %v", l)
	}
}

// An unlink and a rename onto the same name must not publish the gap
// between them. Even with identical bytes the old showing belongs to the
// removed entry, not to the file just written (ADR-057, ADR-118).
func TestARenamePublishesTheRemovalAndReplacementTogether(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	sha := SHA([]byte("same\n"))
	if err := Record(root, map[string]Observation{
		"src": {SHA: sha},
		"dst": {SHA: sha},
	}); err != nil {
		t.Fatal(err)
	}
	locks, saves := 0, 0
	publish := writeLedger
	beforeLock = func() { locks++ }
	writeLedger = func(path string, data []byte, mode os.FileMode) error {
		saves++
		return publish(path, data, mode)
	}
	t.Cleanup(func() {
		beforeLock = nil
		writeLedger = publish
	})
	if err := Record(root, map[string]Observation{"dst": {SHA: sha, Written: true}}, "src", "dst"); err != nil {
		t.Fatal(err)
	}
	if locks != 1 || saves != 1 {
		t.Fatalf("one rename took %d ledger locks and published %d times", locks, saves)
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if o := l["dst"]; len(l) != 1 || o.SHA != sha || !o.Written || !o.Whole() || len(o.Shown) != 0 {
		t.Fatalf("want only the newly written dst with no shown lines, got %v", l)
	}
}

// BenchmarkRecordRename keeps the ledger size fixed while the file changes
// names. Include the lock, loading and durable save, but not the initial read.
func BenchmarkRecordRename(b *testing.B) {
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	root := b.TempDir()
	sha := SHA([]byte("body\n"))
	seed := map[string]Observation{"a": {SHA: sha}}
	for i := range 4096 {
		seed[strconv.Itoa(i)] = Observation{SHA: sha}
	}
	if err := Record(root, seed); err != nil {
		b.Fatal(err)
	}
	from, to := "a", "b"
	for b.Loop() {
		if err := Record(root, map[string]Observation{to: {SHA: sha, Written: true}}, from); err != nil {
			b.Fatal(err)
		}
		from, to = to, from
	}
	l, err := Load(root)
	if err != nil {
		b.Fatal(err)
	}
	if _, old := l[to]; old || l[from].SHA != sha || !l[from].Written || len(l) != len(seed) {
		b.Fatalf("rename %s to %s left bad records or changed the ledger size", to, from)
	}
}
