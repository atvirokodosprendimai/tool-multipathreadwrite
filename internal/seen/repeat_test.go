package seen

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The slow answer saw a different version of "a". A second read confirms the
// version on disk without adding a single line to the ledger. It must still
// order the slow answer, including a sibling that disappeared meanwhile.
func TestARepeatedReadStillOrdersALateAnswer(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "a")
	current, old := []byte("current\n"), []byte("old\n")
	obs := Ledger{"a": {SHA: SHA(current)}}
	if err := Record(root, obs); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "gone", "kept"} {
		if err := os.WriteFile(filepath.Join(root, name), old, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	late := BeginRead(root)
	if err := os.WriteFile(path, current, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := BeginRead(root).Record(obs); err != nil {
		t.Fatal(err)
	}
	stale := Observation{SHA: SHA(old)}
	if err := late.Record(Ledger{"a": stale, "gone": stale, "kept": stale}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root)
	if err != nil || len(got) != 2 || got["a"].SHA != SHA(current) || got["kept"].SHA != stale.SHA {
		t.Fatalf("late answer displaced current evidence or restored gone: %v, %v", got, err)
	}
}

func TestARepeatedReadStillPublishesNewEvidence(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	wire := header + "\na    counted\nb  w1-2|1-2,4-4  partial\nc  -  whole\n"
	path := plant(t, root, wire)
	obs := Ledger{
		"counted": {SHA: "a", Spans: [][2]int{}},
		"partial": {SHA: "b", Spans: [][2]int{{2, 2}}},
		"whole":   {SHA: "c", Spans: [][2]int{{3, 5}}},
	}
	started := BeginRead(root)
	if err := started.Record(obs); err != nil {
		t.Fatal(err)
	}
	if !started.changed() {
		t.Fatal("late readers cannot detect the repeated read")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != wire {
		t.Fatalf("repeated read changed bytes: %q, %v", got, err)
	}
	// The same SHA is insufficient. A count is not a whole-file read, and a
	// plan may license a line it did not show.
	if err := BeginRead(root).Record(Ledger{"counted": {SHA: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := BeginRead(root).Record(Ledger{"partial": {SHA: "b", Spans: [][2]int{{4, 4}}}}); err != nil {
		t.Fatal(err)
	}
	want := header + "\na  -  counted\nb  w1-2,4-4|1-2,4-4  partial\nc  -  whole\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("new evidence was not published: %q, %v", got, err)
	}
	// New keys must sort with existing ones. Filter unsavable keys even
	// when the existing ledger was in perfect order.
	more := Ledger{"before": {SHA: "d"}, "after\nline": {SHA: "e"}, "whole": {SHA: "z"}}
	if err := BeginRead(root).Record(more); err != nil {
		t.Fatal(err)
	}
	want = header + "\nd  -  before\na  -  counted\nb  w1-2,4-4|1-2,4-4  partial\nz  -  whole\n"
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("ledger after inserting new keys: %q, %v", got, err)
	}
}

// Missing keys split runs of untouched records just as existing keys do.
// Reusing a touched row's span storage here would corrupt b when c is read.
func TestOneReadMergesNewAndExistingKeysAmongUntouchedRanges(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	for _, dir := range []string{filepath.Join(root, ".git"), sub} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const first = "a  1-2  b\n"
	const rest = "c  w7-8|7-8,11-12  sub/c\nd    sub/d\ne  -  sub/e\nf  1-4  z\n"
	path := plant(t, root, filepath.FromSlash(header+"\n"+first+"b  w2-3|2-3,6-8  sub/b\n"+rest))
	obs := Ledger{
		"b":  {SHA: "b", Spans: [][2]int{{6, 6}}},
		"cc": {SHA: "new"},
		"dd": {SHA: "more", Spans: [][2]int{}},
	}
	if err := BeginRead(sub).Record(obs); err != nil {
		t.Fatal(err)
	}
	want := filepath.FromSlash(header + "\n" + first + "b  w2-3,6-6|2-3,6-8  sub/b\nc  w7-8|7-8,11-12  sub/c\n" +
		"new  -  sub/cc\nd    sub/d\nmore    sub/dd\ne  -  sub/e\nf  1-4  z\n")
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("mixed read published %q, want %q (err %v)", got, want, err)
	}
}

// A duplicate past the first block requires a full replay. The last row
// for the key wins, and records on both sides of the duplicate survive.
func TestOneReadRepairsALateDuplicateAcrossBlocks(t *testing.T) {
	root, want := savedLedger(t, 600)
	const key = "0000  ą "
	rows := encodeLedger(want)
	const middle = "  0300  ą \n"
	offset := bytes.Index(rows, []byte(middle))
	if offset < 0 {
		t.Fatal("fixture is missing the middle record")
	}
	cut := offset + len(middle)
	path := plant(t, root, string(rows[:cut])+"latest  1-2  "+key+"\n"+string(rows[cut:]))
	obs := Ledger{key: {SHA: "latest", Spans: [][2]int{{5, 6}}}}
	if err := BeginRead(root).Record(obs); err != nil {
		t.Fatal(err)
	}
	want[key] = Observation{SHA: "latest", Spans: [][2]int{{1, 2}, {5, 6}}}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, encodeLedger(want)) {
		t.Fatalf("replayed ledger lost or misordered observations: %v", err)
	}
}

func TestARepeatedReadStillRepairsTheLedger(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	const rows = "a  -  first\nb  1-2  second\n"
	for _, wire := range []string{
		"#mrw-seen v6 previous\n" + rows,
		header + "\ngarbage\n" + rows,
		header + "\na  -  first\n" + rows,
		header + "\nb  1-2  second\na  -  first\n",
		header + "\na  -  first\nb  1-2  second",
		header + "\na  -  first\nb  01-2  second\n",
	} {
		path := plant(t, root, wire)
		if err := BeginRead(root).Record(Ledger{"first": {SHA: "a"}}); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != header+"\n"+rows {
			t.Fatalf("repairing %q: got %q, %v", wire, got, err)
		}
	}
}

func TestARepeatedReadStillRefusesAReadOnlyLedger(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	path := plant(t, root, header+"\na  -  f\n")
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if err := BeginRead(root).Record(Ledger{"f": {SHA: "a"}}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("repeat on a read-only ledger: %v", err)
	}
}

func TestARepeatedReadDoesNotAllocatePerEntry(t *testing.T) {
	const entries = 5950
	root, obs := repeatFixture(t, entries)
	started := BeginRead(root)
	allocs := testing.AllocsPerRun(3, func() {
		if err := BeginRead(root).Record(obs); err != nil {
			t.Fatal(err)
		}
	})
	if !started.changed() {
		t.Fatal("the read did not publish its observation")
	}
	if allocs >= entries/2 {
		t.Fatalf("%.0f allocations checking %d records for a repeated read", allocs, entries)
	}
}

func repeatFixture(t testing.TB, entries int) (string, Ledger) {
	t.Helper()
	root, want := savedLedger(t, entries)
	const key = "0001  ą "
	o, ok := want[key]
	if !ok {
		t.Fatal("fixture is missing the repeated key")
	}
	return root, Ledger{key: o}
}

func BenchmarkRepeatRead(b *testing.B) {
	root, obs := repeatFixture(b, 5950)
	path, err := ReadPath(root)
	if err != nil {
		b.Fatal(err)
	}
	wire, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	started := BeginRead(root)
	for b.Loop() {
		if err := BeginRead(root).Record(obs); err != nil {
			b.Fatal(err)
		}
	}
	if !started.changed() {
		b.Fatal("the read did not publish its observation")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(wire, after) {
		b.Fatalf("repeated read changed the ledger: %v", err)
	}
}

func BenchmarkReadWholeAfterSparseRanges(b *testing.B) {
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	root := b.TempDir()
	whole := Ledger{"f": {SHA: SHA([]byte("sparse"))}}
	if err := Record(root, whole); err != nil {
		b.Fatal(err)
	}
	path, err := ReadPath(root)
	if err != nil {
		b.Fatal(err)
	}
	spans := make([][2]int, 1<<16)
	for i := range spans {
		spans[i] = [2]int{2*i + 1, 2*i + 1}
	}
	sparse := encodeLedger(Ledger{"f": {SHA: whole["f"].SHA, Spans: spans}})
	if len(sparse) < 64<<10 {
		b.Fatal("fixture did not produce a long record")
	}
	for b.Loop() {
		b.StopTimer()
		if err := os.WriteFile(path, sparse, 0o600); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := BeginRead(root).Record(whole); err != nil {
			b.Fatal(err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, encodeLedger(whole)) {
		b.Fatalf("whole-file observation was not saved: %v", err)
	}
}
