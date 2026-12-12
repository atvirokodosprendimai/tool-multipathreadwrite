package seen

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// A Windows Lstat may defer fetching the file ID until SameFile. An equal
// size and mtime must not hide a replacement made before the late Record.
func TestLateReadSeesReplacementWithSameSizeAndTime(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	stamp := time.Unix(1700000000, 0)
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Record(root, map[string]Observation{"f.txt": {SHA: SHA([]byte(data)), Written: true}}); err != nil {
			t.Fatal(err)
		}
		p, err := ReadPath(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	late := BeginRead(root)
	write("new")
	now, err := os.Lstat(late.path)
	if err != nil || late.before == nil || now.Size() != late.before.Size() || !now.ModTime().Equal(late.before.ModTime()) {
		t.Fatalf("fixture did not tie size and time: %v", err)
	}
	if err := late.Record(map[string]Observation{"f.txt": {SHA: SHA([]byte("old"))}}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root)
	if err != nil || got["f.txt"].SHA != SHA([]byte("new")) || !got["f.txt"].Written {
		t.Fatalf("late read displaced the new write: %v %v", got, err)
	}
}

func TestReadSHAReusesScratchForLargeFiles(t *testing.T) {
	const n = 32
	data := strings.Repeat("x", 64<<10)
	want := SHA([]byte(data))
	var hasher FileHasher
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range n {
		got, err := hasher.ReadSHA(strings.NewReader(data), int64(len(data)))
		if err != nil || got != want {
			t.Fatalf("digest %q, err %v", got, err)
		}
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 256<<10 {
		t.Errorf("%d checks allocated %d bytes", n, got)
	}
}

func TestReadSHABoundsReplacements(t *testing.T) {
	for _, size := range []int64{0, 2, 4, MaxReadBytes + 1, 3} {
		r := strings.NewReader("abc")
		got, err := new(FileHasher).ReadSHA(r, size)
		if (size == 3) != (err == nil) || (err == nil && got != SHA([]byte("abc"))) {
			t.Errorf("size %d: %s, %v", size, got, err)
		}
		if size > MaxReadBytes && r.Len() != 3 {
			t.Fatal("read an oversized replacement")
		}
		if size == 0 && r.Len() != 2 {
			t.Fatal("read beyond the first extra byte")
		}
	}
}

// A file can be read repeatedly, in any order. Coalescing ranges may not
// fill a gap, confuse "known" with "shown", or change the receipt's slices.
func TestFileEvidenceAgreesWithUnsortedOverlappingObservations(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 17))
	for n := 0; n < 40; n++ {
		o := Observation{SHA: "same", Written: n%2 == 0, Spans: [][2]int{}}
		for i := 0; i < n; i++ {
			p := rng.IntN(70) + 1
			s := [2]int{p, p + rng.IntN(6)}
			o.Spans = append(o.Spans, s)
			if i%3 == 1 {
				o.Shown = append(o.Shown, s)
			}
		}
		if n%7 == 1 {
			o.Spans = nil
		}
		spans, shown := slices.Clone(o.Spans), slices.Clone(o.Shown)
		e := NewAliasIndex("", Ledger{"f": o}, nil).File("f", "f", o.SHA)
		primary, known := e.Primary()
		if !known || primary.Whole() != o.Whole() {
			t.Fatalf("whole-file sentinel changed: %v", o)
		}
		for i := 0; i < 80; i++ {
			end := i + rng.IntN(12)
			if _, ok := e.Licence(i, end); ok != o.Covers(i, end) {
				t.Fatalf("licence %d-%d changed for %v", i, end, o)
			}
			if got, want := primary.FirstUnshown(i, end), o.FirstUnshown(i, end); got != want || e.Shows(i, end) != (want == 0) {
				t.Fatalf("first unshown of %d-%d = %d, want %d in %v", i, end, got, want, o)
			}
			if primary.ServedLine(i) != o.ServedLine(i) {
				t.Fatalf("showing of %d changed in %v", i, o)
			}
		}
		if !slices.Equal(o.Spans, spans) || !slices.Equal(o.Shown, shown) {
			t.Fatal("lookup rewrote a caller's spans")
		}
	}
}

func BenchmarkSparseEvidence(b *testing.B) {
	for _, n := range []int{1024, 4096, 16384} {
		spans := make([][2]int, n)
		for i := range spans {
			spans[i] = [2]int{2*i + 1, 2*i + 1}
		}
		ledger := Ledger{"f": {SHA: "s", Spans: spans, Written: true, Shown: spans}}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				e := NewAliasIndex("", ledger, nil).File("f", "f", "s")
				for _, s := range spans {
					if _, ok := e.Licence(s[0], s[1]); !ok || !e.Shows(s[0], s[1]) {
						b.Fatal(s)
					}
				}
			}
		})
	}
}
