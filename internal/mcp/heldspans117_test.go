package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/read"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

// #318. A writer between specs may replace the file. The report still
// contains the old lines but only the final version can be acknowledged.
func TestASpanFromAReplacedVersionIsNotHeld(t *testing.T) {
	var report strings.Builder
	var versions []string
	var specs []read.Spec
	for _, n := range []int{1, 3, 4} {
		data := "B1\nB2\nB3\nB4\n"
		if n == 1 {
			data = "A1\nA2\nA3\nA4\n"
		}
		specs = append(specs, read.Spec{Path: "a.txt", Data: []byte(data), Ranges: []read.Range{{Start: n, End: n}}})
	}
	obs, problems := read.Run(&report, ".", specs, read.Options{Numbers: true, HeaderSHAs: &versions})
	if problems != 0 || len(versions) != 3 || versions[0] == versions[1] || versions[1] != versions[2] {
		t.Fatalf("bad fixture %v: %s", versions, report.String())
	}
	marked, held, err := markServed(report.String(), obs, versions)
	ids := checkpointsIn(marked)
	if err != nil || len(held) != 2 || len(ids) != 2 || !strings.Contains(marked, "A1") || strings.Contains(marked, "open lines 1-1") {
		t.Fatalf("unusable markers: %v %v\n%s", err, held, marked)
	}
	for i, id := range ids {
		p := held[fmt.Sprint(id)]
		if p.Path != "a.txt" || p.SHA != versions[2] || p.Start != 3+i || p.End != 3+i {
			t.Errorf("checkpoint %v: %+v", id, p)
		}
	}
}

func TestReplacedVersionWithSameDisplayedSHAIsNotMarked(t *testing.T) {
	text := "==> a.txt  1L  4B  sha 12345678\n@@ 1-1\n 1| "
	old, newer := "12345678"+strings.Repeat("a", 56), "12345678"+strings.Repeat("b", 56)
	report := text + "old\n" + text + "new\n"
	marked, held, err := markServed(report, map[string]seen.Observation{"a.txt": {SHA: newer}}, []string{old, newer})
	if err != nil || len(held) != 1 || len(checkpointsIn(marked)) != 1 || !strings.Contains(marked, "\n 1| new\n-- ck ") || strings.Contains(marked, "\n 1| old\n-- ck ") {
		t.Fatalf("%v %v: %s", err, held, marked)
	}
}
