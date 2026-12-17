package read

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

// TestTheUnchangedAnswerCountsTheBytesItDidNotServe holds the line and byte
// counts the --if-changed answer gives for a file that still has the quoted sha,
// for every terminator lines.Split knows, a byte order mark, an empty file, a
// range, context, the line after a range, and --max-lines. Every count is written
// out by hand, so the oracle shares nothing with spanSize.
func TestTheUnchangedAnswerCountsTheBytesItDidNotServe(t *testing.T) {
	one := 1
	for _, tc := range []struct {
		body    string
		ranges  []Range
		context int
		next    bool
		max     *int
		n, size int
	}{
		{body: "a\nbb\n", n: 2, size: 5},
		{body: "a\nbb\n", max: &one, n: 1, size: 2},
		{body: "a\nbb", n: 2, size: 4},
		{body: "a\r\nbb\r\n", n: 2, size: 7},
		{body: "a\r\nbb\r\n", max: &one, n: 1, size: 3},
		{body: "a\r\nbb", n: 2, size: 5},
		{body: "a\rbb\r", n: 2, size: 5},
		{body: "a\rbb\r", max: &one, n: 1, size: 2},
		{body: "a\rbb", n: 2, size: 4},
		{body: "a\nb\r\nc\n", n: 3, size: 7},
		{body: "solo", n: 1, size: 4},
		{body: "solo\n", max: &one, n: 1, size: 5},
		{body: "\xef\xbb\xbfa\nb\n", n: 2, size: 7},
		{body: "\xef\xbb\xbfa\nb\n", max: &one, n: 1, size: 5},
		{body: "", n: 0, size: 0},
		{body: "a\nbb\nccc\n", ranges: []Range{{Start: 2, End: 2, Text: "2"}}, n: 1, size: 3},
		{body: "a\nbb\nccc\n", ranges: []Range{{Re: regexp.MustCompile("bb"), Text: "/bb/"}}, context: 1, n: 3, size: 9},
		{body: "a\nbb\nccc\n", ranges: []Range{{Start: 1, End: 1, Text: "1"}}, next: true, n: 2, size: 5},
		{body: "a\r\nbb\r\nccc", ranges: []Range{{Start: 2, End: 3, Text: "2-3"}}, n: 2, size: 7},
	} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		opt := Options{IfChanged: map[string]string{"f.txt": seen.SHA([]byte(tc.body))[:8]}, MaxLines: tc.max, Context: tc.context, NextLine: tc.next}
		_, problems := Run(&out, root, []Spec{{Path: "f.txt", Ranges: tc.ranges}}, opt)
		want := fmt.Sprintf("— %d lines, %d bytes not served\n", tc.n, tc.size)
		if problems != 0 || !bytes.HasSuffix(out.Bytes(), []byte(want)) {
			t.Errorf("%q ranges %v -C %d next %v max-lines %v: problems %d, answer %q; want it to end %q", tc.body, tc.ranges, tc.context, tc.next, tc.max != nil, problems, out.String(), want)
		}
	}
}

// The same path, size and reusable buffer can contain a different version.
// The first range must not be licensed in the second version (ADR-005).
func TestAdjacentRangesNoticeAnEqualSizeEdit(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "f")
	old := bytes.Repeat([]byte("old\n"), 256)
	fresh := bytes.Repeat([]byte("new\n"), 256)
	if err := os.WriteFile(file, old, 0o600); err != nil {
		t.Fatal(err)
	}
	prev := afterResolveFn
	t.Cleanup(func() { afterResolveFn = prev })
	calls := 0
	afterResolveFn = func() {
		calls++
		if calls == 2 {
			if err := os.WriteFile(file, fresh, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	specs := []Spec{
		{Path: "f", Ranges: []Range{{Start: 1, End: 1}}},
		{Path: "f", Ranges: []Range{{Start: 2, End: 2}}},
	}
	var out bytes.Buffer
	obs, problems := Run(&out, root, specs, Options{Numbers: true})
	o := obs["f"]
	if problems != 0 || !bytes.Contains(out.Bytes(), []byte("1| old\n")) || !bytes.Contains(out.Bytes(), []byte("2| new\n")) ||
		o.SHA != seen.SHA(fresh) || len(o.Spans) != 1 || o.Spans[0] != [2]int{2, 2} {
		t.Fatalf("%d problems, observation %+v:\n%s", problems, o, out.String())
	}
}
