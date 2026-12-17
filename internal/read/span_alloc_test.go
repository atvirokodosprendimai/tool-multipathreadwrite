//go:build !race

package read

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

func TestBatchReusesTheFileBuffer(t *testing.T) {
	root := t.TempDir()
	// Leave room for filesystem and path resolution costs on long Windows paths.
	const size = 1 << 20
	if err := os.WriteFile(filepath.Join(root, "f"), make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	specs := make([]Spec, 12)
	for i := range specs {
		specs[i].Path = "f"
	}
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	_, problems := Run(io.Discard, root, specs, Options{Stat: true})
	runtime.ReadMemStats(&b)
	if got := b.TotalAlloc - a.TotalAlloc; problems != 0 || got > 4*size {
		t.Fatalf("%d problems, allocated %d bytes for %d reads of %d bytes", problems, got, len(specs), size)
	}
}

// Under -race sync.Pool randomly drops regexp's cached matchers. Counting
// those allocations here would measure the race detector on every line.
func TestDenseHitsAndQuietCountsDoNotAllocatePerLine(t *testing.T) {
	ranges := []Range{{Re: regexp.MustCompile("x")}}
	for _, mode := range []string{"resolve", "quiet"} {
		allocs := func(n int) float64 {
			lines := strings.Split(strings.Repeat("x\n", n-1)+"x", "\n")
			obs := map[string]seen.Observation{"x": {Spans: [][2]int{{n / 2, n}, {1, n/2 + 1}, {1, 1}}}}
			return testing.AllocsPerRun(3, func() {
				if mode == "resolve" {
					got, miss := resolve(ranges, lines, 0, nil)
					if len(miss) != 0 || !slices.Equal(got, []span{{1, n}}) {
						t.Fatalf("spans %v, missed %v", got, miss)
					}
				} else if count, files := licensedCount(obs, nil); count != n || files != 1 {
					t.Fatalf("counted %d lines in %d files", count, files)
				}
			})
		}
		small, large := allocs(8), allocs(16384)
		if large > small+4 {
			t.Errorf("%s allocated %.0f times for one merged run, %.0f on the small control", mode, large, small)
		}
	}
}

// Discovery and --count only ask whether or how many lines match. Each
// should fit beside the read buffer without a []string for all 262144 lines.
func TestGrepDoesNotMaterializeTheFilesLines(t *testing.T) {
	root := t.TempDir()
	data := statSample()
	if err := os.WriteFile(filepath.Join(root, "s"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("^1234567$")
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	specs, problems, err := Walk(root, []string{"s"}, WalkOptions{Pattern: re})
	runtime.ReadMemStats(&b)
	if err != nil || len(problems) != 0 || len(specs) != 1 {
		t.Fatalf("walk: %v, %v, %v", specs, problems, err)
	}
	if got := b.TotalAlloc - a.TotalAlloc; got > 2*uint64(len(data)) {
		t.Errorf("discovery allocated %d bytes for %d bytes of input", got, len(data))
	}

	counts := map[string]int{}
	runtime.ReadMemStats(&a)
	obs, missed := Run(io.Discard, root, specs, Options{Count: true, Counts: counts})
	runtime.ReadMemStats(&b)
	if o := obs["s"]; missed != 0 || counts["s"] != 262144 || o.SHA != seen.SHA(data) || o.Spans == nil || len(o.Spans) != 0 {
		t.Fatalf("count: %v, observed %v, %d problems", counts, obs, missed)
	}
	if got := b.TotalAlloc - a.TotalAlloc; got > 2*uint64(len(data)) {
		t.Errorf("count allocated %d bytes for %d bytes of input", got, len(data))
	}
}

func TestAdjacentRangesReuseOneSplit(t *testing.T) {
	root := t.TempDir()
	data := strings.Repeat("1234567\n", 1<<15)
	if err := os.WriteFile(filepath.Join(root, "f"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	specs := make([]Spec, 12)
	for i := range specs {
		specs[i] = Spec{Path: "f", Ranges: []Range{{Start: i + 1, End: i + 1}}}
	}
	var a, b runtime.MemStats
	var out strings.Builder
	runtime.GC()
	runtime.ReadMemStats(&a)
	_, problems := Run(&out, root, specs, Options{})
	runtime.ReadMemStats(&b)
	if problems != 0 || strings.Count(out.String(), "1234567\n") != len(specs) {
		t.Fatalf("%d problems, output %q", problems, out.String())
	}
	// The bytes, string and slice fit in about 1 MiB. Twelve independent
	// copies of just the slice of strings would take 6 MiB.
	if got := b.TotalAlloc - a.TotalAlloc; got > 4<<20 {
		t.Errorf("allocated %d bytes for %d ranges of the same file", got, len(specs))
	}
}
