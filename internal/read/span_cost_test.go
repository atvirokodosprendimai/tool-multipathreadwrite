package read

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

func TestReadBufferKeepsTheLimitAndOnlyTheNewContents(t *testing.T) {
	short := bytes.Repeat([]byte("s"), 600)
	long := bytes.Repeat([]byte("L"), 2048)
	buf, err := readSized(bytes.NewReader(long), int64(len(short)), 1536, nil)
	if err != nil || len(buf) != 1537 || !bytes.Equal(buf, long[:1537]) {
		t.Fatalf("growth: read %d bytes, %v", len(buf), err)
	}
	again, err := readSized(bytes.NewReader(short), 1536, 1536, buf)
	if err != nil || !bytes.Equal(again, short) {
		t.Fatalf("shrink: read %d bytes, %v", len(again), err)
	}
	if _, err := readSized(iotest.ErrReader(io.ErrUnexpectedEOF), 1024, 1536, again); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read error lost: %v", err)
	}
}

func TestPageRangeRendersTheCapturedVersion(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "f")
	original := []byte("first\r\noriginal\r\nlast\r\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	var source PageSource
	if _, p := Run(io.Discard, root, []Spec{{Path: "f"}}, Options{Numbers: true, Page: &source}); p != 0 || source.Len() != 3 {
		t.Fatalf("capture: %d problems, %d lines", p, source.Len())
	}
	if err := os.WriteFile(path, []byte("first\nreplacement\nlast\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	obs, p := Run(&page, root, []Spec{source.Range(2, 2)}, Options{Numbers: true})
	if p != 0 || obs["f"].SHA != seen.SHA(original) || !strings.Contains(page.String(), "2| original") || strings.Contains(page.String(), "replacement") {
		t.Fatalf("mixed versions: %q, %v (%d)", page.String(), obs, p)
	}
}

func TestMatchBudgetKeepsMissesAndCountsOnlyCompleteHits(t *testing.T) {
	spec := Spec{Path: "x", Data: []byte("a\nb\nc\nd\ne\nf\n"), Ranges: []Range{
		{Start: 5, End: 6, Text: "5-6"}, {Start: 1, End: 2, Text: "1-2"}, {Start: 9, End: 9, Text: "9"},
		{Re: regexp.MustCompile("absent"), Text: "/absent/"},
	}}
	var out bytes.Buffer
	var unshown int
	obs, problems := Run(&out, ".", []Spec{spec}, Options{MaxLines: intp(3), MaxMatches: intp(3), Unshown: &unshown})
	if problems != 4 || unshown != 1 || !strings.Contains(out.String(), "!! no match for 9 (file has 6 lines)") || !strings.Contains(out.String(), "!! no match for /absent/") || !slices.Equal(obs["x"].Spans, [][2]int{{1, 2}, {5, 5}}) {
		t.Fatalf("problems %d, unshown %d, observations %v:\n%s", problems, unshown, obs, out.String())
	}
}

func BenchmarkSparseReadAndMissingEnd(b *testing.B) {
	for _, n := range []int{1024, 4096, 16384} {
		for _, missing := range []bool{false, true} {
			sp, err := ParseSpec("input.txt:/hit/")
			sp.Data = bytes.Repeat([]byte("hit\ngap\nskip\n"), n)
			opt := Options{Numbers: true, NextLine: true, MaxMatches: &n}
			if missing {
				sp, err = ParseSpec("input.txt:/START/,/END/")
				sp.Data = bytes.Repeat([]byte("START\n"), n)
				opt.MaxMatches = nil
			}
			if err != nil {
				b.Fatal(err)
			}
			b.Run(fmt.Sprintf("%d/missing=%t", n, missing), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					obs, p := Run(io.Discard, ".", []Spec{sp}, opt)
					if missing && (p != 1 || len(obs["input.txt"].Spans) != 0) || !missing && (p != 0 || len(obs["input.txt"].Spans) != n) {
						b.Fatalf("n=%d, problems=%d spans=%d", n, p, len(obs["input.txt"].Spans))
					}
				}
			})
		}
	}
}
