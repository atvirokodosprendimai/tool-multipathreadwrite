// Package lines numbers a file's lines, once, for every surface that addresses
// them: the write engine, the read that licenses a write, --grep, MCP paging and
// the plan compilers. ADR-065: they used to split independently, so a CR-only
// file was one line to read and three to write, and a write to its line 2 applied
// though read had never served it.
package lines

import (
	"bytes"
	"fmt"
	"iter"
	"strings"
)

// Split splits s into lines by the terminator s itself uses, and reports that
// terminator and whether s ended with it. Three are recognised (ADR-005 §3), in
// the order that makes each unambiguous: text whose every "\n" is "\r\n" is
// CRLF; text with no "\n" at all but a "\r" is CR-only (old Mac), whose interior
// would otherwise be one unaddressable line; anything else is LF, including text
// that MIXES them — there a stray "\r" stays part of its line, which is what
// keeps untouched lines byte-identical. Empty text has no lines.
func Split(s string) (ls []string, eol string, final bool) {
	if s == "" {
		return nil, "\n", false
	}
	eol = eolOf(s, strings.IndexByte)
	final = strings.HasSuffix(s, eol)
	if final {
		s = s[:len(s)-len(eol)]
	}
	return strings.Split(s, eol), eol, final
}

// SplitSeq yields the same lines as Split, borrowing the bytes of b.
// A search can stop at its first hit without copying or indexing the file.
func SplitSeq(b []byte) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		if len(b) == 0 {
			return
		}
		sep := []byte(eolOf(b, bytes.IndexByte))
		bytes.SplitSeq(bytes.TrimSuffix(b, sep), sep)(yield)
	}
}

// Count returns the number of lines Split gives for b without building them
// (#822): a header-only read needs the number, not the lines. Split's three
// terminators each end in one byte it can count: CRLF and LF both end in "\n",
// and text with no "\n" is CR-only when it holds a "\r" (eolOf); Split drops a
// final terminator, so a last byte that is not one adds the last line.
func Count(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	sep := byte('\n')
	n := bytes.Count(b, []byte{sep})
	if n == 0 {
		sep = '\r'
		n = bytes.Count(b, []byte{sep})
	}
	if b[len(b)-1] != sep {
		n++
	}
	return n
}

// Use the native byte search on either input without copying it. A single
// bare LF settles the question, even when earlier lines ended in CRLF.
func eolOf[T string | []byte](s T, indexByte func(T, byte) int) string {
	i := indexByte(s, '\n')
	if i < 0 {
		if indexByte(s, '\r') >= 0 {
			return "\r"
		}
		return "\n"
	}
	for i >= 0 {
		if i == 0 || s[i-1] != '\r' {
			return "\n"
		}
		s = s[i+1:]
		i = indexByte(s, '\n')
	}
	return "\r\n"
}

// NotRegular is why mrw does not open a pipe, a socket or a device to split it
// into lines, wherever the path came from: opening a FIFO for reading blocks
// until something writes to it, and a device can stream without end (ADR-007,
// ADR-073).
const NotRegular = "not a regular file: mrw would block on a pipe or stream a device without end"

// nulScan is how many leading bytes Unsplittable searches for a NUL.
const nulScan = 8192

// Unsplittable names what makes b impossible to edit by line, or returns "":
// a UTF-32 or UTF-16 byte-order mark, or a NUL byte in the first 8 KiB
// (ADR-073). Split works on bytes and "\n", and UTF-16 puts a NUL beside every
// ASCII byte, so a "line" of it is half a character pair and an edit written in
// UTF-8 lands between the halves: the v1.25.1 round rewrote a UTF-16 file that
// way at exit 0. The marks are checked longest first, because FF FE is the
// start of UTF-32LE's FF FE 00 00.
func Unsplittable(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE, 0x00, 0x00}):
		return "is UTF-32 (BOM FF FE 00 00)"
	case bytes.HasPrefix(b, []byte{0x00, 0x00, 0xFE, 0xFF}):
		return "is UTF-32 (BOM 00 00 FE FF)"
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		return "is UTF-16 (BOM FF FE)"
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		return "is UTF-16 (BOM FE FF)"
	}
	head := b
	if len(head) > nulScan {
		head = head[:nulScan]
	}
	if i := bytes.IndexByte(head, 0); i >= 0 {
		return fmt.Sprintf("holds a NUL byte at offset %d", i)
	}
	return ""
}
