package seen

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func sparseRecord(n int) map[string]Observation {
	spans := make([][2]int, n)
	for i := range spans {
		spans[i] = [2]int{3*i + 1, 3*i + 2}
	}
	return map[string]Observation{"f.txt": {SHA: strings.Repeat("a", 64), Spans: spans}}
}

func TestUnrecordedChecksThroughTheLastOfTwoHundredThousandSpans(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	obs := sparseRecord(200000)
	if err := Record(root, obs); err != nil {
		t.Fatal(err)
	}
	if err := Unrecorded(root, obs); err != nil {
		t.Fatalf("a record that fits was refused: %v", err)
	}
	o := obs["f.txt"]
	o.Spans[len(o.Spans)-1][1]++ // the final line was never licensed
	var omitted *OmittedError
	if err := Unrecorded(root, obs); !errors.As(err, &omitted) {
		t.Fatalf("missed the uncovered tail: %v", err)
	}
}

func TestCheckingAnOrderedRecordDoesNotAllocatePerSpan(t *testing.T) {
	o := sparseRecord(2000)["f.txt"]
	want := int64(len(fmt.Sprintf("%s  %s  f.txt\n", o.SHA, formatSpans(o))))
	allocs := testing.AllocsPerRun(3, func() {
		if recordSize("f.txt", o) != want || !covers(o, o) {
			t.Fatal("wrong size or coverage")
		}
	})
	if allocs > 2 {
		t.Fatalf("%.0f allocations checking 2000 ordered spans", allocs)
	}
}

func formatSpans(o Observation) string {
	var b bytes.Buffer
	encodeSpans(&b, o)
	return b.String()
}

func TestSpanEncodingAndSize(t *testing.T) {
	old := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = old })
	for _, tc := range []struct {
		o    Observation
		want string
	}{
		{Observation{}, "-"},
		{Observation{Spans: [][2]int{}}, ""},
		{Observation{Spans: [][2]int{{1, 2}}}, "1-2"},
		{Observation{Spans: [][2]int{{1, 2}, {123, 456}}}, "1-2,123-456"},
		{Observation{Written: true}, "w"},
		{Observation{Written: true, Spans: [][2]int{}}, "w|"},
		{Observation{Written: true, Shown: [][2]int{{4, 6}, {8, 10}}, Spans: [][2]int{{2, 15}}}, "w4-6,8-10|2-15"},
	} {
		tc.o.SHA = "sha"
		if got := formatSpans(tc.o); got != tc.want {
			t.Errorf("encoded %q, want %q", got, tc.want)
		}
		line := "sha  " + tc.want + "  ą b\n"
		maxRecordBytes = int64(len(line))
		if got := recordSize("ą b", tc.o); got != maxRecordBytes {
			t.Errorf("size of %q = %d, want %d", tc.want, got, maxRecordBytes)
		}
		l := Ledger{"ą b": tc.o}
		if got := encodeLedger(l); string(got) != header+"\n"+line {
			t.Errorf("record %q at the limit encoded as %q", tc.want, got)
		}
		maxRecordBytes--
		if got := encodeLedger(l); string(got) != header+"\n" {
			t.Errorf("record %q one byte over the limit encoded as %q", tc.want, got)
		}
	}
}

// #740. A scan from the start for every line made the largest case quadratic.
// Keep disk I/O, parsing and the race detector out of the scaling measurement.
func BenchmarkSparseCoverage(b *testing.B) {
	for _, n := range []int{2000, 20000, 200000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			o := sparseRecord(n)["f.txt"]
			b.ReportAllocs()
			for b.Loop() {
				if !covers(o, o) {
					b.Fatal("not covered")
				}
			}
		})
	}
}

// The sweep answers as the per-line check did: a span not in the record is not
// covered, whatever the order the read listed its spans in.
func TestCoversAnswersAsItDidForSpansInAnyOrder(t *testing.T) {
	r := Observation{SHA: "s", Spans: [][2]int{{1, 3}, {5, 9}, {20, 20}}}
	for _, tc := range []struct {
		spans [][2]int
		want  bool
	}{
		{[][2]int{{1, 3}}, true},
		{[][2]int{{6, 8}, {1, 2}, {20, 20}}, true},
		{[][2]int{{3, 5}}, false}, // the gap at 4
		{[][2]int{{1, 3}, {4, 4}}, false},
		{[][2]int{{9, 10}}, false},
		{[][2]int{{0, 1}}, false},
		{[][2]int{{20, 21}}, false},
		{[][2]int{{5, 4}}, true}, // an empty range is covered trivially
	} {
		if got := covers(r, Observation{SHA: "s", Spans: tc.spans}); got != tc.want {
			t.Errorf("covers(%v, %v) = %v, want %v", r.Spans, tc.spans, got, tc.want)
		}
	}
}

// Review of #740, P3. A whole-file licence merged with the lines already shown of
// the same version is the record that goes over the bound, though the path fits:
// the advice says so, and blames the path only when even the whole-file record
// alone is over.
func TestAWholeFileMergeAtTheExactBoundIsNotBlamedOnThePath(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	sha := strings.Repeat("a", 64)
	old := maxRecordBytes
	t.Cleanup(func() { maxRecordBytes = old })
	maxRecordBytes = 77 // "<sha>  1-1  f.txt\n" is exactly 77 bytes; the w-form is 78
	if err := Record(root, map[string]Observation{"f.txt": {SHA: sha, Spans: [][2]int{{1, 1}}}}); err != nil {
		t.Fatal(err)
	}
	whole := map[string]Observation{"f.txt": {SHA: sha, Written: true}}
	if err := Record(root, whole); err != nil {
		t.Fatal(err)
	}
	err := Unrecorded(root, whole)
	var om *OmittedError
	if !errors.As(err, &om) || !om.MergeSize || om.WholeSize {
		t.Fatalf("Unrecorded returned %v, want a merge-size omission and not a path-too-long one", err)
	}
	if strings.Contains(err.Error(), "path itself is too long") || !strings.Contains(err.Error(), "read the whole file again") {
		t.Errorf("the advice blames the path or names no remedy: %v", err)
	}
	// The pair: a path that really is too long for even the whole-file record.
	maxRecordBytes = 70
	err = Unrecorded(root, map[string]Observation{"longer-name.txt": {SHA: sha}})
	if !errors.As(err, &om) || !om.WholeSize || !strings.Contains(err.Error(), "path itself is too long") {
		t.Errorf("a path too long for even the whole-file record: %v", err)
	}
}
