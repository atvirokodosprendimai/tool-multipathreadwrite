package seen

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// ADR-108 T5. The ledger's loader kept bufio.Scanner's default ~64 KiB line
// limit while the writer put every span of a path on one line: enough sparse
// reads made a record the loader could not read, and since Record loads first,
// no later read could repair it. Save and load share a record bound: a record
// within it reads back, a longer one is left out on save (that file needs
// reading again; nothing is widened), and a ledger line past it — written by an
// older binary — discards the ledger as a stale header does.
func TestALedgerRecordTheWriterSavesTheLoaderReads(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	sha := strings.Repeat("a", 64)
	spans := make([][2]int, 0, 10000)
	for i := 0; i < 10000; i++ {
		spans = append(spans, [2]int{2*i + 1, 2*i + 1})
	}

	root := t.TempDir()
	if err := Record(root, map[string]Observation{"a.txt": {SHA: sha, Spans: spans}}); err != nil {
		t.Fatal(err)
	}
	l, err := Load(root)
	if err != nil || len(l["a.txt"].Spans) != 10000 {
		t.Fatalf("a record of 10,000 spans did not read back: %d spans, %v", len(l["a.txt"].Spans), err)
	}
	if err := Record(root, map[string]Observation{"b.txt": {SHA: sha}}); err != nil {
		t.Fatalf("a Record after the long record failed: %v", err)
	}

	old := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = old })
	maxRecordBytes = 1000
	// Dropping the line must not leave the ledger backed by a buffer
	// large enough to hold all 10,000 spans until the sync finishes.
	longRecord := Observation{SHA: sha, Spans: spans}
	buf := encodeLedger(Ledger{"a.txt": longRecord})
	if int64(cap(buf)) >= recordSize("a.txt", longRecord) {
		t.Errorf("omitted line retained a %d-byte ledger buffer", cap(buf))
	}
	small := t.TempDir()
	// b.txt first: a save that wrote a.txt's long record would make the next
	// Load discard the whole ledger, b.txt with it. Recorded the other way
	// round, the Record of b.txt would start from that empty ledger and hide it.
	if err := Record(small, map[string]Observation{"b.txt": {SHA: sha}}); err != nil {
		t.Fatal(err)
	}
	if err := Record(small, map[string]Observation{"a.txt": longRecord}); err != nil {
		t.Fatalf("a Record of a record over the bound failed: %v", err)
	}
	l, err = Load(small)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := l["a.txt"]; kept {
		t.Error("a record over the bound was saved")
	}
	if _, ok := l["b.txt"]; !ok {
		t.Error("a record within the bound was lost")
	}

	p, err := writePath(small)
	if err != nil {
		t.Fatal(err)
	}
	long := header + "\n" + sha + "  " + strings.Repeat("1-1,", 1000) + "1-1  d.txt\n"
	if err := os.WriteFile(p, []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := Load(small); err != nil || len(l) != 0 {
		t.Errorf("a ledger line past the bound loaded %d record(s), %v; want an empty ledger and no error", len(l), err)
	}
}

// A rejected last record must not copy a nearly full buffer of valid lines.
func TestOmittedRecordDoesNotGrowLedger(t *testing.T) {
	old := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = old })
	maxRecordBytes = 1000
	sha := strings.Repeat("a", 64)
	l := Ledger{}
	for i := range 13 {
		l[fmt.Sprintf("a%02d", i)] = Observation{SHA: sha}
	}
	prefix := encodeLedger(l)

	// A count of spans alone cannot decide this: 100 short ranges fit,
	// but four-digit endpoints put this line over the limit.
	shown := make([][2]int, 100)
	for i := range shown {
		n := 1000 + 2*i
		shown[i] = [2]int{n, n}
	}
	l["z"] = Observation{SHA: sha, Written: true, Shown: shown}
	got := encodeLedger(l)
	if string(got) != string(prefix) {
		t.Fatal("omitting the last record changed the ledger bytes")
	}
	if cap(got) > cap(prefix) {
		t.Fatalf("omitting the last record grew the ledger buffer from %d to %d bytes", cap(prefix), cap(got))
	}
}

func TestLedgerEncodingDoesNotAllocatePerEntry(t *testing.T) {
	const entries = 256
	o := Observation{
		SHA: strings.Repeat("a", 64), Written: true,
		Shown: [][2]int{{1, 2}}, Spans: [][2]int{{1, 4}, {9, 9}},
	}
	l := Ledger{}
	var want strings.Builder
	want.WriteString(header + "\n")
	for i := range entries {
		key := fmt.Sprintf("%03d  ą", i)
		l[key] = o
		want.WriteString(o.SHA + "  w1-2|1-4,9-9  " + key + "\n")
	}
	// The longer key sorts between two fitting lines. Omitting it must
	// leave both neighbours intact, including their spaces and final LF.
	old := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = old })
	maxRecordBytes = int64(len(o.SHA + "  w1-2|1-4,9-9  000  ą\n"))
	l["000  ą!"] = o
	l["a\nb"] = o

	var got []byte
	allocs := testing.AllocsPerRun(3, func() { got = encodeLedger(l) })
	if string(got) != want.String() {
		t.Fatal("ledger bytes differ at the record limit")
	}
	if allocs >= entries {
		t.Fatalf("%.0f allocations encoding %d entries", allocs, entries)
	}
}

// A duplicate ends the sorted prefix. It still replaces the earlier whole
// file, and neither an invalid row nor a long one may hide the next record.
func TestLoadingAnUnorderedLedgerKeepsTheLastValidRecord(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	sha := SHA([]byte("body"))
	long := strings.Repeat("x", 70<<10)
	plant(t, root, header+"\n"+sha+"  -  a\n"+sha+"  -  b\n"+
		sha+"  w1-2|1-2,5-6  a\nbad row\n"+sha+"  -  "+long+"\n"+sha+"    c\r")
	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	want := Ledger{
		"a":   {SHA: sha, Written: true, Shown: [][2]int{{1, 2}}, Spans: [][2]int{{1, 2}, {5, 6}}},
		"b":   {SHA: sha},
		long:  {SHA: sha},
		"c\r": {SHA: sha, Spans: [][2]int{}},
	}
	checkLoadedLedger(t, got, want)
}

func checkLoadedLedger(t testing.TB, got, want Ledger) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("loaded %d records, want %d", len(got), len(want))
	}
	for key, o := range want {
		if v, ok := got[key]; !ok || !reflect.DeepEqual(v, o) {
			t.Fatalf("key %.80q: got %#v (present %v), want %#v", key, v, ok, o)
		}
	}
}

func savedLedger(t testing.TB, entries int) (string, Ledger) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	want := Ledger{}
	for i := range entries {
		key := fmt.Sprintf("%04d  ą ", i)
		o := Observation{SHA: SHA([]byte(key))}
		if i%2 == 0 {
			o.Spans = [][2]int{} // --count hashed the file but served no lines
		}
		want[key] = o
	}
	if err := Record(root, want); err != nil {
		t.Fatal(err)
	}
	return root, want
}

// Load more than the grouped prefix. Scanner reuse and the switch back to
// individual lines must preserve every record without copying each line.
func TestLoadingWholeAndCountedFilesDoesNotAllocatePerEntry(t *testing.T) {
	const entries = 9000
	root, want := savedLedger(t, entries)

	var got Ledger
	allocs := testing.AllocsPerRun(3, func() {
		var err error
		got, err = Load(root)
		if err != nil {
			t.Fatal(err)
		}
	})
	checkLoadedLedger(t, got, want)
	if allocs >= entries/2 {
		t.Fatalf("%.0f allocations loading %d records", allocs, entries)
	}
}

func BenchmarkLoadLedger(b *testing.B) {
	for _, entries := range []int{1, 693, 5950} {
		b.Run(fmt.Sprint(entries), func(b *testing.B) {
			root, want := savedLedger(b, entries)
			var got Ledger
			for b.Loop() {
				var err error
				got, err = Load(root)
				if err != nil || len(got) != entries {
					b.Fatalf("loaded %d records, want %d, err %v", len(got), entries, err)
				}
			}
			checkLoadedLedger(b, got, want)
		})
	}
}
