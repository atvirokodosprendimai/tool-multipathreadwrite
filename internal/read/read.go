// Package read serves line ranges from many files in one pass.
//
// The economics it exists for: a 400-line file read whole costs roughly 6k
// tokens, while the 30 lines that answer the question cost about 400. Reading
// ranges is only half of it though — the other half is that N independent
// questions should cost ONE round trip, which is why a request is a list of
// specs rather than a single path.
//
// The output deliberately echoes the mrw plan format: a range printed as
// "@@ 3-6" is the address you write back in a plan, so a read and the edit it
// informs share one vocabulary.
package read

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/addr"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/iter"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/lines"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/regular"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/rooted"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

// maxFileBytes is the largest file read serves or a --grep walk searches
// (ADR-104). Both read a file whole to answer any range of it, so a larger one
// is refused by its size rather than held in memory. A variable so a test can
// lower it.
var maxFileBytes = seen.MaxReadBytes

// overFileCap is the refusal of a file of size bytes, over maxFileBytes.
func overFileCap(size int64) string {
	return fmt.Sprintf("%d bytes, over the %d-byte limit mrw reads a file whole to (ADR-104): read a smaller file, or split this one", size, maxFileBytes)
}

// errOverFileCap is readCapped's refusal. Exact says the size came from a stat;
// otherwise the file grew past the limit while it was read, and size is where
// the read stopped.
type errOverFileCap struct {
	size  int64
	exact bool
}

func (e errOverFileCap) Error() string {
	if e.exact {
		return overFileCap(e.size)
	}
	return fmt.Sprintf("more than %d bytes by the time it was read, over the limit mrw reads a file whole to (ADR-104): read a smaller file, or split this one", maxFileBytes)
}

// errIsDirectory is readCapped's refusal of a path whose OPEN DESCRIPTOR is a
// directory. Its text is the same on every OS: reading a directory handle fails
// on Windows with ERROR_INVALID_FUNCTION, "Incorrect function.", which names
// nothing a reader can act on. A directory that cannot be opened at all keeps
// the open's own error, permission denied included.
var errIsDirectory = errors.New("is a directory")

// afterResolveFn runs between the boundary decision and the open of a named
// path. It is a seam for a test to swap a directory for a link there (#727).
var afterResolveFn = func() {}

// afterProbeResolveFn is afterResolveFn for the ast-grep CR-only probe.
var afterProbeResolveFn = func() {}

// readCappedIn reads full, a file under root that rooted.Resolve returned for a
// path, whole, up to maxFileBytes. It opens through a root held open
// (rooted.OpenRead, regular.OpenIn), so a directory swapped for a link after
// that decision cannot lead outside the root (#727, ADR-007), and a file
// swapped for a FIFO is refused rather than blocking the read (ADR-109). It
// refuses by the file's size first, and then reads through a limit of one byte
// more, because a size taken before the read is outrun by a file that grows (the
// review of #295). A directory is refused with errIsDirectory, judged by the
// descriptor rather than the caller's earlier stat, so a path swapped in between
// is judged as it is.
func readCappedIn(root, full string) ([]byte, error) {
	return readCappedInto(nil, root, full, nil)
}

func readCappedInto(batch *rooted.ReadBatch, root, full string, scratch []byte) ([]byte, error) {
	f, fi, err := batch.Open(root, full)
	if err != nil {
		return nil, err
	}
	return readCappedFile(f, fi, scratch)
}

// readCappedWith is readCappedIn through a root already held open: a walk holds
// one for its length rather than one per file.
func readCappedWith(rd *rooted.Reader, full string) ([]byte, error) {
	f, fi, err := rd.Open(full)
	if err != nil {
		return nil, err
	}
	return readCappedFile(f, fi, nil)
}

// readCappedFile reads the open file f whole, up to maxFileBytes, and closes it.
func readCappedFile(f *os.File, fi fs.FileInfo, scratch []byte) ([]byte, error) {
	defer func() { _ = f.Close() }()
	if fi.IsDir() {
		return nil, errIsDirectory
	}
	if fi.Mode().IsRegular() && fi.Size() > maxFileBytes {
		return nil, errOverFileCap{size: fi.Size(), exact: true}
	}
	b, err := readSized(f, fi.Size(), maxFileBytes, scratch)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxFileBytes {
		return nil, errOverFileCap{size: int64(len(b))}
	}
	return b, nil
}

// readSized uses the descriptor size only as a hint. Keep the extra byte
// that detects growth beyond the limit. The final EOF probe needs MinRead
// bytes free or bytes.Buffer doubles a full buffer before it knows it is done.
func readSized(f io.Reader, size, limit int64, scratch []byte) ([]byte, error) {
	r := io.LimitReader(f, limit+1)
	if size < bytes.MinRead || size > bigFile {
		return io.ReadAll(r)
	}
	if need := int(size) + bytes.MinRead; cap(scratch) < need {
		scratch = make([]byte, 0, need)
	}
	b := bytes.NewBuffer(scratch[:0])
	_, err := b.ReadFrom(r)
	return b.Bytes(), err
}

// A caller that has finished with the bytes can keep its largest
// buffer within the small-file budget, even after a shorter read.
func reuseBuffer(scratch, b []byte) []byte {
	if cap(b) > cap(scratch) && cap(b) <= bigFile+bytes.MinRead {
		return b[:0]
	}
	return scratch
}

// Sentinels for an address end that is not a plain line number. They are
// distinct because they resolve differently: an omitted end is unbounded in
// whichever direction it appears, while `$` is one specific line — the last.
// Sharing 0 for both is what made `f.txt:$` serve the whole file.
const (
	unbounded = 0
	lastLine  = -1
)

// Spec is one request: a path plus the ranges wanted from it. No ranges means
// the whole file.
type Spec struct {
	Path   string
	Ranges []Range
	Raw    string
	// Data, when not nil, is what the read serves for Path instead of a file:
	// standard input, read once by the caller (ADR-161). Nothing resolves it on
	// disk, and the caller records no observation of it.
	Data []byte
	page *PageSource
}

// PageSource keeps the already opened, split and hashed file for fitting
// one answer. A continuation starts a new read and sees the file anew.
type PageSource struct {
	path, sha string
	data      []byte
	lines     []string
}

// Len is the number of lines in the captured version, zero for an empty or unavailable file.
func (p *PageSource) Len() int { return len(p.lines) }

// Range renders a page of this version through Run, with the original
// digest, path and line endings, even if the file changed during delivery.
func (p *PageSource) Range(start, end int) Spec {
	return Spec{Path: p.path, Data: p.data, page: p, Ranges: []Range{{Start: start, End: end}}}
}

// Range is one span of a file. Exactly one of the numeric or regexp form is
// populated: Re is nil for a numeric range.
type Range struct {
	Start int // 1-based inclusive; 0 means "from the first line"
	End   int // 1-based inclusive; 0 means "to the last line"
	Re    *regexp.Regexp
	ReEnd *regexp.Regexp // nil for a single-pattern match
	Text  string         // the range as written, for diagnostics
	// RelEnd is the `A,+N` form (ADR-026): the range ends N lines after its
	// start. 0 means absent, which is unambiguous because `,+0` is refused —
	// no caller can mean it.
	RelEnd int
	// JSON is a JSON path address (ADR-155): the steps from the document's
	// root to one value, whose lines the range serves. Nil for every other form.
	JSON []jsonStep
}

// Options control how much of the answer is rendered. They exist so a caller
// can ask the cheapest question that still decides what to do next.
type Options struct {
	// HeaderSHAs collects the full digest behind each ordinary file header, in
	// order. MCP must distinguish replacements even if the eight printed digits tie.
	HeaderSHAs *[]string
	// Numbers prefixes each line with its number. On by default because a line
	// number read here is the address written back in a plan.
	Numbers bool
	// Stat prints only the per-file header: lines, bytes and SHA-256 prefix.
	// This is "ask for the fact, not the artifact" — it answers "did this file
	// change" and "how long is it" without paying for the content.
	Stat bool
	// Context adds N lines either side of a single-pattern match.
	Context int
	// MaxLines caps the lines emitted per SPEC — the budget resets for each one,
	// so two specs naming one file get two budgets — and NIL is how a caller says
	// "no cap" (ADR-033). A pointer, not a sentinel: zero used to mean unlimited
	// because both guards asked `> 0`, so there was no way to say "serve me the
	// header and nothing else" and — worse — nothing was reported withheld,
	// though the README promises whatever is withheld always is. This
	// repository decided the same question the other way for `body=0`
	// (ADR-027) and `lines=0`.
	//
	// ⚠ A numeric sentinel would invert the danger: the struct's zero value
	// would mean "serve nothing", and the three call sites that omit this field
	// would silently stop serving. Nil is what omission already meant.
	//
	// A cap that fires is always
	// reported: a silent truncation reads as "that was the whole file".
	MaxLines *int
	// MaxCols cuts a line longer than this many characters to a window of that
	// width round the first match of the spec's pattern (the start when the range
	// has none), and records the line as NOT read: what was cut was not shown
	// (ADR-137). Zero is no cut, so an Options that omits it serves whole lines.
	MaxCols int
	// Count answers a --grep with how many lines match in each file instead of
	// the lines (ADR-153): each file's header carries its count, a total line
	// ends the answer, and the file is recorded as Stat records it — hashed,
	// none of it shown — so a count licenses no line.
	Count bool
	// Counts, when Count is set and this is not nil, receives each counted
	// file's count, keyed as the MCP receipt keys `observed`: cleaned and
	// spelled with "/".
	Counts map[string]int
	// Stop, when set, is asked before each spec; true ends the read there. A
	// caller that has already decided to refuse the answer stops paying for the
	// rest of it (ADR-078). Nil reads every spec.
	Stop func() bool
	// Page captures one open-ended file for pagination. With Page, Stop
	// can also discard the rest of the rendering once the answer overflows.
	Page *PageSource
	// Sub, when set, makes the read print a plan instead of lines (ADR-161):
	// w then carries only what could not be served, and Sub the plan. Only the
	// lines planned are recorded as read.
	Sub *Sub
	// Quiet records what the same read without it records and prints no line
	// of it (ADR-161): each file's header, problems, and at the end
	// `-- licensed N line(s) in M file(s)`. For lines the caller already knows,
	// without a scratch file and without the null device, which licenses nothing.
	Quiet bool
	// NextLine serves the line after each range that ends before the file does
	// (ADR-161 Decision 10). The CLI read and mrw_read set it. A page of mrw_read
	// does not: its continuation serves the line a page ends on, and a page must
	// not repeat a line.
	NextLine bool
	// Withheld receives, when w is a *Budget (ADR-165), one line per range or
	// file the budget kept from the caller, and every report line — a refusal,
	// a --max-lines notice, a missed pattern, the quiet count — the budget
	// dropped, so nothing is unsaid because it did not fit. It is not charged:
	// a budget that silenced its own report would be ADR-032's elided receipt
	// on the CLI.
	Withheld io.Writer
	// IfChanged answers a spec in one line instead of its text when the file it
	// names still has the sha the caller holds (ADR-169): keyed by the spec's
	// path as written, cleaned, valued by a hex prefix of the file's sha256 in
	// any case. A spec of a file that changed, or that no key names, is served
	// as ever. An unchanged spec records nothing in the ledger.
	IfChanged map[string]string
	// Unchanged, when not nil, receives each spec answered unchanged that
	// reached the caller: one the character budget dropped is withheld and not
	// listed (ADR-169).
	Unchanged *[]Unchanged
	// Project, when not nil, answers each file with the value at each
	// expression, one `EXPR = VALUE` line, instead of its lines (ADR-178). It
	// records nothing, so it licenses no line.
	Project []Projection
	// MaxMatches, when not nil, ends the matches a --grep or --ast-grep read
	// shows after that many matching lines across all its files, counts the
	// rest and says so with the read incomplete (ADR-179). Nil is no budget.
	MaxMatches *int
	// WholeLong, when not nil, receives how many lines over LongLineCols this
	// read printed whole and the longest, for the caller's one hint (ADR-179).
	// A --quiet read prints no line, and a line --max-cols cut was not whole.
	WholeLong *LongLines
	// Unshown, when not nil, receives the matching lines MaxMatches left
	// unshown, so a caller can name the budget in the kind line of its exit.
	Unshown *int
	// Capped, when not nil, receives how many of the problems were the
	// caller's own caps: a span --max-lines withheld whole or cut, and the one
	// problem --max-matches adds (ADR-173).
	Capped *int
	// Fold prints a run of two or more non-blank lines that are identical, or
	// identical once each run of digits is one placeholder, as its first line and
	// `-- ×N: lines A-B like A`; the folded lines are not shown and so not
	// recorded as read (ADR-179).
	Fold bool
	// Outline prints a file's structure instead of its lines (ADR-179): its
	// top-level declarations (.go) or headings (.md), each with the lines it
	// spans. The file is hashed and none of it recorded as read. A file it
	// cannot outline is appended to Unoutlined and counted a problem.
	Outline    bool
	Unoutlined *[]string
	// IfServed answers a spec by reference, `-- same as served: lines A-B at sha
	// X`, instead of its text when the file still has the sha the caller holds
	// (keyed like IfChanged) and Served, the index of the checkout's read ledger,
	// reports every line of the spec shown in that version (ADR-179 Decision d).
	// It records nothing. SameAsServed receives each reference that reached the caller.
	IfServed     map[string]string
	Served       *seen.AliasIndex
	SameAsServed *[]SameAsServed
	// NoComments serves a run of two or more whole-line comment lines of a .go
	// file as `-- … N comment line(s), A-B` and does not record them as read
	// (ADR-179). A file it cannot do that for (not .go, or standard input) is
	// served whole and appended to WholeNames.
	NoComments bool
	WholeNames *[]string
	// NoReplaceNote leaves out the `-- note: a multi-line replace of A-B needs a
	// served line after B` that a read with NextLine off prints once (ADR-202).
	// The note is about licensing a write; the inverted read of standard input
	// serves a stream, which is never written, so it would say something false.
	// The zero value prints the note as before.
	NoReplaceNote bool
}

// Unchanged is one spec a guard (Options.IfChanged) answered without its text:
// the file's path, the sha prefix as the caller gave it, and the lines and
// bytes the spec would have served (ADR-169).
type Unchanged struct {
	Path  string `json:"path"`
	SHA   string `json:"sha"`
	Lines int    `json:"lines"`
	Bytes int    `json:"bytes"`
}

// SameAsServed is one spec Options.IfServed answered by reference: the file, the
// 8 hex digits of its sha and the spans (lines, inclusive) the ledger holds shown
// (ADR-179).
type SameAsServed struct {
	Path  string   `json:"path"`
	SHA   string   `json:"sha"`
	Spans [][2]int `json:"spans"`
}

// allShown reports whether the current version of each span was shown under
// this path or an alias. Written and quiet-read licences alone do not count.
func allShown(evidence *seen.FileEvidence, spans []span) bool {
	for _, s := range spans {
		if !evidence.Shows(s.start, s.end) {
			return false
		}
	}
	return true
}

// LongLineCols is the width past which a line served whole earns a hint
// (ADR-179), and LongLines what a read counted of them.
const LongLineCols = 400

// LongLines is the count of lines over LongLineCols a read printed whole and the
// length of the longest.
type LongLines struct{ Count, Longest int }

// Budget is a writer with a character budget (ADR-165): a write that fits
// passes to W and is charged; the first that does not is dropped, and every
// later one with it, so W receives a prefix of what was meant, cut at a write.
// Every write Run makes ends a line, so that prefix is cut at a line. A caller
// passes Run a *Budget as w to bound the answer; Run then licenses only what
// reached W, and names on Options.Withheld what did not, without opening a
// file it never reached. A caller that writes its own lines on the same stream
// writes them through the same Budget, and through Reporting where they report.
type Budget struct {
	W    io.Writer
	Left int
	over bool
}

// NewBudget is w with a budget of n characters.
func NewBudget(w io.Writer, n int) *Budget { return &Budget{W: w, Left: n} }

// Write charges p in runes, or drops it once the budget cannot hold it.
func (b *Budget) Write(p []byte) (int, error) {
	if b.over {
		return len(p), nil
	}
	if n := utf8.RuneCount(p); n <= b.Left {
		b.Left -= n
		return b.W.Write(p)
	}
	b.over = true
	return len(p), nil
}

// Over says whether a write has been dropped. A nil Budget never is.
func (b *Budget) Over() bool { return b != nil && b.over }

// holds says whether s fits in what is left of the budget. When it does not, the
// budget is spent as a dropped write spends it, so what follows is dropped with
// it: a caller that must deliver several lines together or none asks first
// (ADR-214 Decision 8).
func (b *Budget) holds(s string) bool {
	if b == nil {
		return true
	}
	if b.over {
		return false
	}
	if utf8.RuneCountInString(s) <= b.Left {
		return true
	}
	b.over = true
	return false
}

// markNote is ADR-214 Decision 8's line, printed once per file after its header
// when the answer prints line 1 of a file that begins with the UTF-8 byte order
// mark. It is report text: it earns no line count, showing or checkpoint.
const (
	markNote = "-- note: a UTF-8 byte order mark begins this file and is part of line 1: ^one does not match it (^.one and ^\\x{FEFF}one do), and every edit keeps it at byte zero\n"
	utf8Mark = "\xef\xbb\xbf"
)

// exhausted says whether nothing more can be written: a write was dropped, or
// none is left. A file met then is named without being opened, and the budget
// counts as reached, since what it names was kept from the caller.
func (b *Budget) exhausted() bool {
	if b == nil {
		return false
	}
	if b.Left <= 0 {
		b.over = true
	}
	return b.over
}

// Reporting is w for a line that reports — a refusal, a withheld notice, a
// count: when w is a *Budget that drops the line, the line goes to to as well,
// so the report survives the budget. Any other w is returned as it is.
func Reporting(w, to io.Writer) io.Writer {
	if b, ok := w.(*Budget); ok {
		return &spill{b: b, to: to}
	}
	return w
}

type spill struct {
	b  *Budget
	to io.Writer
}

func (s *spill) Write(p []byte) (int, error) {
	if n, err := s.b.Write(p); err != nil {
		return n, err
	}
	if s.b.over {
		return s.to.Write(p)
	}
	return len(p), nil
}

// msysHint recognises MSYS2 argument conversion, which rewrites a spec BEFORE
// mrw is started. In Git Bash `f.go:/^func main/` arrives as
// `f.go;C:\...\Git\^func main\`: MSYS reads `a:b` as a POSIX path LIST and
// converts it, and `/^func main/` looks root-relative so it is expanded against
// the Git installation prefix.
//
// Quoting does not prevent it — the conversion happens in the process-spawn
// layer, after the shell has finished — so the README's own quoted example
// fails verbatim on the shell the docs recommend for Windows, and the parse
// error names a line number the caller never typed (issue #45).
//
// The signature is the PAIR: a ';' where the caller wrote ':', and a Windows
// path. Neither alone is enough — a ';' can sit inside a regex and a drive
// letter is legitimate. A regex containing both could still trip it, and that
// is acceptable: the hint is only ever appended to an error that was already
// going to be returned, so the worst case is one extra sentence on a spec that
// failed anyway.
func msysHint(s string) string {
	if !strings.Contains(s, ";") || !strings.Contains(s, `\`) {
		return ""
	}
	return " — this looks like MSYS2 argument conversion (Git Bash): your ':' became ';' " +
		"and a /pattern/ was expanded against the Git install prefix. Quoting does not stop it. " +
		"Put the setting on this one command — MSYS_NO_PATHCONV=1 mrw … or MSYS2_ARG_CONV_EXCL='*' mrw … — " +
		"not in an export, which reaches every later command; or use PowerShell or WSL"
}

// readElsewhere is the advice for a file the root does not hold: ": " and the
// command that reads it, the directory it is in as the root and its name, with
// the ranges the caller wrote after path in raw, behind -- so a file called
// --help or " x" is still a file (ADR-069). The refusal that names the flag
// alone sent a caller to sed. It is "" when no --root serves the file: it is not
// a regular file, or it is mrw's own state, which no root lifts (ADR-157).
func readElsewhere(file, raw, path string) string {
	if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() || rooted.InState(file) {
		return ""
	}
	ranges := ""
	if strings.HasPrefix(raw, path) {
		ranges = raw[len(path):]
	}
	win := runtime.GOOS == "windows"
	// ./ keeps the name a file: never a flag (-), standard input (- or -:), a working-set pointer
	// (@) or a Windows drive (a:). A spec that does not parse back to this file (a colon in a name
	// given no range) cannot name it, so no command is printed (Codex re-checks of 59d1cc14, 3da5a009).
	name := "./" + filepath.Base(file)
	if sp, err := ParseSpec(name + ranges); err != nil || sp.Path != name {
		return ""
	}
	return ": mrw --root " + quoteWord(filepath.Dir(file), win) + " read -- " + quoteWord(name+ranges, win)
}

// quoteWord quotes s for the shell a caller pastes it into, only when s holds a
// character that shell would take for syntax: a space, a quote, a backslash
// (Git Bash strips it from a bare path), a pattern's bars. POSIX shells spell a
// single quote inside single quotes by closing, escaping and reopening them;
// PowerShell, which a Windows caller runs, doubles it.
func quoteWord(s string, windows bool) string {
	safe := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:,+=@%", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	if windows {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// withheldName is how the withheld report names a spec: the spec as the caller
// wrote it when it carries ranges, so two withheld ranges of one file are two
// different lines, else the path. Either is one line, whatever bytes it holds.
func withheldName(sp Spec) string {
	if len(sp.Ranges) > 0 && sp.Raw != "" {
		return OneLine(sp.Raw)
	}
	return ShownPath(sp.Path)
}

// ParseSpec reads "path", "path:3-6", "path:1-8,100-130" or
// "path:/func Foo/,/^}/". Everything after the LAST colon is the range, and it
// must parse as one: a path that itself contains a colon is NOT supported, and
// is reported as a bad range rather than read as a filename. That is deliberate
// — reading an unparseable tail as part of the path would turn a typo'd range
// into a missing file, and a typo is the likelier of the two by far.
func ParseSpec(s string) (Spec, error) {
	spec := Spec{Path: s, Raw: s}
	// Skip the VOLUME before looking for the range separator. On Windows a
	// drive letter carries a colon — `C:\dir\f.go` — and LastIndex found it,
	// so the path became "C" and the range became "\dir\f.go": every absolute
	// Windows path was unparseable, with a "bad line number" naming most of
	// the path. Not a --grep problem: plain `mrw read C:\dir\f.go` could not
	// work either, on the platform this project ships a binary for.
	//
	// filepath.VolumeName returns "" on POSIX, so this is a no-op there. Found
	// by the windows CI job, 2026-09-03 — its third real finding.
	vol := len(filepath.VolumeName(s))
	// The separator is the last colon, unless an earlier `:/` begins a pattern or
	// an earlier `:$[` / `:$.` begins a JSON path whose quoted key holds that last
	// colon (#715); addr.SpecColon is the one rule the working set shares.
	i := addr.SpecColon(s, vol, &specGrammar)
	if i < 0 {
		return spec, nil
	}
	path, rest := s[:i], s[i+1:]
	if rest == "" {
		return Spec{}, fmt.Errorf("%q: empty range after ':'%s", s, msysHint(s))
	}
	spec.Path = path
	for _, part := range rangeParts(rest) {
		r, err := parseRange(part)
		if err != nil {
			return Spec{}, fmt.Errorf("%q: %w%s", s, err, msysHint(s))
		}
		spec.Ranges = append(spec.Ranges, r)
	}
	return spec, nil
}

func init() { iter.Grammar = &specGrammar }

// specGrammar is the grammar addr.SpecColon asks about: the unchanged address
// list, and one JSON path whole (#715).
var specGrammar = addr.Grammar{Valid: rangesValid, JSONPath: oneJSONPath}

// oneJSONPath says whether rest is a single JSON path the jsonpath parser accepts
// whole, with no comma list and no ranges.
func oneJSONPath(rest string) bool {
	if !isJSONPath(rest) {
		return false
	}
	_, err := parseJSONPath(rest)
	return err == nil
}

// rangeParts is the ranges of a spec's tail. A tail the unchanged grammar
// rejects that is one whole JSON path (`$["a,b"]`) is that one range; every
// other tail splits as it always did, so no spec main accepted reads differently.
func rangeParts(rest string) []string {
	if !rangesValid(rest) && oneJSONPath(rest) {
		return []string{rest}
	}
	return splitRanges(rest)
}

// rangesValid says whether rest is a complete address list: every range of it
// parses. ParseSpec asks it before it moves the path/range colon (addr.SpecColon).
func rangesValid(rest string) bool {
	if rest == "" {
		return false
	}
	for _, part := range splitRanges(rest) {
		if _, err := parseRange(part); err != nil {
			return false
		}
	}
	return true
}

// splitRanges splits on commas that separate ranges, keeping both a single
// /pattern/ and the paired /start/,/end/ form intact. The comma inside the
// paired form is part of the range, not a separator, so the scanner has to look
// ahead one character after a pattern closes.
func splitRanges(s string) []string {
	var (
		out []string
		cur strings.Builder
	)
	for i := 0; i < len(s); {
		switch s[i] {
		case '/':
			// Inside a JSON path a slash is part of a quoted name, never a
			// pattern delimiter: `$["x/y"]` is one range (ADR-155).
			if strings.HasPrefix(cur.String(), "$") {
				cur.WriteByte('/')
				i++
				continue
			}
			// One scanner for every pattern delimiter in this repository, so
			// splitRanges and the two parsers cannot disagree about where a
			// pattern ends (ADR-026, third review of #125).
			j := addr.ClosingDelim(s, i)
			if j < 0 {
				j = len(s)
			} else {
				j++ // include the closing slash
			}
			cur.WriteString(s[i:j])
			i = j
			// "/a/,/b/" is one range: swallow the comma and keep scanning.
			//
			// `,+N` is deliberately NOT handled here as well. It reads as the
			// symmetrical case and it is unreachable by difference: when this
			// does not swallow the comma, the loop's next pass reaches the
			// `case ','` below, which continues the range for a `+`. Adding
			// the clause here was mutated on 2026-09-06 and the mutant
			// SURVIVED — nothing can tell the two versions apart, so the
			// clause was removed rather than left as code no test can reach.
			if i+1 < len(s) && s[i] == ',' && s[i+1] == '/' {
				cur.WriteByte(',')
				i++
			}
		case ',':
			// A comma followed by `+` continues the range: `A,+N` is one
			// address carrying a relative end (ADR-026). Every other comma
			// separates two addresses of the same file.
			if i+1 < len(s) && s[i+1] == '+' {
				cur.WriteByte(',')
				i++
				continue
			}
			out = append(out, cur.String())
			cur.Reset()
			i++
			// A comma at the very end leaves an empty component, and dropping
			// it silently turned `5,+2,` into `5,+2` on the read path while the
			// plan path refused the string whole. Emit the empty range so
			// parseRange refuses it, in the same words, on both. Found by the
			// fifth Codex review of PR #125.
			if i == len(s) {
				out = append(out, "")
			}
		default:
			cur.WriteByte(s[i])
			i++
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseRange(s string) (Range, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Range{}, fmt.Errorf("empty range")
	}
	// `A,+N` is the N lines after A (ADR-026). internal/addr cuts it, so this
	// path and the plan path recognise and REFUSE exactly the same strings —
	// they are one function, not two copies a contract row watches.
	raw := s
	base, rel, err := addr.CutRelative(s)
	if err != nil {
		return Range{}, err
	}
	s = base
	if isJSONPath(s) {
		if rel > 0 {
			return Range{}, fmt.Errorf("%q: a JSON path names its own span, so it takes no relative end", raw)
		}
		steps, err := parseJSONPath(s)
		if err != nil {
			return Range{}, err
		}
		return Range{JSON: steps, Text: raw}, nil
	}
	if strings.HasPrefix(s, "/") {
		// SCANNED, NOT SPLIT. TrimSuffix+Split accepted `/` as an empty regexp
		// matching every line at exit 0, compiled `/a/garbage` as the pattern
		// `a/garbage`, and silently reduced `/a/,/b/,/c/` to its first
		// endpoint. The plan path refused all three, so the two grammars
		// disagreed on exactly the inputs nobody writes on purpose — and the
		// record claimed they could not. Found by the fourth Codex review of
		// PR #125.
		end := addr.ClosingDelim(s, 0)
		if end < 0 {
			return Range{}, fmt.Errorf("pattern %q is never closed: expected a second /", raw)
		}
		body := s[1:end]
		if body == "" {
			return Range{}, fmt.Errorf("empty pattern // matches every line, so it addresses nothing in particular — name the file alone if you want all of it")
		}
		re, err := regexp.Compile(body)
		if err != nil {
			return Range{}, fmt.Errorf("bad pattern %q: %w", body, err)
		}
		r := Range{Re: re, Text: raw, RelEnd: rel}
		rest := s[end+1:]
		switch {
		case rest == "":
			return r, nil
		case strings.HasPrefix(rest, ",/"):
			if rel > 0 {
				return Range{}, fmt.Errorf("%q has both an end pattern and a relative end: write /from/,/to/ or A,+N, not both", raw)
			}
			e2 := addr.ClosingDelim(rest, 1)
			if e2 < 0 {
				return Range{}, fmt.Errorf("end pattern in %q is never closed: expected a second /", raw)
			}
			if tail := rest[e2+1:]; tail != "" {
				return Range{}, fmt.Errorf("%q has %q after the end pattern: an address takes one range, not three", raw, tail)
			}
			body2 := rest[2:e2]
			if body2 == "" {
				return Range{}, fmt.Errorf("empty pattern // matches every line, so it addresses nothing in particular — name the file alone if you want all of it")
			}
			if r.ReEnd, err = regexp.Compile(body2); err != nil {
				return Range{}, fmt.Errorf("bad end pattern %q: %w", body2, err)
			}
			return r, nil
		default:
			return Range{}, fmt.Errorf("%q has %q after the pattern: write /re/, /from/,/to/ or A,+N", raw, rest)
		}
	}
	// `$` and an OMITTED end are different addresses and used to share the
	// sentinel 0. Downstream 0 means "unbounded in whichever direction you
	// find it" — 1 at the start, EOF at the end — so `$` inherited that and a
	// bare `f.txt:$` served the WHOLE file. The README says "`$` is the last
	// line" and `plan.ParseAddr` on the write path agrees: `@@ f.txt $
	// replace` touches one line. read was the only reader of `$` that did not.
	num := func(t string) (int, error) {
		switch t {
		case "":
			return unbounded, nil
		case "$":
			return lastLine, nil
		}
		n, err := strconv.Atoi(t)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("bad line number %q", t)
		}
		return n, nil
	}
	lo, hi, ranged := strings.Cut(s, "-")
	start, err := num(lo)
	if err != nil {
		return Range{}, err
	}
	if !ranged {
		return Range{Start: start, End: start, Text: raw, RelEnd: rel}, nil
	}
	end, err := num(hi)
	if err != nil {
		return Range{}, err
	}
	if start == unbounded {
		start = 1
	}
	// Only a range whose ends are both PLAIN numbers can be judged reversed
	// here. One written with `$` depends on how long the file turns out to be
	// — `$-5` is fine on a five-line file and reversed on a ten-line one — so
	// that verdict waits for resolve, which is the first place the length is
	// known.
	if start > 0 && end > 0 && end < start {
		return Range{}, fmt.Errorf("range %q ends before it starts", raw)
	}
	return Range{Start: start, End: end, Text: raw, RelEnd: rel}, nil
}

// Run renders every spec to w. It returns what it OBSERVED of every file it
// served — the whole-file sha, and the line spans actually printed — plus the
// number of specs it could not serve. A missing file is reported in the output
// rather than aborting the batch, because the other N-1 answers are still worth
// having.
//
// The spans are the point, not a detail. Reading a file is how mrw learns what
// it holds, and that observation is what later authorises an edit — so what is
// recorded has to be what the CALLER saw, not what mrw hashed. A --stat read
// prints no content and therefore observes nothing; a ranged read observes its
// ranges; a withheld span is not observed at all.
func Run(w io.Writer, root string, specs []Spec, opt Options) (observed map[string]seen.Observation, problems int) {
	observed = map[string]seen.Observation{}
	callerCaps := 0
	note := func(path, sha string, spans [][2]int) {
		key := filepath.Clean(path)
		// Keyed the same way apply keys its hunks, so "a.go" read and "./a.go"
		// written are one file rather than two ledger entries.
		prev, ok := observed[key]
		if ok && prev.SHA == sha {
			// A whole-file observation is never downgraded by a later partial
			// one: reading a file MORE thoroughly cannot leave the caller
			// having seen less. seen.merge says the same thing about the
			// ledger on disk; this is the same rule one step earlier, before
			// Record ever sees it.
			if prev.Spans == nil || spans == nil {
				observed[key] = seen.Observation{SHA: sha}
				return
			}
			spans = append(prev.Spans, spans...)
		}
		observed[key] = seen.Observation{SHA: sha, Spans: spans}
	}
	englishUnreadables := 0
	// ADR-153's total line.
	// The note is printed once per call, at the first range that needs it
	// (ADR-136), and only where the line after is not served (ADR-161): a page
	// of mrw_read, whose continuation serves it.
	neighbourNoted := false
	markNoted := map[string]bool{} // ADR-214: the files whose byte order mark this read has named
	// A file served as bytes (ADR-073) is named once for the invocation, with every
	// other such file, however many specs named it (ADR-179 Decision e).
	var asBytes []string
	asBytesSeen := map[string]bool{}
	countedLines, countedFiles := 0, 0
	fileLines := map[string]int{} // each file's length, for a quiet read's count of whole files
	// ADR-179 Decision (g): the match budget's tallies, across files.
	matchShown, matchLeft, matchLeftFiles := 0, 0, 0
	bud, _ := w.(*Budget)
	withheld := opt.Withheld
	if withheld == nil {
		withheld = io.Discard
	}
	report := Reporting(w, withheld)
	// reportOn writes a report line about path to w, exactly as an unbounded
	// read writes it; when the budget drops it, the line goes to withheld too,
	// prefixed with the path it is about, since on its own it names no file.
	reportOn := func(path, format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		fmt.Fprint(w, line)
		if bud.Over() {
			fmt.Fprintf(withheld, "%s: %s", ShownPath(path), line)
		}
	}
	// A multiline expression must not become a header or numbered line
	// when MCP associates the report with checkpoints.
	reportMiss := func(path, expr string) {
		reportOn(path, "!! no match for %s\n", OneLine(expr))
		problems++
	}
	// An open directory handle on Windows can prevent a rename.
	var batch *rooted.ReadBatch
	if len(specs) > 1 && runtime.GOOS != "windows" {
		batch = new(rooted.ReadBatch)
		defer batch.Close()
	}
	var scratch []byte
	var prev preparedText
	for i, sp := range specs {
		if opt.Stop != nil && opt.Stop() {
			break
		}
		if bud.exhausted() { // never reached: named, not opened
			fmt.Fprintf(withheld, "%s: WITHHELD: --max-chars reached\n", withheldName(sp))
			problems++
			continue
		}
		guard, guarded := "", false
		if sp.Data == nil { // the key is the spec's path as written, before load may relativize it
			guard, guarded = opt.IfChanged[filepath.Clean(sp.Path)]
		}
		servedWant, servedAsked := "", false // ADR-179 Decision (d): the sha the caller holds for --if-served
		if sp.Data == nil {
			servedWant, servedAsked = opt.IfServed[filepath.Clean(sp.Path)]
		}
		var b []byte
		if sp.Data != nil {
			b = sp.Data // ADR-161: standard input, one unnamed file
		} else {
			var englishUnreadable, ok bool
			if b, englishUnreadable, ok = load(report, root, &sp, scratch, batch); !ok {
				prev = preparedText{}
				if englishUnreadable {
					englishUnreadables++
				}
				problems++
				continue
			}
			// A page retains its bytes. Other reads finish with this file
			// before the next load, so they can share one bounded buffer.
			if opt.Page == nil {
				scratch = reuseBuffer(scratch, b)
			}
		}
		// ADR-073: a file mrw cannot split into lines (a UTF-16 or UTF-32 BOM,
		// a NUL early on) is served as the bytes it is, with one note saying so:
		// the read did its job, and a write to it is refused.
		foreign := lines.Unsplittable(b)
		// A plain --stat or --count needs the line count and SHA (#822).
		// Count matches the bytes directly. Guards, match budgets, outlines
		// and retained pages can still need random access to the lines.
		headerOnly := (opt.Stat || opt.Count) && !guarded && !servedAsked && !opt.Outline && opt.MaxMatches == nil && opt.Page == nil
		var lines []string
		var eol, sha string
		var final bool
		var nlines int
		if p := sp.page; p != nil {
			lines, nlines, sha = p.lines, p.Len(), p.sha
		} else {
			lines, eol, final, nlines, sha = prev.prepare(b, headerOnly)
		}
		if len(b) > bigFile || i+1 == len(specs) || specs[i+1].Path != specs[i].Path {
			prev = preparedText{}
		}
		fileLines[filepath.Clean(sp.Path)] = nlines
		// ADR-169: the caller holds this file's sha, so the spec is answered in
		// one line, not served, and nothing is recorded: the answer is about
		// text, never about permission.
		if guarded && strings.HasPrefix(sha, strings.ToLower(guard)) {
			spans, missed := resolve(sp.Ranges, lines, opt.Context, b)
			if opt.NextLine && len(sp.Ranges) > 0 {
				spans = withNextLine(spans, len(lines))
			}
			n, size := spanSize(lines, eol, final, spans, opt.MaxLines)
			fmt.Fprintf(w, "==> %s  unchanged since sha %s — %d lines, %d bytes not served\n", ShownPath(sp.Path), guard, n, size)
			// Whether the unchanged line itself reached the caller is judged
			// before anything else is printed, so a diagnostic that overruns
			// the budget after it cannot withdraw an answer already delivered
			// (the Codex review of #514).
			delivered := !bud.Over()
			// A range that would not have been served is reported as it is
			// without the guard (Zy, 2026-10-23): a read that returns nothing
			// stays visible, and the unchanged answer adds no problem of its own.
			for _, m := range missed {
				reportMiss(sp.Path, m)
			}
			if !delivered {
				fmt.Fprintf(withheld, "%s: WITHHELD: --max-chars reached\n", withheldName(sp))
				problems++
			} else if opt.Unchanged != nil {
				*opt.Unchanged = append(*opt.Unchanged, Unchanged{Path: sp.Path, SHA: guard, Lines: n, Bytes: size})
			}
			continue
		}
		// ADR-179 Decision (d): the caller quotes the sha it holds, and the ledger
		// says which lines were shown in that version; a spec both agree on is
		// answered by reference and records nothing.
		if servedAsked && opt.Served != nil && strings.HasPrefix(sha, strings.ToLower(servedWant)) {
			spans, missed := resolve(sp.Ranges, lines, opt.Context, b)
			if opt.NextLine && len(sp.Ranges) > 0 {
				spans = withNextLine(spans, len(lines))
			}
			path := filepath.Clean(sp.Path)
			evidence := opt.Served.File(filepath.Join(root, path), path, sha)
			if len(spans) > 0 && allShown(&evidence, spans) {
				fmt.Fprintf(w, "==> %s  %dL  %dB  sha %s\n", ShownPath(sp.Path), len(lines), len(b), sha[:8])
				listed := make([][2]int, len(spans))
				parts := make([]string, len(spans))
				for i, s := range spans {
					listed[i] = [2]int{s.start, s.end}
					parts[i] = fmt.Sprintf("%d-%d", s.start, s.end)
				}
				fmt.Fprintf(w, "-- same as served: lines %s at sha %s\n", strings.Join(parts, ", "), sha[:8])
				// Whether the reference reached the caller is judged before a missed
				// range's diagnostic can use up the budget, as the unchanged answer does.
				delivered := !bud.Over()
				for _, m := range missed { // a range that would not have been served is still reported
					reportMiss(sp.Path, m)
				}
				if !delivered {
					fmt.Fprintf(withheld, "%s: WITHHELD: --max-chars reached\n", withheldName(sp))
					problems++
				} else if opt.SameAsServed != nil {
					*opt.SameAsServed = append(*opt.SameAsServed, SameAsServed{Path: sp.Path, SHA: sha[:8], Spans: listed})
				}
				continue
			}
		}
		if opt.Page != nil {
			*opt.Page = PageSource{path: sp.Path, sha: sha, data: b, lines: lines}
		}
		// ADR-179 Decision (g): the match budget is spent before the header, so
		// a file the budget leaves nothing of has none and is not observed.
		var spans []span
		var missed []string
		var taken []int // hit ends, only when another cap could cut a charged match
		fileLeft := 0
		budgetOn := opt.MaxMatches != nil && len(sp.Ranges) > 0
		if budgetOn {
			spans, taken, fileLeft, missed = matchBudget(sp.Ranges, lines, opt, &matchShown, bud != nil || opt.MaxLines != nil)
			if fileLeft > 0 {
				matchLeft += fileLeft
				matchLeftFiles++
			}
			if len(spans) == 0 && fileLeft > 0 {
				continue
			}
		}
		header := fmt.Sprintf("==> %s  %dL  %dB  sha %s", ShownPath(sp.Path), nlines, len(b), sha[:8])
		// countMissed is the pattern a counted file no longer matches: the walk
		// found it, and another writer changed it before this read. A plain
		// grep reports that as a missed range, and so does a count (the Codex
		// review of #406), rather than a count of 0 at exit 0.
		countMissed := ""
		if opt.Count {
			n := matchingLines(sp.Ranges, b)
			header += fmt.Sprintf("  %d matching line(s)", n)
			countedLines += n
			countedFiles++
			if opt.Counts != nil {
				opt.Counts[filepath.ToSlash(filepath.Clean(sp.Path))] = n
			}
			for _, r := range sp.Ranges {
				if n == 0 && r.Re != nil {
					countMissed = r.Text
					break
				}
			}
		}
		if opt.Sub == nil {
			fmt.Fprintln(w, header)
			if opt.HeaderSHAs != nil && !opt.Count {
				*opt.HeaderSHAs = append(*opt.HeaderSHAs, sha)
			}
		}
		if bud.Over() { // the header did not fit: nothing of this file was shown
			fmt.Fprintf(withheld, "%s: WITHHELD: --max-chars reached\n", withheldName(sp))
			problems++
			if budgetOn { // none of this file was shown: what it charged is undone
				matchShown -= len(taken)
				matchLeft -= fileLeft
				if fileLeft > 0 {
					matchLeftFiles--
				}
			}
			continue
		}
		if opt.Outline { // ADR-179: the structure, not the lines — nothing observed
			note(sp.Path, sha, [][2]int{})
			rows, ok, perr := outlineRows(sp.Path, b, lines)
			if foreign != "" {
				ok = false
			}
			if !ok {
				if opt.Unoutlined != nil {
					*opt.Unoutlined = append(*opt.Unoutlined, sp.Path)
				}
				problems++
				continue
			}
			for _, r := range rows {
				fmt.Fprintln(w, r)
				if bud.Over() { // the rows do not fit: the outline is named, not silently cut
					fmt.Fprintf(withheld, "%s: outline WITHHELD: --max-chars reached\n", withheldName(sp))
					problems++
					break
				}
			}
			if perr != nil {
				reportOn(sp.Path, "!! parse error: %v\n", perr)
				problems++
			}
			continue
		}
		if opt.Project != nil { // ADR-178: values, not lines — nothing observed
			problems += project(w, withheld, bud, sp, b, opt)
			continue
		}
		if foreign != "" && !asBytesSeen[sp.Path] {
			asBytesSeen[sp.Path] = true
			asBytes = append(asBytes, sp.Path+" "+foreign)
		}
		if opt.Stat || opt.Count {
			// The fact, not the artifact — and a fact the caller cannot count
			// lines in. Recording an empty span set says exactly that: mrw has
			// hashed this file and shown you none of it.
			note(sp.Path, sha, [][2]int{})
			if countMissed != "" {
				reportMiss(sp.Path, countMissed)
			}
			continue
		}
		var cm []bool // ADR-179: the whole-line comment lines of a .go file, 1-based
		if opt.NoComments {
			if strings.EqualFold(filepath.Ext(sp.Path), ".go") && sp.Data == nil && foreign == "" {
				cm = commentLines(b)
			}
			if cm == nil && opt.WholeNames != nil { // not .go, or a .go file that does not scan
				*opt.WholeNames = append(*opt.WholeNames, sp.Path)
			}
		}
		if !budgetOn {
			spans, missed = resolve(sp.Ranges, lines, opt.Context, b)
		}
		// served accumulates only what is actually PRINTED below, so a withheld
		// span never counts as seen. whole starts as a fact about the REQUEST
		// and is demoted the moment anything is withheld: --max-lines is the
		// flag a caller reaches for on a big file, which is precisely when they
		// cannot count the lines they were not shown.
		// EMPTY, not nil. seen.Observation reads a nil Spans as "the whole
		// file" and an empty-but-non-nil one as "hashed, and none of it
		// shown" — two different licences. A ranged read that printed nothing
		// left this nil and so recorded the WHOLE FILE as seen:
		// `mrw read f.txt:/nomatch/` served no lines, exited 1, and then
		// licensed `@@ f.txt 3 replace` on a line the caller was never shown.
		// A FAILED read granted strictly more than a successful partial one,
		// which inverts ADR-005.
		served := [][2]int{}
		whole := len(sp.Ranges) == 0
		for _, m := range missed {
			reportMiss(sp.Path, m)
		}
		if opt.Sub != nil {
			planned := opt.Sub.file(sp.Path, sha, lines, spans)
			if len(planned) == 0 {
				note(sp.Path, sha, planned)
			} else {
				// Licensed and not shown (ADR-118): a plan's lines may be edited,
				// but occurrence=N counts only lines a read showed.
				observed[filepath.Clean(sp.Path)] = seen.Observation{SHA: sha, Spans: planned, Written: true, Shown: [][2]int{}}
			}
			continue
		}
		// ADR-161 Decision 10: a ranged read also serves the line after each
		// range that ends before the file does, so a multi-line replace of
		// exactly the lines read has the line below it licensed (ADR-052). It
		// retires ADR-136's note, which only named that line.
		baseSpans := spans // the lines asked for, before ADR-161's line after each range
		if opt.NextLine && len(sp.Ranges) > 0 {
			spans = withNextLine(spans, len(lines))
		}
		// ADR-179: --fold and --no-comments act only on the lines asked for, and
		// never on a line a --grep matched: the line after a range is served for its
		// licence, and a match is what the caller searched for.
		var plain []bool
		if opt.Fold || cm != nil {
			plain = make([]bool, len(lines)+2)
			for _, s := range baseSpans {
				for l := s.start; l <= s.end && l < len(plain); l++ {
					plain[l] = true
				}
			}
			for _, r := range sp.Ranges {
				if r.Re != nil && r.ReEnd == nil {
					for l, text := range lines {
						if plain[l+1] && r.Re.MatchString(text) {
							plain[l+1] = false
						}
					}
				}
			}
		}
		capped := opt.MaxLines != nil
		budget := 0
		if capped {
			budget = *opt.MaxLines
		}
		var res []*regexp.Regexp // the patterns that chose the lines: where a cut window is centred (ADR-137)
		for _, r := range sp.Ranges {
			if r.Re != nil {
				res = append(res, r.Re)
			}
			if r.ReEnd != nil { // a /start/,/end/ range may end on the long line (the Codex review of #367)
				res = append(res, r.ReEnd)
			}
		}
		// withholdFrom names, on the withheld writer, what the character budget
		// kept from the caller: span si from line from to its end, and every
		// span after it (ADR-165).
		withholdFrom := func(si, from int) {
			for j, s := range spans[si:] {
				if j > 0 {
					from = s.start
				}
				fmt.Fprintf(withheld, "%s: lines %d-%d WITHHELD (%d line(s)): --max-chars reached\n", ShownPath(sp.Path), from, s.end, s.end-from+1)
				problems++
			}
			whole = false
		}
		// ADR-189: the gutter is as wide as the largest line this block plans to
		// serve, fixed here, before --max-lines, --max-chars, --fold or
		// --no-comments cut anything, so a budget cannot change the width it is
		// measured in.
		width := 1
		if len(spans) > 0 {
			width = len(strconv.Itoa(spans[len(spans)-1].end))
		}
		stopped := false
		printedThrough := 0
		for si, sn := range spans {
			n := sn.end - sn.start + 1
			if capped && budget <= 0 {
				if opt.Quiet { // a quiet read prints no range line, a withheld one included
					reportOn(sp.Path, "!! lines %d-%d withheld (%d line(s)): --max-lines reached\n", sn.start, sn.end, n)
				} else {
					reportOn(sp.Path, "@@ %d-%d  WITHHELD %d line(s): --max-lines reached\n", sn.start, sn.end, n)
				}
				problems++
				callerCaps++
				whole = false
				continue
			}
			cut := 0
			if capped && n > budget {
				cut, n = n-budget, budget
				whole = false
			}
			// ADR-214 Decision 8: the note and line 1 are delivered together or
			// not at all, so the budget is asked for the note, the range line and
			// line 1 as they will print before the note is written. A line 1 that
			// opens a run --no-comments elides is not printed as line 1: no note.
			elided1 := n >= 2 && len(cm) > 2 && cm[1] && plain[1] && cm[2] && plain[2]
			if sn.start == 1 && !opt.Quiet && !elided1 && !markNoted[sp.Path] && len(lines) > 0 && strings.HasPrefix(lines[0], utf8Mark) {
				markNoted[sp.Path] = true
				first := lines[0]
				if opt.MaxCols > 0 && utf8.RuneCountInString(first) > opt.MaxCols {
					first = window(first, opt.MaxCols, res)
				}
				if opt.Numbers {
					first = fmt.Sprintf(" %*d| %s\n", width, 1, first)
				} else {
					first += "\n"
				}
				if bud.holds(markNote + fmt.Sprintf("@@ %d-%d\n", sn.start, sn.start+n-1) + first) {
					fmt.Fprint(w, markNote)
				}
			}
			if !opt.Quiet {
				fmt.Fprintf(w, "@@ %d-%d\n", sn.start, sn.start+n-1)
			}
			if bud.Over() { // the range line did not fit
				withholdFrom(si, sn.start)
				break
			}
			if servedEnd := sn.start + n - 1; n >= 2 && servedEnd < len(lines) && !neighbourNoted && !opt.Quiet && !opt.NextLine && !opt.NoReplaceNote {
				neighbourNoted = true
				fmt.Fprintf(w, "-- note: a multi-line replace of %d-%d needs a served line after %d\n",
					sn.start, servedEnd, servedEnd)
			}
			// ADR-137: a line cut to a window was not shown whole, so it is left out
			// of what is recorded as read; the lines either side of it, shown whole,
			// are recorded as two spans.
			pieceStart := sn.start
			for i := 0; i < n; i++ {
				if (opt.Page != nil || sp.page != nil) && opt.Stop != nil && opt.Stop() {
					return observed, problems
				}
				ln := sn.start + i
				if ln < len(cm) && cm[ln] && plain[ln] {
					end := ln
					for end < sn.start+n-1 && end+1 < len(cm) && cm[end+1] && plain[end+1] {
						end++
					}
					if end > ln {
						if ln > pieceStart {
							served = append(served, [2]int{pieceStart, ln - 1})
						}
						pieceStart = end + 1
						whole = false
						fmt.Fprintf(w, "-- … %d comment line(s), %d-%d\n", end-ln+1, ln, end)
						if bud.Over() { // the note did not fit: it and the rest of the span are withheld
							if ln-1 >= sn.start {
								printedThrough = ln - 1
							}
							withholdFrom(si, ln)
							stopped = true
							break
						}
						i += end - ln
						continue
					}
				}
				text := lines[ln-1]
				cutHere := false
				if opt.MaxCols > 0 && utf8.RuneCountInString(text) > opt.MaxCols {
					if ln > pieceStart {
						served = append(served, [2]int{pieceStart, ln - 1})
					}
					pieceStart = ln + 1
					whole = false
					cutHere = true
					text = window(text, opt.MaxCols, res)
				}
				switch {
				case opt.Quiet:
				case opt.Numbers:
					fmt.Fprintf(w, " %*d| %s\n", width, ln, text)
				default:
					fmt.Fprintln(w, text)
				}
				if bud.Over() { // line ln did not fit: it and the rest are withheld
					if ln-1 >= pieceStart {
						served = append(served, [2]int{pieceStart, ln - 1})
					}
					if ln-1 >= sn.start {
						printedThrough = ln - 1
					}
					withholdFrom(si, ln)
					stopped = true
					break
				}
				if opt.WholeLong != nil && !opt.Quiet && !cutHere {
					if rc := utf8.RuneCountInString(lines[ln-1]); rc > LongLineCols {
						opt.WholeLong.Count++
						opt.WholeLong.Longest = max(opt.WholeLong.Longest, rc)
					}
				}
				if opt.Fold {
					if end, digits := foldRun(lines, ln, sn.start+n-1, plain); end > ln {
						if ln >= pieceStart {
							served = append(served, [2]int{pieceStart, ln})
						}
						pieceStart = end + 1
						whole = false
						like := ""
						if digits {
							like = ", differing only in digits"
						}
						fmt.Fprintf(w, "-- ×%d: lines %d-%d like %d%s\n", end-ln+1, ln, end, ln, like)
						if bud.Over() { // the note did not fit: the rest of the span is withheld
							printedThrough = ln
							withholdFrom(si, ln+1)
							stopped = true
							break
						}
						i += end - ln
					}
				}
			}
			if stopped {
				break
			}
			if end := sn.start + n - 1; end >= pieceStart {
				served = append(served, [2]int{pieceStart, end})
			}
			printedThrough = sn.start + n - 1
			if cut > 0 {
				reportOn(sp.Path, "!! %d more line(s) withheld: --max-lines reached\n", cut)
				problems++
				callerCaps++
			}
			budget -= n
		}
		// A match the budget counted shown but --max-lines or --max-chars kept
		// from the answer was not shown: it is returned to the count.
		// Every charged hit is inside a selected span. Both caps keep a prefix
		// of those sorted spans, so only the end of each hit matters, even
		// when the hits arrived out of order.
		if len(taken) > 0 {
			unprinted := 0
			for _, end := range taken {
				if end > printedThrough {
					unprinted++
				}
			}
			if unprinted > 0 {
				matchShown -= unprinted
				matchLeft += unprinted
				if fileLeft == 0 {
					matchLeftFiles++
				}
			}
		}
		if whole {
			note(sp.Path, sha, nil)
		} else {
			note(sp.Path, sha, served)
		}
	}
	if len(asBytes) > 0 {
		it := "it"
		if len(asBytes) > 1 {
			it = "them"
		}
		fmt.Fprintf(report, "-- note: %s: served as bytes; a write to %s is refused\n", NamedFiles(asBytes), it)
	}
	if opt.Count {
		fmt.Fprintf(w, "-- %d matching line(s) in %d file(s)\n", countedLines, countedFiles)
	}
	if opt.Quiet {
		n, files := licensedCount(observed, fileLines)
		fmt.Fprintf(report, "-- licensed %d line(s) in %d file(s)\n", n, files)
	}
	if opt.MaxMatches != nil && matchLeft > 0 {
		skipped := ""
		if bud.Over() {
			skipped = " (matches in files --max-chars kept back are not counted)"
		}
		fmt.Fprintf(report, "-- max-matches %d reached: %d more matching line(s) in %d file(s) not shown%s\n", *opt.MaxMatches, matchLeft, matchLeftFiles, skipped)
		if opt.Unshown != nil {
			*opt.Unshown = matchLeft
		}
		problems++
		callerCaps++
	}
	if englishUnreadables >= 2 {
		fmt.Fprint(w, hintSplitRegexAddress())
	}
	if opt.Sub != nil && len(opt.Sub.Refused) > 0 {
		// A path the plan cannot carry makes the whole read void: nothing is
		// planned, so nothing may be licensed.
		opt.Sub.Plan.Reset()
		opt.Sub.Sites, opt.Sub.Files = 0, 0
		observed = map[string]seen.Observation{}
	}
	if opt.Capped != nil {
		*opt.Capped = callerCaps
	}
	return observed, problems
}

// load reads the file a spec names, inside root, and reports on w why it could
// not; englishUnreadable says the failure was a path that reads as an English
// word (hintSplitRegexAddress). It may rewrite sp.Path, an absolute path inside
// the root becoming relative to it.
func load(w io.Writer, root string, sp *Spec, scratch []byte, batch *rooted.ReadBatch) (b []byte, englishUnreadable, ok bool) {
	// An ABSOLUTE path is honoured on this surface, not joined onto the
	// root. A plan is a document whose paths are relative by design, and
	// apply refuses an absolute one by name — but a command-line argument
	// is shell-produced, tab completion emits absolute paths, and
	// `mrw read /repo/x.go` is a reasonable thing to type. That is an input
	// CONVENTION differing per surface, not a boundary holding on one path
	// and not another: the result still goes through Resolve below, so
	// containment is decided in exactly one place.
	//
	// Joining it was the bug a user hit: `mrw -C repo read /elsewhere/x.md`
	// looked for `repo/elsewhere/x.md` and reported "no such file" about a
	// path nobody wrote, while the header above echoed the path they did.
	// They read it as a defect in the tool that called mrw. check already
	// pre-screens this way and says its comment expects read to "say so" —
	// this is read saying so.
	argPath := sp.Path
	if rooted.IsRooted(argPath) {
		absRoot, absErr := rooted.Abs(root)
		if absErr != nil {
			fmt.Fprintf(w, "==> %s  REFUSED  %s\n", ShownPath(sp.Path), OneLine(absErr.Error()))
			return nil, false, false
		}
		cleaned := rooted.Real(argPath)
		if !rooted.Contains(absRoot, cleaned) {
			fmt.Fprintf(w, "==> %s  REFUSED  %s\n", ShownPath(sp.Path), OneLine(fmt.Sprintf("%s is outside the root %s: "+
				"read it with --root pointed where you mean%s", sp.Path, absRoot, readElsewhere(cleaned, sp.Raw, argPath))))
			return nil, false, false
		}
		if rel, relErr := filepath.Rel(absRoot, cleaned); relErr == nil {
			sp.Path = rel
			// ADR-076: Real cleaned the separator away; it is kept, so the
			// spelling is judged below as the caller wrote it.
			if rooted.SpelledAsDirectory(argPath) {
				sp.Path += string(filepath.Separator)
			}
		}
	}
	full, err := rooted.Resolve(root, sp.Path)
	if rooted.RefusedByName(err) {
		// ADR-081: no --root makes a device name, or a name Windows does not
		// keep as written, a file, so the advice below would send the caller
		// nowhere (the review of #243).
		fmt.Fprintf(w, "==> %s  REFUSED  %s\n", ShownPath(sp.Path), OneLine(err.Error()))
		return nil, false, false
	}
	if errors.Is(err, rooted.ErrNotADirectory) {
		fmt.Fprintf(w, "==> %s  UNREADABLE  %s\n", ShownPath(sp.Path), OneLine(err.Error()))
		return nil, false, false
	}
	if errors.Is(err, rooted.ErrOwnState) {
		// ADR-157: no --root lifts this refusal, so none is advised.
		fmt.Fprintf(w, "==> %s  REFUSED  %s\n", ShownPath(sp.Path), OneLine(err.Error()))
		return nil, false, false
	}
	if err != nil {
		// The same boundary the write path enforces. Serving a file the
		// caller did not scope is a smaller harm than writing one, and it
		// is the same mistake: mrw is pointed at a tree, and ../ and a
		// symlink are the two ways out of it.
		advice := ""
		var oe *rooted.OutsideError
		if errors.As(err, &oe) && oe.Exists {
			advice = readElsewhere(oe.Resolved, sp.Raw, sp.Path)
		}
		fmt.Fprintf(w, "==> %s  REFUSED  %s\n", ShownPath(sp.Path), OneLine(fmt.Sprintf("%v: read it with --root pointed where you mean%s", err, advice)))
		return nil, false, false
	}
	afterResolveFn()
	// ADR-074: opening a FIFO for reading blocks until something writes to
	// it, and a device can stream without end. The walk has refused a
	// non-regular candidate since ADR-007; a named spec is reported the
	// same way. The open is the held root's, without blocking, and says what
	// it opened (a path Stat taken first named the file and then the open
	// could name another: #727). A directory it could open is errIsDirectory.
	// ADR-104: a file is read whole to serve any range of it, so readCapped
	// refuses one over the cap by its size, and bounds the read itself.
	b, err = readCappedInto(batch, root, full, scratch)
	if errors.Is(err, regular.ErrNotRegular) {
		fmt.Fprintf(w, "==> %s  UNREADABLE  %s\n", ShownPath(sp.Path), lines.NotRegular)
		return nil, false, false
	}
	if err != nil {
		glob := hintUnexpandedGlob(sp.Path)
		// Decided before the directory hint is added, so a directory name still counts
		// toward the shell-split hint as it did (the Codex review of #591).
		english := glob == "" && isEnglishWordToken(sp.Path)
		if errors.Is(err, errIsDirectory) {
			// Only a directory readCapped opened gets the walk hint: one it
			// could not open (permission denied) keeps its own error, since
			// the walk the hint names would fail the same way.
			glob = dirHint(root, sp.Path, full)
		}
		if glob == "" && errors.Is(err, os.ErrNotExist) {
			// argPath, as typed: an absolute path inside the root was made
			// relative above, and its separators were the caller's own.
			if glob = eatenSeparatorHint(root, argPath); glob != "" {
				// A path this hint names is not a shell-split word: counting it
				// would print a hint that contradicts this one.
				english = false
			}
		}
		// glob is a hint whose own line breaks are intended; only the error, which embeds the path, is escaped.
		fmt.Fprintf(w, "==> %s  UNREADABLE  %s%s\n", ShownPath(sp.Path), OneLine(err.Error()), glob)
		return nil, english, false
	}
	return b, false, true
}

// Stdin reads standard input whole for `mrw read -` (ADR-161), under the
// bound a file is read under (ADR-104).
func Stdin(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxFileBytes {
		return nil, errOverFileCap{size: int64(len(b))}
	}
	return b, nil
}

// licensedCount is what a quiet read reports: how many lines its observations
// license, each counted once, and how many files they license, even empty.
func licensedCount(observed map[string]seen.Observation, fileLines map[string]int) (n, files int) {
	for k, o := range observed {
		c := fileLines[k]
		if !o.Whole() {
			// Different specs may repeat a path with overlapping ranges.
			runs := make([]span, len(o.Spans))
			for i, s := range o.Spans {
				runs[i] = span{s[0], s[1]}
			}
			c = 0
			for _, s := range merge(runs) {
				c += s.end - s.start + 1
			}
		}
		if c > 0 || o.Whole() {
			n += c
			files++
		}
	}
	return n, files
}

// matchBudget is Decision (g) of ADR-179 for one file: the spans of the matches
// the read's budget still allows, the lines of the matches it counted shown, and
// how many it counted and did not show. shown counts across files. A grep range
// matches per line; any other range (an ast-grep hit) is one match however many
// lines it spans. A match inside a span already taken, as context or as the line
// after a range, is shown and counts toward the budget, and its own span is
// served with it, so a budget no smaller than the matches serves what the read
// without the flag serves.
func matchBudget(ranges []Range, lines []string, opt Options, shown *int, trackEnds bool) (spans []span, taken []int, left int, missed []string) {
	total := len(lines)
	ctx := min(opt.Context, total)
	extra := 0
	if opt.NextLine {
		extra = 1
	}
	// core is kept merged as hits arrive in line order, so a hit is covered when
	// the last span reaches it: a read of n adjacent hits costs n, not n squared.
	var core []span
	take := func(hit, s span) {
		covered := len(core) > 0 && hit.start >= core[len(core)-1].start && hit.start <= core[len(core)-1].end+extra
		if covered || *shown < *opt.MaxMatches {
			core = appendSpan(core, s)
			if trackEnds {
				taken = append(taken, hit.end)
			}
			*shown++
			return
		}
		left++
	}
	for _, r := range ranges {
		if r.Re != nil && r.ReEnd == nil && total > 0 {
			found := false
			for i, l := range lines {
				if r.Re.MatchString(l) {
					found = true
					take(span{i + 1, i + 1}, span{max(1, i+1-ctx), min(total, i+1+ctx)})
				}
			}
			if !found {
				missed = append(missed, r.Text)
			}
			continue
		}
		hits, miss := resolve([]Range{r}, lines, opt.Context, nil)
		missed = append(missed, miss...)
		for _, h := range hits {
			take(h, h)
		}
	}
	return merge(core), taken, left, missed
}

// foldDigits is a run of digits, read as one placeholder when --fold compares lines.
var foldDigits = regexp.MustCompile(`\d+`)

// foldRun is the last line, up to last, of the run of non-blank lines starting
// at line from (1-based) that equal it once digit runs are placeholders, and
// whether any of them differs from the first as written (ADR-179 Decision c).
// It answers from when nothing follows alike.
func foldRun(lines []string, from, last int, plain []bool) (end int, digits bool) {
	first := lines[from-1]
	if strings.TrimSpace(first) == "" || !plain[from] {
		return from, false
	}
	shape := foldDigits.Split(first, -1)
	end = from
	for end < last && plain[end+1] && strings.TrimSpace(lines[end]) != "" && sameShape(foldDigits.Split(lines[end], -1), shape) {
		digits = digits || lines[end] != first
		end++
	}
	return end, digits
}

// sameShape reports whether two lines split on digit runs have the same text
// between them, so the same number of runs: a literal # is not a placeholder.
func sameShape(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// matchingLines counts the lines a spec's single-pattern ranges match, each
// line once however many of them match it (ADR-153). A --grep spec carries one.
func matchingLines(ranges []Range, b []byte) int {
	n := 0
	for l := range lines.SplitSeq(b) {
		for _, r := range ranges {
			if r.Re != nil && r.ReEnd == nil && r.Re.Match(l) {
				n++
				break
			}
		}
	}
	return n
}

type span struct{ start, end int }

// resolve turns ranges into concrete, merged, ascending spans and reports which
// patterns matched nothing. Merging matters: overlapping context windows would
// otherwise print the same lines twice and pay for them twice.
func resolve(ranges []Range, lines []string, ctx int, b []byte) ([]span, []string) {
	var missed []string
	total := len(lines)
	if total == 0 {
		// An empty file cannot satisfy any range, and saying nothing about it
		// reported success for a request that served nothing: `read
		// empty.txt:1` exited 0 in silence while `read f.txt:6` on a five-line
		// file correctly said so.
		for _, r := range ranges {
			missed = append(missed, fmt.Sprintf("%s (file has 0 lines)", r.Text))
		}
		return nil, missed
	}
	if len(ranges) == 0 {
		return []span{{1, total}}, nil
	}

	var (
		spans []span
	)
	for _, r := range ranges {
		switch {
		case r.JSON != nil:
			// ADR-155: resolved against the file's bytes, not its lines, since a
			// value's span is where its first and last bytes fall.
			start, end, err := jsonSpan(b, r.JSON)
			if err != nil {
				missed = append(missed, fmt.Sprintf("%s (%v)", r.Text, err))
				continue
			}
			spans = append(spans, span{start, end})
		case r.Re != nil && r.ReEnd != nil:
			found := false
			// Tracked separately from `found` so the report can say WHICH half
			// missed, AND so an earlier resolved span cannot suppress it. A
			// caller told only "this range matched nothing" re-reads the file to
			// learn whether it was the start or the end; a caller told nothing
			// at all never learns a start was dropped.
			missingEnd := false
			for i := 0; i < total; i++ {
				if !r.Re.MatchString(lines[i]) {
					continue
				}
				// no-op: the start matched, which only matters if its end does not
				// ADR-036. `j >= i`, not `j > i`: the end is the first match AT
				// OR AFTER the start, which is what internal/apply already did
				// (the THE END IS A DELIMITER block in Apply) and what ed and sed mean by /a/,/b/. An end on
				// the start line closes the span there.
				//
				// 0 means "no end matched", and it is not a valid span start, so
				// it cannot be confused with one. This used to default to
				// `total` — the range silently ran to the end of the file and
				// reported SUCCESS, serving a span the address never described.
				// A read that quietly serves more is exactly as invisible as a
				// write that quietly changes less, and the caller then holds
				// line numbers mrw never agreed to.
				end := 0
				for j := i; j < total; j++ {
					if r.ReEnd.MatchString(lines[j]) {
						end = j + 1
						break
					}
				}
				if end == 0 {
					// ⚠ RECORDED, NOT JUST SKIPPED. `found` is range-wide, so a
					// start that resolved EARLIER used to suppress this one
					// entirely: `START … END … START … EOF` returned the first
					// span with no problem and exit 0, silently dropping a start
					// the address named. That is the same silent-drop this
					// record exists to remove, moved one case along, and it
					// survived the first cut because the only report was gated
					// on `!found`. Found by review of PR #146.
					missingEnd = true
					// The entire suffix has no end. No later start in it
					// can close, and this range reports the miss once.
					break
				}
				spans = append(spans, span{i + 1, end})
				found = true
				i = end - 1
			}
			// Reported INDEPENDENTLY of whether anything resolved, and the valid
			// spans are kept: a caller gets what mrw could resolve plus a named
			// problem for what it could not, rather than one or the other.
			switch {
			case missingEnd:
				missed = append(missed, fmt.Sprintf(
					"%s (the start matched, but the end pattern matched no line at or after it)", r.Text))
			case !found:
				missed = append(missed, r.Text)
			}
		case r.Re != nil:
			found := false
			for i, l := range lines {
				if !r.Re.MatchString(l) {
					continue
				}
				// -C is compared before it is added for the same reason the
				// relative end is: `i + 1 + ctx` OVERFLOWS at a large context
				// and printed `@@ 1--9223372036854775807` at exit 0, serving
				// nothing. The context flag only refuses a NEGATIVE value, so a
				// caller can reach this. Found by the third Codex review of
				// PR #125, beside the relative end it had just protected.
				end := total
				if ctx <= total-(i+1) {
					end = i + 1 + ctx
				}
				if r.RelEnd > 0 {
					// An explicit relative end overrides -C on the trailing
					// An explicit relative end overrides -C on the trailing
					// side: the caller said how many lines they wanted after
					// the match, which is not a guess about context.
					//
					// ⚠ COMPARED BEFORE IT IS ADDED. `i + 1 + r.RelEnd`
					// OVERFLOWS at a large count, and a negative end printed
					// `@@ 2--9223372036854775807` and served nothing at exit 0
					// — a read that returned nothing while reporting success,
					// which is the failure this tool exists to make visible.
					// The numeric branch below was safe by accident, because
					// its `end < start` check caught the wrapped value; this
					// branch has no such check. Found by the second Codex
					// review of PR #125.
					if r.RelEnd > total-(i+1) {
						end = total
					} else {
						end = i + 1 + r.RelEnd
					}
				}
				spans = appendSpan(spans, span{max(1, i+1-ctx), min(total, end)})
				found = true
			}
			if !found {
				missed = append(missed, r.Text)
			}
		default:
			start, end := r.Start, r.End
			if start == lastLine {
				start = total
			}
			if end == lastLine {
				end = total
			}
			if start == unbounded {
				start = 1
			}
			if r.RelEnd > 0 && start <= total {
				// Compared before it is added: start+RelEnd overflows at a
				// large count, and a wrapped end is not a clamp.
				if r.RelEnd > total-start {
					end = total
				} else {
					end = start + r.RelEnd
				}
			}
			if end == unbounded || end > total {
				end = total
			}
			if start > total {
				missed = append(missed, fmt.Sprintf("%s (file has %d lines)", r.Text, total))
				continue
			}
			// Reachable only once the length is known, and only for a range
			// written with `$`: `$-5` resolves to 10-5 on a ten-line file.
			// Served, it printed lines 1-5 at exit 0 — content for an address
			// that cannot be satisfied.
			if end < start {
				missed = append(missed, fmt.Sprintf("%s ends before it starts (file has %d lines)", r.Text, total))
				continue
			}
			spans = append(spans, span{start, end})
		}
	}
	return merge(spans), missed
}

// appendSpan folds runs as a forward scan finds them. A range that starts
// earlier stays separate until merge puts all the ranges in order.
func appendSpan(in []span, s span) []span {
	if n := len(in); n > 0 && s.start >= in[n-1].start && s.start <= in[n-1].end+1 {
		in[n-1].end = max(in[n-1].end, s.end)
		return in
	}
	return append(in, s)
}

// merge owns its input, which is built for this call alone.
func merge(in []span) []span {
	if len(in) < 2 {
		return in
	}
	sort.Slice(in, func(i, j int) bool { return in[i].start < in[j].start })
	out := in[:1]
	for _, s := range in[1:] {
		out = appendSpan(out, s)
	}
	return out
}

// withNextLine extends each span that ends before the file does by its next
// line, and merges the spans that then touch (ADR-161).
func withNextLine(in []span, total int) []span {
	out := make([]span, 0, len(in))
	for _, s := range in {
		if s.end < total {
			s.end++
		}
		out = appendSpan(out, s)
	}
	return out
}

// spanSize counts the lines spans cover in ls, the file already split with its
// terminator eol and whether the text ends with it, and the bytes those lines hold,
// line endings included, the way lines.Split ends them: what a guarded spec
// would have served (ADR-169), up to maxLines when the read caps each spec.
func spanSize(ls []string, eol string, final bool, spans []span, maxLines *int) (n, size int) {
	for _, s := range spans {
		for i := s.start; i <= s.end; i++ {
			if maxLines != nil && n == *maxLines {
				return n, size
			}
			n++
			size += len(ls[i-1]) + len(eol)
			if i == len(ls) && !final {
				size -= len(eol)
			}
		}
	}
	return n, size
}

// preparedText borrows nothing from the reusable read buffer. Consecutive
// specs for one path can share a split and the raw SHA only after a fresh
// read returns byte-for-byte identical content.
type preparedText struct {
	raw, sha, eol string
	ls            []string
	final         bool
}

func (p *preparedText) prepare(b []byte, headerOnly bool) (ls []string, eol string, final bool, n int, sha string) {
	if headerOnly {
		return nil, "", false, lines.Count(b), seen.SHA(b)
	}
	if p.sha == "" || p.raw != string(b) {
		*p = preparedText{raw: string(b), sha: seen.SHA(b)}
		p.ls, p.eol, p.final = lines.Split(p.raw)
	}
	return p.ls, p.eol, p.final, len(p.ls), p.sha
}

// NamedFiles names up to five files and counts the rest (ADR-148, ADR-179).
func NamedFiles(names []string) string {
	shown := make([]string, len(names))
	for i, n := range names {
		shown[i] = ShownPath(n)
	}
	if len(shown) <= 5 {
		return strings.Join(shown, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(shown[:5], ", "), len(shown)-5)
}

// hintUnexpandedGlob explains an unreadable path that holds a glob
// metacharacter, and says nothing otherwise.
//
// "no such file or directory" for `internal/mcp/*.go` is true and answers the
// wrong question. The shape that produces it most often never reaches mrw at
// all: zsh refuses `internal/mcp/*.go:1-3` with "no matches found", because the
// address suffix means the pattern matches no file. Quoting is what a caller
// tries next, and quoting is what produces this message — so this is the second
// step of a wrong path, and the place to say where the right one is.
//
// It fires only on a path that ALREADY failed to open, so it is advice about a
// broken path rather than a claim about what the caller meant. A file whose
// name really does contain a star is served normally and never sees this.
// dirHint is the line after a directory's UNREADABLE refusal (ADR-015: a refusal
// names the fix): a directory is walked, not read. It names the fix in prose and
// prints no command line: no one quoting runs unchanged in sh, pwsh, cmd.exe and
// Git Bash (six review rounds of #591 found a new shell each time). A link names
// the directory it leads to, found as the walk finds it (Lstat that is not a
// directory, then rooted.Real), since a walk follows no link (ADR-096).
func dirHint(root, path, full string) string {
	fix := "a directory is walked, not read: give it"
	if li, err := os.Lstat(filepath.Join(root, path)); err == nil && !li.IsDir() {
		if abs, err := filepath.Abs(root); err == nil {
			if rel, err := filepath.Rel(rooted.Real(abs), rooted.Real(full)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				fix = "a link to the directory " + filepath.ToSlash(rel) + ", and a walk does not follow a link: give " + filepath.ToSlash(rel)
			}
		}
	}
	return "\n    (" + fix + " to mrw read --grep PATTERN for the lines that match, or --grep $ for every line.)"
}

// eatenSeparatorDepth and eatenSeparatorLists bound eatenSeparatorHint's search:
// at most four directory levels below the root, and 32 directory listings in all.
const (
	eatenSeparatorDepth = 4
	eatenSeparatorLists = 32
)

// eatenSeparatorHint is the line after a missing path's UNREADABLE refusal when a
// file under the root spells that path once its separators are removed (ADR-015:
// a refusal names the fix). In Git Bash an unquoted parsers\p.py reaches mrw as
// parsersp.py, the shell having taken the backslash as an escape. It names the
// file in prose and prints no command line, as dirHint does (#591). A path that
// already holds a separator gets nothing.
//
// The search is prefix-guided, so it stays cheap: from the root it enters only a
// directory whose name begins the text still unmatched, at most
// eatenSeparatorDepth levels deep and eatenSeparatorLists listings in all. It
// follows no link, as a walk does not (ADR-096), enters no .git, as a walk does
// not, and answers only with a regular file, the first in name order, that a
// read of it would not refuse. The line blames no shell, since a --files-from
// list or an MCP spec can lose a separator too.
func eatenSeparatorHint(root, path string) string {
	if path == "" || strings.ContainsAny(path, `/\`) {
		return ""
	}
	lists := 0
	var find func(dir, rel, rest string, depth int) string
	find = func(dir, rel, rest string, depth int) string {
		if depth > eatenSeparatorDepth || lists >= eatenSeparatorLists {
			return ""
		}
		lists++
		entries, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range entries {
			name := e.Name()
			if name == ".git" {
				continue // the walk does not enter it either (walk.go)
			}
			if !strings.HasPrefix(rest, name) {
				continue
			}
			if name == rest {
				// depth > 0 is not reachable as false: a name equal to the whole
				// path at the root means the path exists, and load gets here only
				// when it does not. It is a guard, and no test can kill it.
				if depth > 0 && e.Type().IsRegular() {
					if _, err := rooted.Resolve(root, rel+name); err == nil {
						return rel + name
					}
				}
				continue
			}
			if e.Type().IsDir() {
				if got := find(filepath.Join(dir, name), rel+name+"/", rest[len(name):], depth+1); got != "" {
					return got
				}
			}
		}
		return ""
	}
	if got := find(root, "", path, 0); got != "" {
		return "\n    (a path separator may have been lost, as a shell eats an unquoted backslash: did you mean " + got + "? quote the path, or use /)"
	}
	return ""
}

func hintUnexpandedGlob(path string) string {
	if !strings.ContainsAny(path, "*?[") {
		return ""
	}
	return "\n    (that path holds a glob your shell did not expand. An address suffix like" +
		" `:1-3` stops most shells matching, and quoting keeps the star literal." +
		" Use --grep to walk and serve in one call, or --files-from to pipe a list in.)"
}

var englishWordToken = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// isEnglishWordToken reports the shell-split class: a single token with no
// glob metacharacter. mrw sees arguments, not the shell (ADR-015 D4).
func isEnglishWordToken(path string) bool {
	if strings.ContainsAny(path, "*?[") {
		return false
	}
	return englishWordToken.MatchString(path)
}

// hintSplitRegexAddress is one hint per read invocation when two or more
// UNREADABLE paths looked like English-word tokens. A single missing nope.go
// stays silent.
func hintSplitRegexAddress() string {
	return "\n    (those paths look like a shell-split regex address. quoting the spec, or --grep, is the fix.)\n"
}
