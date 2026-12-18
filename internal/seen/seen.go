// Package seen is mrw's record of what it last observed each file to be.
//
// It exists to make one guarantee: mrw will not edit a file whose current
// contents it has never seen. That is the property the harness's own Write tool
// has — it refuses to overwrite a file you have not Read — and the reason is
// that an edit is written against a picture of the file, so a picture that is
// out of date silently writes the wrong thing into the wrong place.
//
// A range edit needs it more than a whole-file write does, not less: an address
// like "replace 42-58" means nothing without the version of the file those line
// numbers were counted in.
//
// So the record is not "mrw hashed this file" but "mrw SERVED these lines of
// it". A read that rendered no content — `--stat` — observes nothing, and a
// read of lines 1-5 licenses an edit to lines 1-5 and not to line 40. Whoever
// counted the line numbers is the caller, and the caller has only seen what was
// printed to them.
//
// The ledger is updated on READ and on WRITE, recording what the file is after
// each. So a chain of edits flows without re-reading — mrw already knows what it
// just produced, and knows all of it — while anything that changed the file
// BEHIND mrw's back leaves the recorded sha and the real one disagreeing, and
// the next write is refused.
package seen

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/regular"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/state"
)

// Name is the ledger's filename inside the state directory. The DIRECTORY is
// resolved by internal/state and is deliberately outside the working tree —
// mrw used to write this beside your source, where nothing ignored it and one
// copy was committed by accident. See ADR-004.
const Name = "seen"

// Observation is what mrw last saw one file to be: the whole-file SHA-256, and
// the line spans it actually served to the caller.
//
// A nil Spans means the WHOLE file — what a plain `mrw read path` observes, and
// what a write observes about the file it just produced. An empty-but-non-nil
// Spans means the file was hashed and nothing was shown, which licenses no
// edit at all.
//
// Written tells those two wholes apart (ADR-118). A file mrw just wrote is
// wholly LICENSED — mrw produced every line, so a chain of edits needs no
// re-read (ADR-005) — but the caller was not SHOWN it: Shown holds the lines a
// read has served of this version since the write. occurrence=N counts matches,
// and a count is only good in lines the caller saw, so it asks ServedLine.
type Observation struct {
	SHA   string
	Spans [][2]int
	// Written and Shown describe the ledger, not a read, so they stay out of
	// mrw_read's receipt, which serializes observations (ADR-111).
	Written bool     `json:"-"`
	Shown   [][2]int `json:"-"`
	indexed bool     // read-only snapshot with disjoint, ascending runs
}

// Whole reports whether this observation covers the entire file.
func (o Observation) Whole() bool { return o.Spans == nil }

// Indexed returns a read-only view for repeated licence queries. An
// observation may concatenate several specs of the same file, in any order.
// Keep nil (whole) distinct from an empty set and never sort the receipt.
func (o Observation) Indexed() Observation {
	if !o.indexed {
		o.Spans = orderedRuns(o.Spans)
		o.Shown = orderedRuns(o.Shown)
		o.indexed = true
	}
	return o
}

func orderedRuns(in [][2]int) [][2]int {
	for i, s := range in {
		if s[1] < s[0] || i > 0 && (s[0] <= in[i-1][1] || s[0] == in[i-1][1]+1) {
			valid := make([][2]int, 0, len(in))
			for _, p := range in {
				if p[1] >= p[0] {
					valid = append(valid, p)
				}
			}
			return mergeSpans(valid)
		}
	}
	return in
}

// runEnd returns the last covered line of the run containing line.
func runEnd(runs [][2]int, line int) (int, bool) {
	i := sort.Search(len(runs), func(i int) bool { return runs[i][1] >= line })
	if i == len(runs) || runs[i][0] > line {
		return 0, false
	}
	return runs[i][1], true
}

// ServedLine reports whether line was shown to the caller in this version: a
// read's spans, or, for a file mrw wrote, the lines read since (ADR-118).
func (o Observation) ServedLine(line int) bool {
	if o.Written {
		if o.indexed {
			_, ok := runEnd(o.Shown, line)
			return ok
		}
		return Observation{Spans: o.Shown}.coversLine(line)
	}
	return o.Covers(line, line)
}

// FirstUnshown is the first line of start-end the caller was not shown in this observation, or 0.
func (obs Observation) FirstUnshown(start, end int) int {
	if obs.indexed {
		if end < start || (!obs.Written && obs.Whole()) {
			return 0
		}
		runs := obs.Spans
		if obs.Written {
			runs = obs.Shown
		}
		last, ok := runEnd(runs, start)
		if !ok {
			return start
		}
		if last < end {
			return last + 1
		}
		return 0
	}
	for l := start; l <= end; l++ {
		if !obs.ServedLine(l) {
			return l
		}
	}
	return 0
}

// Covers reports whether every line in [start,end] was served. A whole-file
// observation covers everything, and an empty span set covers nothing.
func (o Observation) Covers(start, end int) bool {
	if o.Whole() || end < start {
		return true
	}
	if o.indexed {
		last, ok := runEnd(o.Spans, start)
		return ok && last >= end
	}
	for line := start; line <= end; line++ {
		if !o.coversLine(line) {
			return false
		}
	}
	return true
}

func (o Observation) coversLine(line int) bool {
	for _, s := range o.Spans {
		if line >= s[0] && line <= s[1] {
			return true
		}
	}
	return false
}

// Served renders the spans the way a diagnostic should quote them.
func (o Observation) Served() string {
	// A written-shaped record (ADR-118, ADR-161, ADR-167) is licensed beyond
	// what a read has shown. The ledger holds no source for the licence (a
	// write, a --sub plan and a --quiet read record alike), so say what was
	// shown and what is licensed, and nothing about who licensed it (ADR-182).
	if o.Written {
		shown := "no lines"
		if len(o.Shown) > 0 {
			shown = quoteSpans(o.Shown)
		}
		licence := "the whole file"
		switch {
		case o.Spans == nil:
		case len(o.Spans) == 0:
			licence = "none"
		default:
			licence = quoteSpans(o.Spans)
		}
		return shown + ", and licensed " + licence
	}
	if o.Whole() {
		return "the whole file"
	}
	if len(o.Spans) == 0 {
		return "no lines"
	}
	return quoteSpans(o.Spans)
}

// quoteSpans renders spans for a diagnostic: "lines 1-3,7".
func quoteSpans(spans [][2]int) string {
	parts := make([]string, 0, len(spans))
	for _, s := range spans {
		if s[0] == s[1] {
			parts = append(parts, strconv.Itoa(s[0]))
			continue
		}
		parts = append(parts, fmt.Sprintf("%d-%d", s[0], s[1]))
	}
	return "lines " + strings.Join(parts, ",")
}

// Ledger maps a path to the observation mrw last made of it.
type Ledger map[string]Observation

// Load reads the ledger. A missing file is an empty ledger, not an error: no
// observations yet is the normal starting state.
// The ledger's first line is `#mrw-seen v<N> <writer>`. N is bumped whenever an
// older file's contents can no longer be trusted — not merely when the format
// changes — because the whole point is to discard a ledger whose entries mean
// something different from what they say. v2 exists because of the
// served-nothing bug described in Load; v3 because an MCP checkpoint up to
// v1.37.1 spanned the gaps of a sparse read, so a v2 span may cover lines no
// read served (ADR-108 T10); v4 because a v3 whole-file record does not say
// whether the caller read the file or mrw wrote it, and occurrence=N needs to
// know (ADR-118). v5 only adds the writer to the line (ADR-150), so a v4 file
// is still trusted. v6 adds the line `w<shown>|<licensed>` of a --sub plan
// (ADR-161), which an mrw reading v5 would take for a path no file has and
// keep, or write back as a whole-file licence: v6 makes that mrw leave the
// ledger alone (ADR-150), and v4 and v5 are still trusted, holding no such line.
const (
	headerTag     = "#mrw-seen v"
	formatVersion = 6
	oldestCurrent = 4
)

// writer is the mrw that writes the ledger, as `mrw version` prints it (ADR-150).
// Atomic because in-process tests run commands concurrently, and every command
// names it before it starts.
var writer atomic.Pointer[string]

// SetWriter names the mrw that writes the ledger. cmd/mrw calls it before any
// command runs; a binary that never does writes "unknown" (ADR-150).
func SetWriter(v string) { writer.Store(&v) }

// writerName is the name save writes and the notice prints: printable, and
// "unknown" when nobody named one.
func writerName() string {
	if p := writer.Load(); p != nil {
		if name := printable(*p); name != "" {
			return name
		}
	}
	return "unknown"
}

// format is what a ledger's first line says about the entries below it.
type format int

const (
	// formatOlder is a format this mrw no longer trusts, or no header at all.
	formatOlder format = iota
	// formatCurrent is parsed.
	formatCurrent
	// formatNewer was written by a newer mrw: its entries may mean something
	// this mrw cannot know, so it licenses nothing and is never written over.
	formatNewer
)

// readHeader judges a ledger's first line by its format number (ADR-150), and
// returns the writer it names. Before v5 the line was compared byte for byte,
// so every other line, a newer format included, read as stale. A CR anywhere
// means the file was not written by mrw (ADR-068) and is older.
func readHeader(line string) (format, string) {
	rest, ok := strings.CutPrefix(line, headerTag)
	if !ok || strings.ContainsRune(line, '\r') {
		return formatOlder, ""
	}
	num, writer, _ := strings.Cut(rest, " ")
	// A canonical decimal: digits only, no sign, no leading zero. Its range error
	// is ignored on purpose: past int's range Atoi returns the largest int, which
	// is newer, so such a ledger is kept rather than read as older and written
	// over (the Codex review of #403).
	if num == "" || strings.Trim(num, "0123456789") != "" || (len(num) > 1 && num[0] == '0') {
		return formatOlder, ""
	}
	n, _ := strconv.Atoi(num)
	switch {
	case n > formatVersion:
		return formatNewer, printable(writer)
	case n >= oldestCurrent:
		return formatCurrent, writer
	}
	return formatOlder, ""
}

// printable keeps what a terminal shows as written, at most 80 runes: a writer
// named by a newer ledger is printed on stderr, and the file is not mrw's to vouch for.
func printable(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == 80 {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			n++
		}
	}
	return b.String()
}

// Load is the ledger as root sees it: the checkout's entries below root, keyed
// relative to it (ADR-161 Decision 14).
func Load(root string) (Ledger, error) {
	top, prefix := state.Checkout(root)
	l, _, err := loadLedger(top, nil)
	if err != nil {
		return nil, err
	}
	return within(l, prefix), nil
}

const ledgerBlockBytes = 8 << 10

// loadLedger checks the format and reads the entries from the same open
// file. A non-nil second result protects a newer ledger from replacement,
// even when its header names no writer (ADR-150). With prior, untouched
// records can stay in prior.kept instead of the returned map.
func loadLedger(top string, prior *repeatRead) (Ledger, *string, error) {
	path, err := ReadPath(top)
	if err != nil {
		return nil, nil, err
	}
	// ADR-109: a legacy ledger sits in the checkout; one that is not a regular
	// file licenses nothing, and is not waited on.
	f, info, err := regular.Open(path)
	if os.IsNotExist(err) || errors.Is(err, regular.ErrNotRegular) {
		return Ledger{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	// Scan the header on its own. Afterwards, a block of complete lines
	// can share one immutable string instead of copying each scanner token.
	var grouped bool
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if grouped {
			if i := bytes.LastIndexByte(data[:min(len(data), ledgerBlockBytes)], '\n'); i >= 0 {
				return i + 1, data[:i], nil
			}
		}
		return scanLF(data, atEOF)
	})
	// ADR-108: the loader reads a record as long as save may write.
	// The initial buffer bounds the token too (bufio.Scanner takes the larger
	// of max and cap(buf)), so it may not exceed the record bound.
	initial := min(64<<10, maxRecordBytes, max(4096, info.Size()))
	sc.Buffer(make([]byte, initial), int(maxRecordBytes))
	if !sc.Scan() {
		return Ledger{}, nil, sc.Err()
	}
	// A ledger without the current header is DISCARDED, not parsed.
	//
	// Up to v0.0.11 a ranged read that served nothing recorded the whole file,
	// and on disk that entry is byte-identical to a legitimate whole-file
	// read: `<sha>  -  <path>` either way. No parse-time rule can tell a
	// poisoned entry from a good one, so the fixed binary would honour the
	// poisoned licence and silently permit an edit to lines the caller was
	// never shown — for the people who upgraded, which is the moment they
	// would assume they were safe.
	//
	// Dropping it is cheap and cannot lose data: the ledger is a cache of
	// observations, so the worst it costs is one re-read, and the failure
	// direction is a refusal rather than a wrong write.
	header := sc.Text()
	switch f, w := readHeader(header); f {
	case formatNewer:
		return Ledger{}, new(w), nil
	case formatOlder:
		// EMPTY and nil, not an error. A stale ledger is a recoverable
		// condition: Record calls Load first, so returning an error here would
		// stop save from ever running, the v2 header would never be written,
		// and every later run would hit the same stale file. The ledger could
		// never heal itself. Staleness travels out of band instead — see
		// IsStale, which the CLI consults to say so once.
		return Ledger{}, nil, nil
	}
	if prior != nil && path == prior.path && header == ledgerHeader() {
		prior.info = info
		prior.size = int64(len(header)) + 1
	}
	// Size the map from a bounded prefix of the sorted records we save.
	// A byte count alone mistakes one long record for thousands of keys.
	// Stop grouping on disorder or damage so a few surviving keys cannot
	// retain a whole file of duplicates or rejected lines.
	grouped = true
	var blocks []string
	var last string
	n := 0
	for grouped && sc.Scan() {
		block := sc.Text()
		blocks = append(blocks, block)
		for line := range strings.SplitSeq(block, "\n") {
			n++
			sha, rest, _ := strings.Cut(line, "  ")
			_, path, _ := strings.Cut(rest, "  ")
			if n >= 8192 || len(line) > ledgerBlockBytes || sha == "" || path <= last {
				grouped = false
				break
			}
			last = path
		}
		// Once a read needs at most half the entries, validate the rest
		// directly. The map estimate bounds preallocation, not ledger size.
		if grouped && prior != nil && prior.info != nil && len(prior.want) <= n/2 {
			var selected Ledger
			selected, blocks = prior.selectRecords(blocks, sc)
			if selected != nil {
				return selected, nil, nil
			}
			prior.info = nil
			grouped = false
		}
	}
	// The estimate never decides what is licensed. Parse the entire last
	// block even if the estimate stopped partway through it.
	l := make(Ledger, n)
	if prior != nil && prior.info != nil {
		prior.paths = make([]string, 0, n+1)
	}
	add := func(line string) {
		p, obs, ok := parseLine(line)
		// Never grow a second large buffer for a sparse record that the
		// incoming read might replace with a whole-file licence.
		if prior != nil && len(line) > ledgerBlockBytes {
			prior.info = nil
		}
		if prior != nil && prior.info != nil {
			prior.checkLine(line, p, obs)
			prior.paths = append(prior.paths, p)
		}
		if ok {
			l[p] = obs
		}
	}
	for _, block := range blocks {
		for line := range strings.SplitSeq(block, "\n") {
			add(line)
		}
	}
	// Never resume a failed scanner. A second Scan after ErrTooLong can
	// return the very bytes it rejected as an unterminated final record.
	for !grouped && sc.Err() == nil && sc.Scan() {
		add(sc.Text())
	}
	// ADR-108: a line past the bound can only be an older binary's; it is
	// discarded with the ledger, as a stale header is, never parsed loosely.
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		if prior != nil {
			prior.info = nil
		}
		return Ledger{}, nil, nil
	}
	return l, nil, sc.Err()
}

// IsStale reports whether a ledger exists on disk that this mrw will not
// trust. It is separate from Load because the two answers have different
// consequences: Load must hand back an empty ledger and no error so the next
// write can heal the file, while the CLI wants to SAY so once — a refusal the
// caller cannot account for looks like a bug, and "read it again" is the whole
// remedy.
func IsStale(root string) (bool, error) {
	path, err := ReadPath(root)
	if err != nil {
		return false, err
	}
	// ADR-109: a legacy ledger sits in the checkout; one that is not a regular
	// file is no ledger at all, and nothing to report as stale.
	f, _, err := regular.Open(path)
	if os.IsNotExist(err) || errors.Is(err, regular.ErrNotRegular) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Split(scanLF)
	sc.Buffer(make([]byte, min(64<<10, maxRecordBytes)), int(maxRecordBytes))
	if !sc.Scan() {
		return false, sc.Err() // an empty file is not a stale one
	}
	got, _ := readHeader(sc.Text())
	return got == formatOlder, nil
}

// StaleNotice is what the CLI prints when IsStale reports true: one sentence,
// the two causes and the remedy. The history of the fixes that made an old
// ledger untrustworthy is in the ADRs, not in a message read on every upgrade
// (ADR-136). It claims no discard: Load sets the ledger aside, and only a call
// that records replaces the file (Record), which help, check, iter, seen and a
// refused write never do (ADR-157 Decision 5).
const StaleNotice = "mrw: the read ledger was written by an older mrw, or its line endings were changed; " +
	"it is not used, and the next recorded read or write replaces it. Read the files you mean to edit again."

// Newer reports whether the ledger was written in a format newer than this
// mrw's, and the writer it names (ADR-150). A missing, empty or non-regular
// ledger is not newer.
func Newer(root string) (writer string, newer bool, err error) {
	path, err := ReadPath(root)
	if err != nil {
		return "", false, err
	}
	f, _, err := regular.Open(path)
	if os.IsNotExist(err) || errors.Is(err, regular.ErrNotRegular) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Split(scanLF)
	sc.Buffer(make([]byte, min(64<<10, maxRecordBytes)), int(maxRecordBytes))
	if !sc.Scan() {
		return "", false, sc.Err()
	}
	got, w := readHeader(sc.Text())
	return w, got == formatNewer, nil
}

// LedgerHeader is what a ledger's first line says (ADR-157 Decision 4).
type LedgerHeader struct {
	// Exists is false when there is no ledger, or it is empty or not a
	// regular file.
	Exists bool
	// Older and Newer say the format is one this mrw no longer trusts or does
	// not know; neither is set for a current one.
	Older, Newer bool
	// Format is the format number as the line spells it, empty for an older
	// ledger; Writer is the mrw the line names, "unknown" when it names none.
	Format, Writer string
}

// Header reads the ledger's first line, for mrw seen to say which mrw wrote the
// ledger and whether this one uses it (ADR-157 Decision 4).
func Header(root string) (LedgerHeader, error) {
	path, err := ReadPath(root)
	if err != nil {
		return LedgerHeader{}, err
	}
	f, _, err := regular.Open(path)
	if os.IsNotExist(err) || errors.Is(err, regular.ErrNotRegular) {
		return LedgerHeader{}, nil
	}
	if err != nil {
		return LedgerHeader{}, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Split(scanLF)
	sc.Buffer(make([]byte, min(64<<10, maxRecordBytes)), int(maxRecordBytes))
	if !sc.Scan() {
		return LedgerHeader{}, sc.Err()
	}
	got, w := readHeader(sc.Text())
	h := LedgerHeader{Exists: true, Older: got == formatOlder, Newer: got == formatNewer, Writer: printable(w)}
	if h.Writer == "" {
		h.Writer = "unknown"
	}
	if !h.Older {
		h.Format, _, _ = strings.Cut(strings.TrimPrefix(sc.Text(), headerTag), " ")
	}
	return h, nil
}

// NewerNotice is what the CLI prints, instead of StaleNotice, when Newer reports
// true, and what a write refused for an unread line carries then (ADR-150).
func NewerNotice(writer string) string {
	return "mrw: the read ledger was written by a newer mrw (" + writer + "); this one is " + writerName() +
		" and leaves it untouched, so nothing it reads licenses a write. Use the newer mrw; " +
		"mrw version --check-latest names the latest."
}

// DamageNotice is what the CLI prints when the ledger holds lines this mrw
// ignored (ADR-144): the sentence, or "" when there is nothing to say. A stale
// ledger (IsStale tells that one), a missing, empty or non-regular one and a
// clean one say nothing. Load keeps handing back what it could parse; the next
// save rewrites the ledger without the bad lines, so the sentence is told once.
func DamageNotice(root string) (string, error) {
	path, err := ReadPath(root)
	if err != nil {
		return "", err
	}
	f, info, err := regular.Open(path)
	if os.IsNotExist(err) || errors.Is(err, regular.ErrNotRegular) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// Read whole and closed before it is parsed: a Windows writer's rename
	// retries for 100 ms (state.write) and an open handle without delete
	// sharing blocks it, so the scan must not hold the file for the parse.
	data, over, err := readBounded(f, info.Size(), maxScanBytes)
	_ = f.Close()
	if err != nil {
		return "", err
	}
	if over {
		return "", nil // past the bound: not scanned (ADR-144 T3)
	}
	// Match scanLF and Scanner's record bound. The LF takes one byte,
	// and an unterminated record needs the same space to detect EOF.
	first, body, _ := strings.Cut(data, "\n")
	if int64(len(first)) >= maxRecordBytes {
		return "", bufio.ErrTooLong
	}
	if f, _ := readHeader(first); f != formatCurrent {
		return "", nil
	}
	ignored := 0
	for body != "" {
		line, rest, _ := strings.Cut(body, "\n")
		if int64(len(line)) >= maxRecordBytes {
			return "mrw: the read ledger holds a line longer than mrw writes, so it has been discarded; " +
				"read the files you mean to edit again.", nil
		}
		if _, ok := parseRecord(line, nil); !ok {
			ignored++
		}
		body = rest
	}
	if ignored == 0 {
		return "", nil
	}
	return fmt.Sprintf("mrw: %d line(s) of the read ledger could not be understood and were ignored; "+
		"a file they described counts as unread, so read the files you mean to edit again.", ignored), nil
}

// maxScanBytes bounds what DamageNotice reads. It reads the ledger whole so it
// can close the file before parsing, and Load streams, so without a bound a
// hostile ledger could exhaust memory only here (ADR-144 T3).
var maxScanBytes int64 = 64 << 20

// readBounded reads at most limit+1 bytes to detect an oversized ledger.
// Size is only a hint. Parse slices of one string after closing the file.
func readBounded(r io.Reader, size, limit int64) (string, bool, error) {
	var b strings.Builder
	b.Grow(int(min(max(size, 0), limit) + 1))
	block := make([]byte, min(32<<10, max(4096, size), limit+1))
	n, err := io.CopyBuffer(&b, io.LimitReader(r, limit+1), block)
	return b.String(), n > limit, err
}

// scanLF splits the ledger on "\n" alone. bufio.ScanLines also drops a "\r"
// before it, which loaded the observation of a file named "x\r" under "x"
// (ADR-068). save ends every line with a bare "\n", so nothing else is a
// terminator; a ledger with CRLF endings was not written by mrw, and its
// header no longer matches, so it is discarded as stale — a refusal, never a
// wrong licence.
func scanLF(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// parseLine reads one ledger line. Two shapes are accepted: the current
// "<sha>  <spans>  <path>" and the pre-span "<sha>  <path>", which is read as a
// whole-file observation — a ledger written by an older mrw stays usable rather
// than reading as "never seen".
func parseLine(text string) (string, Observation, bool) {
	var o Observation
	path, ok := parseRecord(text, &o)
	return path, o, ok
}

// parseRecord checks the wire format even with a nil destination. A damage
// scan needs the same verdict as Load without expanding the span lists.
// A non-nil destination lends its previous span storage to the next record.
func parseRecord(text string, dst *Observation) (string, bool) {
	// Nothing is trimmed: the writer emits the path verbatim as the last field,
	// so trimming the line turned an observation of "x " into a licence for "x"
	// (ADR-068). Only the terminating "\n" has been removed.
	sha, rest, ok := strings.Cut(text, "  ")
	if !ok || sha == "" || rest == "" {
		return "", false
	}
	spans, path, ok := strings.Cut(rest, "  ")
	// A file mrw wrote is "w" and the lines shown since (ADR-118); checked
	// before the legacy shape, which "w…" would otherwise read as a path.
	if ok && path != "" && strings.HasPrefix(spans, "w") {
		// "w<shown>", or "w<shown>|<licensed>" for lines a plan may edit that no
		// read has shown (ADR-161): the licence is those lines, not the whole file.
		shownPart, licensedPart, partial := strings.Cut(spans[1:], "|")
		if spanShaped(shownPart) && (!partial || spanShaped(licensedPart)) {
			if dst != nil {
				spans := dst.Spans
				*dst = Observation{SHA: sha, Written: true, Shown: parseSpans(shownPart, dst.Shown)}
				if partial {
					dst.Spans = parseSpans(licensedPart, spans)
				}
			}
			return path, true
		}
	}
	// If the middle field is not span-shaped, this is the legacy two-field
	// line and `rest` is the whole path, spaces and all.
	if !ok || !spanShaped(spans) {
		path, spans = rest, "-" // legacy: whole file
	}
	if path == "" {
		return "", false
	}
	if dst != nil {
		*dst = Observation{SHA: sha, Spans: parseSpans(spans, dst.Spans)}
	}
	return path, true
}

// spanShaped reports whether s is the spans field rather than the first half of
// a path: "-" for whole, "" for nothing served, else digits, commas and dashes.
func spanShaped(s string) bool {
	if s == "-" || s == "" {
		return true
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != ',' && r != '-' {
			return false
		}
	}
	return true
}

// parseSpans reads "-" (whole file), "" (nothing served) or "1-5,20-30".
func parseSpans(s string, reuse [][2]int) [][2]int {
	switch s {
	case "-":
		return nil
	case "":
		return [][2]int{} // A count hashes the file but shows no lines.
	}
	// Each encoded run uses at least "1-1" and a separator. A long
	// malformed string of commas alone must not size the slice by its count.
	out := reuse[:0]
	if n := min(strings.Count(s, ",")+1, (len(s)+1)/4); out == nil || cap(out) < n {
		out = make([][2]int, 0, n)
	}
	for part := range strings.SplitSeq(s, ",") {
		lo, hi, ok := strings.Cut(part, "-")
		if !ok {
			hi = lo
		}
		a, errA := strconv.Atoi(lo)
		b, errB := strconv.Atoi(hi)
		if errA != nil || errB != nil {
			continue
		}
		out = append(out, [2]int{a, b})
	}
	return out
}

const maxSpanBytes = 42 // two signed 64-bit decimals, a comma and a dash

// A nil destination counts the exact on-disk bytes without making a copy.
func encodeSpans(dst *bytes.Buffer, o Observation) int64 {
	var n int64
	emit := func(p []byte) {
		n += int64(len(p))
		if dst != nil {
			dst.Write(p)
		}
	}
	runs := func(spans [][2]int) {
		var buf [maxSpanBytes]byte
		for i, s := range spans {
			p := buf[:0]
			if i != 0 {
				p = append(p, ',')
			}
			p = strconv.AppendInt(p, int64(s[0]), 10)
			p = append(p, '-')
			p = strconv.AppendInt(p, int64(s[1]), 10)
			emit(p)
		}
	}
	switch {
	case o.Written:
		emit([]byte("w"))
		runs(o.Shown)
		if o.Spans != nil {
			emit([]byte("|"))
			runs(o.Spans)
		}
	case o.Whole():
		emit([]byte("-"))
	default:
		runs(o.Spans)
	}
	return n
}

// beforeLock runs after Record decides there is work and before it takes the
// exclusive lock. Tests use it to start every goroutine at the lock, so an
// unlocked mutant load-merge-saves from the same empty snapshot. It sits
// OUTSIDE the lock: a barrier inside it deadlocks, because the others never
// enter afterLoad while the first still holds LOCK_EX.
var beforeLock func()

// Forget empties the checkout's ledger and returns how many files it held
// (ADR-175). It exists for a host that compacted its context: the model keeps
// a summary, not the lines it was served, and the ledger would still license a
// write to them. Read and written observations go alike; the header stays, so
// the format is unchanged (ADR-150). It clears what the ledger holds when it
// takes the lock, not a command already in flight (ADR-175 Decision 2).
func Forget(root string) (int, error) {
	n := 0
	err := withLock(root, func() error {
		top, _ := state.Checkout(root)
		l, newer, err := loadLedger(top, nil)
		if err != nil {
			return ledgerNotRead(err)
		}
		// Unlike a read, this call was asked to change the ledger.
		if newer != nil {
			return errors.New(strings.TrimPrefix(NewerNotice(*newer), "mrw: "))
		}
		n = len(l)
		return save(top, Ledger{})
	})
	return n, err
}

// Record removes the gone paths and then merges obs in a single ledger save.
// An unlink and a rename onto the same path must leave the new file recorded
// without inheriting the old entry's shown lines, even for identical bytes.
// Paths absent from both keep whatever was recorded for them.
//
// Within one path the observations ACCUMULATE while the file is unchanged: two
// reads of different ranges leave the caller having seen both. A different SHA
// replaces the record outright, because spans counted in one version of a file
// say nothing about another.
//
// ONE WRITER, EVEN ACROSS PROCESSES (ADR-038). The whole load-merge-save is
// held under an exclusive lock on seen.lock, so N concurrent CLI processes
// keep N entries. The format is unchanged.
func Record(root string, obs map[string]Observation, gone ...string) error {
	return Read{root: root}.record([]map[string]Observation{obs}, nil, gone)
}

// Record commits the observations of one answer in order, in one ledger save.
// An acknowledged read and a generated plan can both name the same path.
func (r Read) Record(sets ...map[string]Observation) error {
	return r.record(sets, nil, nil)
}

// RecordQuiet commits a quiet read with any acknowledgements. Since the
// caller only gets a licence, check it before publishing either set (#702).
func (r Read) RecordQuiet(ack, quiet map[string]Observation) error {
	return r.record([]map[string]Observation{ack, quiet}, quiet, nil)
}

func (r Read) record(sets []map[string]Observation, required map[string]Observation, gone []string) error {
	if len(gone) == 0 && !slices.ContainsFunc(sets, func(obs map[string]Observation) bool { return len(obs) != 0 }) {
		return nil
	}
	if beforeLock != nil {
		beforeLock()
	}
	return withLock(r.root, func() error { return r.merged(sets, required, gone) })
}

// RecordWithin is Record for a caller that must not wait: the ledger lock is
// tried for wait, and a *state.LockTimeoutError comes back with nothing recorded
// (ADR-191, a host's hook runs once per host read).
func (r Read) RecordWithin(obs map[string]Observation, wait time.Duration) error {
	root := r.root
	if len(obs) == 0 {
		return nil
	}
	top, _ := state.Checkout(root)
	release, err := state.HoldWithin(top, Name+".lock", wait)
	if err != nil {
		return err
	}
	defer release()
	return r.merged([]map[string]Observation{obs}, nil, nil)
}

// merged runs under the ledger lock. Publish even when a removed path was
// absent: a read already in flight must notice the change and recheck it.
func (r Read) merged(sets []map[string]Observation, required map[string]Observation, gone []string) error {
	root := r.root
	top, prefix := state.Checkout(root)
	var prior *repeatRead
	if canRefresh && r.before != nil && !r.uncertain && required == nil && len(sets) == 1 && len(gone) == 0 {
		prior = &repeatRead{path: r.path, prefix: prefix, want: sets[0]}
	}
	l, newer, err := loadLedger(top, prior)
	if err != nil {
		return ledgerNotRead(err)
	}
	if newer != nil {
		if len(licensedPaths(required)) != 0 {
			return newerUnrecorded(*newer)
		}
		return nil
	}
	if prior != nil && (prior.info == nil || prior.size != prior.info.Size()) {
		prior = nil
	}
	for _, path := range gone {
		delete(l, storedKey(prefix, path))
	}
	changed := r.changed()
	var hasher FileHasher
	identical := true
	for _, obs := range sets {
		for path, o := range obs {
			k := storedKey(prefix, path)
			if changed && l[k].SHA != o.SHA && !r.current(path, o.SHA, &hasher) {
				continue
			}
			old, held := l[k]
			nr := merge(old, o)
			// #721: a record that outgrew the bound is left out by save, and with
			// it every licence the file already held. Spans cannot be coalesced
			// (that would license the gaps), so the previous record of the same
			// version stays and the lines that did not fit are not licensed.
			if held && old.SHA == o.SHA && recordSize(k, nr) > maxRecordBytes {
				continue
			}
			if prior != nil && (o.Written || !held || !sameRecord(old, nr)) {
				identical = false
				if !held && prior.paths != nil {
					prior.paths = append(prior.paths, k)
				}
			}
			l[k] = nr
		}
	}
	if required != nil {
		if err := missingLicences(l, prefix, required, licensedPaths(required)); err != nil {
			return err
		}
	}
	if prior != nil {
		if identical && prior.refresh() {
			return nil
		}
		return saveBytes(top, encodeKeys(l, prior.paths, prior.kept))
	}
	return save(top, l)
}

func withLock(root string, fn func() error) error {
	top, _ := state.Checkout(root)
	release, err := state.Hold(top, Name+".lock")
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// LockWrites takes this checkout's write lock and returns the function that
// releases it; calling that function again does nothing (ADR-075). One mrw
// writer holds it from apply through the ledger update, so two writers never
// validate and commit at once. It is its own file: Record takes seen.lock
// while the write lock is held, and one process opening a lock a
// second time waits on itself. The order is always this lock, then seen.lock;
// a read takes only seen.lock.
//
// The wait is bounded (ADR-110): MRW_WRITE_LOCK_TIMEOUT seconds, 120 when unset.
// The lock covers validation and commit only — the check runs after it is
// released — so the default is a hang guard, not a budget.
func LockWrites(root string) (release func(), err error) {
	wait, err := writeLockWait()
	if err != nil {
		return nil, err
	}
	top, _ := state.Checkout(root)
	release, err = state.HoldWithin(top, Name+".write.lock", wait)
	var lt *state.LockTimeoutError
	if errors.As(err, &lt) {
		return nil, fmt.Errorf("this checkout's write lock: %w; nothing was applied — wait for that writer to finish, or end it; MRW_WRITE_LOCK_TIMEOUT sets the wait in seconds", err)
	}
	return release, err
}

// writeLockWait reads MRW_WRITE_LOCK_TIMEOUT: whole seconds, 0 for one try, 120
// when unset or blank. Anything else is refused rather than guessed at.
func writeLockWait() (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv("MRW_WRITE_LOCK_TIMEOUT"))
	if v == "" {
		return 120 * time.Second, nil
	}
	n, err := strconv.Atoi(v)
	// The Codex review of #307: seconds past what time.Duration holds wrapped
	// to a negative or tiny wait, so they are refused with the rest.
	if err != nil || n < 0 || int64(n) > math.MaxInt64/int64(time.Second) {
		return 0, fmt.Errorf("MRW_WRITE_LOCK_TIMEOUT=%q is not a whole number of seconds; nothing was applied", v)
	}
	return time.Duration(n) * time.Second, nil
}

// Snapshot loads the ledger under the ledger's own lock, for a writer to
// validate against before it takes the write lock (ADR-075). save empties the
// file and rewrites it, so a Load taken while another writer saves can find it
// half-written or empty — and a Load that finds no header discards the ledger —
// which refused a writer "has not been read" for a file it had read (review of
// #233). Load itself takes no lock: `mrw seen` reads through Snapshot too since
// ADR-079, and a reader that calls Load directly reads past it.
func Snapshot(root string) (Ledger, error) {
	var l Ledger
	err := withLock(root, func() error {
		var err error
		l, err = Load(root)
		if err != nil {
			return &UnreadableError{Err: err}
		}
		return nil
	})
	return l, err
}

// UnreadableError is Snapshot's refusal: the ledger could not be read. What that
// means is the caller's to say — a write wrote nothing, `mrw seen` has nothing to show.
type UnreadableError struct{ Err error }

func (e *UnreadableError) Error() string {
	return "the read ledger could not be read: " + e.Err.Error()
}

func (e *UnreadableError) Unwrap() error { return e.Err }

// merge combines a new observation with what was already recorded for the same
// path. Anything about a different version of the file is discarded.
func merge(old, new Observation) Observation {
	if old.SHA != new.SHA {
		return new
	}
	switch {
	case new.Written:
		if new.Spans != nil {
			// ADR-161: a plan's lines, licensed and not shown. Narrower than a
			// write's whole-file licence, so it never widens what is known.
			switch {
			case old.Written && old.Spans == nil, old.Whole() && !old.Written:
				return old
			case old.Written:
				return Observation{SHA: new.SHA, Written: true, Shown: old.Shown, Spans: mergeSpans(append(append([][2]int{}, old.Spans...), new.Spans...))}
			default:
				return Observation{SHA: new.SHA, Written: true, Shown: old.Spans, Spans: mergeSpans(append(append([][2]int{}, old.Spans...), new.Spans...))}
			}
		}
		// A write that produced the version already recorded keeps what the
		// caller was shown of it: the lines are the same lines.
		switch {
		case old.Written:
			return Observation{SHA: new.SHA, Written: true, Shown: old.Shown}
		case old.Whole():
			return old
		default:
			return Observation{SHA: new.SHA, Written: true, Shown: old.Spans}
		}
	case new.Whole():
		return new // read whole: shown everything
	case old.Written:
		// A partial read of a file mrw wrote: still wholly licensed, and the
		// lines it served are now shown (ADR-118).
		o := Observation{SHA: new.SHA, Written: true, Shown: mergeSpans(append(append([][2]int{}, old.Shown...), new.Spans...))}
		if old.Spans != nil { // ADR-161: a partial licence stays partial, plus what was read
			o.Spans = mergeSpans(append(append([][2]int{}, old.Spans...), new.Spans...))
		}
		return o
	case old.Whole():
		return old
	}
	return Observation{SHA: new.SHA, Spans: mergeSpans(append(append([][2]int{}, old.Spans...), new.Spans...))}
}

// unionVersion combines what was licensed and what was shown under different
// names of one file. Only observations of sha can contribute either kind of
// evidence. A whole-file read shows everything; a whole-file write does not.
func unionVersion(records []Observation, sha string) (Observation, bool) {
	var matched []Observation
	for _, r := range records {
		if r.SHA == sha {
			if r.Whole() && !r.Written {
				return r, true
			}
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		return Observation{}, false
	}
	if len(matched) == 1 {
		return matched[0], true
	}
	var licensed, shown [][2]int
	var written, whole bool
	for _, r := range matched {
		whole = whole || r.Whole()
		written = written || r.Written
		licensed = append(licensed, r.Spans...)
		if r.Written {
			shown = append(shown, r.Shown...)
		} else {
			shown = append(shown, r.Spans...)
		}
	}
	combined := Observation{SHA: sha, Written: written}
	if !whole {
		combined.Spans = mergeSpans(licensed)
	}
	if written {
		combined.Shown = mergeSpans(shown)
	}
	return combined, true
}

// mergeSpans sorts and coalesces overlapping or touching spans, so a ledger
// entry cannot grow without bound as a file is read range by range.
func mergeSpans(in [][2]int) [][2]int {
	if len(in) == 0 {
		return [][2]int{}
	}
	sort.Slice(in, func(i, j int) bool { return in[i][0] < in[j][0] })
	out := in[:1]
	for _, s := range in[1:] {
		last := &out[len(out)-1]
		if s[0] <= last[1] || s[0] == last[1]+1 {
			if s[1] > last[1] {
				last[1] = s[1]
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// afterSave lets tests count publications. An unlocked reader can see
// an intermediate save even if the writer never releases its lock.
var afterSave func()

// save writes the whole ledger, sorted so the file diffs cleanly and two runs
// produce the same bytes.
func save(root string, l Ledger) error {
	return saveBytes(root, encodeLedger(l))
}

func saveBytes(root string, data []byte) error {
	path, err := writePath(root)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := state.WriteSynced(path, data, 0o600); err != nil {
		return ledgerNotUpdated(err)
	}
	if afterSave != nil {
		afterSave()
	}
	return nil
}

// encodeLedger produces the sorted on-disk bytes for one save.
func encodeLedger(l Ledger) []byte {
	return encodeKeys(l, nil, nil)
}

func encodeKeys(l Ledger, keys []string, kept []keptBlock) []byte {
	paths := keys[:0]
	if keys == nil {
		paths = make([]string, 0, len(l))
	}
	var size int64
	add := func(p string, o Observation) {
		// A key holding a line feed would be read back as two records (ADR-161).
		if !Recordable(p) {
			return
		}
		base := recordBaseSize(p, o)
		spans := int64(len(o.Spans))
		if o.Written {
			spans += int64(len(o.Shown))
		}
		// ADR-108. Reject a long line before it can grow and copy the ledger.
		// Count exactly only between the shortest encoding (",1-2" per
		// range, less the first comma) and the longest plus the "w|" markers.
		estimate := base + 1 + 4*spans
		if base+2+maxSpanBytes*spans > maxRecordBytes {
			if base+4*spans-1 > maxRecordBytes {
				return
			}
			estimate = recordSize(p, o)
			if estimate > maxRecordBytes {
				return
			}
		}
		size += estimate
		paths = append(paths, p)
	}
	if keys == nil {
		for p, o := range l {
			add(p, o)
		}
	} else {
		for _, p := range keys {
			add(p, l[p])
		}
	}
	for _, block := range kept {
		size += int64(len(block.text)) + 1
	}
	sort.Strings(paths)

	var b bytes.Buffer
	b.WriteString(ledgerHeader())
	b.WriteByte('\n')
	// Bound the initial reservation even for a large ledger.
	b.Grow(int(min(size, maxRecordBytes)))
	// Merge the untouched, sorted rows with the freshly encoded keys.
	for len(kept) > 0 || len(paths) > 0 {
		if len(paths) == 0 || len(kept) > 0 && kept[0].last < paths[0] {
			b.WriteString(kept[0].text)
			kept = kept[1:]
		} else {
			encodeRecord(&b, paths[0], l[paths[0]])
			paths = paths[1:]
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func ledgerHeader() string {
	return fmt.Sprintf("%s%d %s", headerTag, formatVersion, writerName())
}

func encodeRecord(b *bytes.Buffer, path string, o Observation) {
	b.WriteString(o.SHA)
	b.WriteString("  ")
	encodeSpans(b, o)
	b.WriteString("  ")
	b.WriteString(path)
}

// Recordable says whether the ledger can hold a record under key k: a key holding
// a line feed would read back as two records, so save leaves it out. A trailing
// carriage return is part of a key the ledger keeps (ADR-068).
func Recordable(k string) bool { return !strings.Contains(k, "\n") }

// recordBaseSize counts the SHA, key, both pairs of spaces and final LF.
func recordBaseSize(k string, o Observation) int64 {
	return int64(len(o.SHA)) + int64(len(k)) + 5
}

// recordSize is the length of the ledger line for o under key k.
func recordSize(k string, o Observation) int64 {
	return recordBaseSize(k, o) + encodeSpans(nil, o)
}

// recordWith is the record the ledger would hold after recording o: o merged
// into the held record of the same version, or o alone.
func recordWith(r Observation, held bool, o Observation) Observation {
	if held && r.SHA == o.SHA {
		return merge(r, o)
	}
	return o
}

// covers says whether the held record r licenses every line o does.
func covers(r, o Observation) bool {
	if o.Whole() {
		return r.Whole()
	}
	if r.Whole() {
		return true
	}
	// Ledger runs are usually already ordered. Normalize only the exceptions
	// and sweep once, without restarting at the first run for every line (#740).
	rs := orderedRuns(r.Spans)
	i := 0
	for _, s := range orderedRuns(o.Spans) {
		for i < len(rs) && rs[i][1] < s[0] {
			i++
		}
		if i == len(rs) || rs[i][0] > s[0] || rs[i][1] < s[1] {
			return false
		}
	}
	return true
}

// OmittedError is what Unrecorded returns: records the ledger cannot hold and
// save therefore left out (#702). Each omitted path is named with its reason,
// so a read that exists to license lines can refuse instead of reporting a
// licence the ledger does not have.
type OmittedError struct {
	// Paths holds each omitted path, quoted, with its reason.
	Paths []string
	// LineFeed, Size and Changed say which reasons Paths holds, for the advice.
	// WholeSize is a Size omission of a whole-file read, which no narrower range
	// can answer: the record is already the smallest the key allows. MergeSize is a
	// whole-file licence whose record, kept beside the lines already shown of the
	// same version, is over the bound though the whole-file record alone would fit.
	// Single is a Size omission of a request for one line, which no smaller range
	// can answer either.
	LineFeed, Size, Changed, WholeSize, MergeSize, Single bool
}

// Error names what the ledger could not hold and what can be done about it.
func (e *OmittedError) Error() string {
	msg := "the read ledger cannot hold a record for " + strings.Join(e.Paths, ", ") + ", so nothing was recorded for it"
	if e.LineFeed {
		msg += "; a name holding a line feed cannot be recorded, so editing it needs --force or a rename"
	}
	if e.Size && !e.Single {
		msg += "; a record that large cannot be recorded, so read a smaller range"
	}
	if e.Single {
		msg += "; the range asked for is one line, so no narrower range exists: read the whole file (mrw read PATH) to replace the record, or run mrw seen --forget"
	}
	if e.WholeSize {
		msg += "; a whole-file record is the smallest a path can have and this one is still over the bound, so the path itself is too long to record: rename it or its directory shorter"
	}
	if e.MergeSize {
		msg += "; the path fits, but its record would also have to keep the lines already shown of this version and that is over the bound: read the whole file again (mrw read PATH) to replace the record"
	}
	if e.Changed {
		msg += "; another command changed its record meanwhile, so read it again"
	}
	return msg
}

func licensedPaths(obs map[string]Observation) []string {
	paths := make([]string, 0, len(obs))
	for p, o := range obs {
		if o.Whole() || len(o.Spans) > 0 {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return paths
}

// Unrecorded checks, after a Record of obs, that the ledger holds every path
// obs licensed at least one line of, at the SHA obs gave, and returns an
// *OmittedError naming those it does not. save leaves out a record it cannot
// write (a line feed in the key, a record over the bound) and Record still
// returns nil, which is main's contract for every caller; only a read that
// exists to license lines, which serves nothing the caller could act on
// instead, asks (#702). A path with no licensed line is not asked about. A
// ledger a newer mrw wrote is left as it is, and so is not judged.
func Unrecorded(root string, obs map[string]Observation) error {
	paths := licensedPaths(obs)
	// Nothing licensed, nothing to ask about, not even a ledger that cannot be
	// read: the read's own exit stands (Codex on #718).
	if len(paths) == 0 {
		return nil
	}
	top, prefix := state.Checkout(root)
	l, newer, err := loadLedger(top, nil)
	if err != nil {
		return ledgerNotRead(err)
	}
	if newer != nil {
		return newerUnrecorded(*newer)
	}
	return missingLicences(l, prefix, obs, paths)
}

func newerUnrecorded(writer string) error {
	return fmt.Errorf("the read ledger was written by a newer mrw (%s) and is left as it is, so nothing this read licensed was recorded", writer)
}

// Test the same limits as save, even when l is a prospective ledger.
func missingLicences(l Ledger, prefix string, obs map[string]Observation, paths []string) error {
	var om OmittedError
	for _, p := range paths {
		o := obs[p]
		k := storedKey(prefix, p)
		r, held := l[k]
		if held && r.SHA == o.SHA && Recordable(k) && recordSize(k, r) <= maxRecordBytes && covers(r, o) {
			continue
		}
		switch {
		case !Recordable(k):
			om.Paths = append(om.Paths, fmt.Sprintf("%q (its name holds a line feed)", k))
			om.LineFeed = true
		case recordSize(k, recordWith(r, held, o)) > maxRecordBytes:
			om.Paths = append(om.Paths, fmt.Sprintf("%q (its record is over %d bytes)", k, maxRecordBytes))
			switch {
			case !o.Whole():
				om.Size = true
				om.Single = len(o.Spans) == 1 && o.Spans[0][0] == o.Spans[0][1]
			case recordSize(k, o) > maxRecordBytes:
				om.WholeSize = true // even the whole-file record alone is over the bound
			default:
				om.MergeSize = true
			}
		default:
			// Neither reason holds: another command recorded the file again
			// between this read's record and the check (Codex on #718).
			om.Paths = append(om.Paths, fmt.Sprintf("%q (the ledger now holds another version of it)", k))
			om.Changed = true
		}
	}
	if len(om.Paths) > 0 {
		return &om
	}
	return nil
}

// ledgerNotUpdated is what a call says when the ledger could not be read or
// replaced after the call had already acted. What it did (lines a read served,
// a plan applied) stands; only the licence is missing. A bare "rename … Access
// is denied" after a full serve read as a failed read to four Windows sessions
// (v1.59.0), and an "open … used by another process" said nothing about what
// stood (the v1.60.0 retest).
func ledgerNotUpdated(err error) error {
	return fmt.Errorf("the read ledger could not be updated; whatever this call already did (lines served, changes applied) stands, but is not recorded there, so read the files again before editing them: %w", err)
}

// ledgerNotRead is ledgerNotUpdated for a ledger that could not be read when the
// call came to record into it (a holder, or a directory where the file is): the
// failure is the read, and the call's own effect stands all the same.
func ledgerNotRead(err error) error {
	return fmt.Errorf("the read ledger could not be read to record this call; whatever this call already did (lines served, changes applied) stands, but is not recorded there, so read the files again before editing them: %w", err)
}

// maxRecordBytes bounds one ledger line, on save and on load alike (ADR-108);
// a variable so a test can set a small one.
var maxRecordBytes int64 = 16 << 20

// SHA is the ledger's hash of a byte slice, and the one every other package
// must use — two hashes of the same bytes disagreeing would make every write
// look stale.
func SHA(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ReadPath is where this root's ledger is READ from: the state directory,
// falling back to a legacy in-tree file when the state directory holds none, so
// a caller who has not run a migrating command still sees data they already
// have. Writes never use this — see writePath.
func ReadPath(root string) (string, error) {
	root, _ = state.Checkout(root)
	p, err := state.Path(root, Name)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if legacy := state.LegacyPath(root, Name); fileExists(legacy) {
		return legacy, nil
	}
	return p, nil
}

// writePath is where the ledger is WRITTEN: always the state directory, never
// the legacy in-tree file. Reading a file a caller already has is compatibility;
// writing it again would be re-creating the bug ADR-004 fixes.
func writePath(root string) (string, error) {
	return state.Path(root, Name)
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
