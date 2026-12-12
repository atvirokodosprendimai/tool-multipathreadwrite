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
