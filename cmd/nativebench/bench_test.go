package main

import (
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/apply"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/read"
)

// BenchmarkR1 is the pre-registration's R1 in process: one 40-line range at the
// middle of a 10,000-line file, for its allocations (-benchmem).
func BenchmarkR1(b *testing.B) {
	root := b.TempDir()
	if err := writeLines(filepath.Join(root, "f.txt"), lines(10_000, rand.New(rand.NewPCG(seed, seed)))); err != nil {
		b.Fatal(err)
	}
	spec, err := read.ParseSpec("f.txt:4981-5020")
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, problems := read.Run(io.Discard, root, []read.Spec{spec}, read.Options{Numbers: true}); problems != 0 {
			b.Fatalf("%d problem(s)", problems)
		}
	}
}

// BenchmarkW1 is W1 at 50 hunks over 10 files in process, with no ledger: the
// engine's apply, each file put back before every iteration.
func BenchmarkW1(b *testing.B) {
	root := b.TempDir()
	rng := rand.New(rand.NewPCG(seed, seed))
	orig := map[string][]string{}
	var in []apply.Input
	for f := 0; f < 10; f++ {
		name := fmt.Sprintf("f%03d.txt", f)
		orig[name] = lines(1000, rng)
		for h := 0; h < 5; h++ {
			line := 1 + h*200
			in = append(in, apply.Input{Path: name, Start: line, End: line, Op: "replace", Body: []string{fmt.Sprintf("edited %d", h)}, Lines: -1})
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for name, ls := range orig {
			if err := writeLines(filepath.Join(root, name), ls); err != nil {
				b.Fatal(err)
			}
		}
		b.StartTimer()
		res, err := apply.Apply(root, in, apply.Options{})
		if err != nil {
			b.Fatal(err)
		}
		if res.Failed != 0 || !res.Applied {
			b.Fatalf("%d hunk(s) failed, applied %v", res.Failed, res.Applied)
		}
	}
}

// BenchmarkR3Repo is R3 "repo" in process, the content read from
// workloads in main.go. Counting is a separate, denser workload.
func BenchmarkR3Repo(b *testing.B) {
	benchmarkRepoGrep(b, "func Run", false)
}

func BenchmarkRepoGrepCount(b *testing.B) {
	benchmarkRepoGrep(b, "^package ", true)
}

func benchmarkRepoGrep(b *testing.B, pattern string, count bool) {
	root := os.Getenv("NATIVEBENCH_TREE")
	if root == "" {
		b.Skip("NATIVEBENCH_TREE names no tree")
	}
	re := regexp.MustCompile(pattern)
	var size int
	for b.Loop() {
		var out counter
		if err := repoGrep(&out, root, re, count); err != nil {
			b.Fatal(err)
		}
		if out.n == 0 || size != 0 && out.n != size {
			b.Fatalf("unstable grep output: %d bytes after %d", out.n, size)
		}
		size = out.n
	}
	b.ReportMetric(float64(size), "output-B/op")
}

func repoGrep(w io.Writer, root string, re *regexp.Regexp, count bool) error {
	specs, problems, err := read.Walk(root, nil, read.WalkOptions{Pattern: re})
	if err != nil {
		return err
	}
	if len(problems) != 0 {
		return fmt.Errorf("walk: %v", problems[0])
	}
	if len(specs) == 0 {
		return fmt.Errorf("no files matched %q in %s", re, root)
	}
	opt := read.Options{Numbers: true, NextLine: true, Count: count}
	if count {
		opt.Counts = make(map[string]int)
	}
	observed, missed := read.Run(w, root, specs, opt)
	if missed != 0 || len(observed) != len(specs) || count && len(opt.Counts) != len(specs) {
		return fmt.Errorf("read %d files, observed %d, counted %d, %d problems", len(specs), len(observed), len(opt.Counts), missed)
	}
	return nil
}

func TestRepoGrepMeasuresTheRequestedAnswer(t *testing.T) {
	root := t.TempDir()
	re := regexp.MustCompile("func Run")
	for _, dir := range []string{root, filepath.Join(root, "missing")} {
		if err := repoGrep(io.Discard, dir, re, false); err == nil {
			t.Errorf("accepted a timing for %s", dir)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "f"), []byte("func Run\nnext\nfunc Run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, count := range []bool{false, true} {
		var out strings.Builder
		if err := repoGrep(&out, root, re, count); err != nil {
			t.Fatal(err)
		}
		s := out.String()
		if strings.Contains(s, "-- 2 matching line(s) in 1 file(s)") != count || strings.Contains(s, "2| next") == count {
			t.Errorf("count %t: %s", count, s)
		}
	}
}
