package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// The staging path writes t.join(). A streamed digest must describe every
// byte of that representation, including empty lines and a final separator.
func TestSHAOfMatchesStagedBytes(t *testing.T) {
	for _, lines := range [][]string{
		nil, {""}, {"a", "", "b"},
		{strings.Repeat("x", 4095)}, {strings.Repeat("x", 4096)},
		{"\ufeffstart", strings.Repeat("a", 8193), "", "\x00\xff", "end"},
		make([]string, 4097),
	} {
		for _, eol := range []string{"\n", "\r\n", ""} {
			for _, final := range []bool{false, true} {
				file := text{lines: lines, eol: eol, final: final}
				staged := file.join()
				sum := sha256.Sum256([]byte(staged))
				if got, want := shaOf(file), hex.EncodeToString(sum[:]); got != want {
					t.Errorf("%d lines, %d bytes, eol %q, final %t: got %s, want %s", len(lines), len(staged), eol, final, got, want)
				}
			}
		}
	}
}

// BenchmarkSHAOf contrasts equal-sized outputs with different line shapes.
func BenchmarkSHAOf(b *testing.B) {
	for _, tc := range []struct {
		name         string
		count, width int
		eol          string
		final        bool
	}{
		{"Tiny", 1, 5, "\n", true},
		{"Source", 64, 78, "\r\n", true},
		{"BlankLines", 4097, 0, "\n", true},
		{"LongLine1MiB", 1, (1 << 20) - 1, "\n", true},
		{"ManyLines1MiB", 1 << 14, 63, "\n", true},
		{"Unterminated1MiB", 1, 1 << 20, "\n", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			lines := make([]string, tc.count)
			for i := range lines {
				lines[i] = strings.Repeat(string(rune('!'+i%80)), tc.width)
			}
			file := text{lines: lines, eol: tc.eol, final: tc.final}
			staged := file.join()
			sum := sha256.Sum256([]byte(staged))
			want := hex.EncodeToString(sum[:])
			b.SetBytes(int64(len(staged)))
			b.ReportAllocs()
			for b.Loop() {
				if got := shaOf(file); got != want {
					b.Fatalf("got %s, want %s", got, want)
				}
			}
		})
	}
}
