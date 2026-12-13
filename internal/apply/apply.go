// Package apply turns a parsed plan into file writes.
//
// Two properties matter more than speed, and both come from the same failure:
// a read that returns nothing is visible, a write that changes nothing is not.
//
//  1. Every hunk is validated against the file on disk BEFORE anything is
//     written, and one failure aborts the whole run. A partially applied plan
//     is the worst outcome — worse than no change, because the caller believes
//     it succeeded.
//  2. Every hunk reports its own verdict. A four-hunk plan where one anchor
//     missed says which one, rather than printing success and moving on.
package apply

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"unicode"
	"unicode/utf8"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/lines"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/quote"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/refusal"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/regular"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/rooted"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
)

// Status is a hunk's verdict.
type Status string

// Hunk verdicts. Skipped means the hunk's file was not written: a sibling hunk
// failed validation or staging so nothing was written, or a later commit step
// failed and this hunk's file was never renamed into place or was put back
// (ADR-066). A hunk is ok when its file reached disk, or would have on a dry run.
const (
	StatusOK      Status = "ok"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)

// Seen is one file's entry in the read-before-modify ledger: the sha mrw last
// observed, and the line spans it actually served. It is internal/seen's own
// type, aliased so a caller can pass a ledger straight through without a
// conversion that could only ever be the identity.
type Seen = seen.Observation

// HunkResult is the per-hunk report. Reason is empty unless Status is failed.
type HunkResult struct {
	// singleLineCode and wrapTail are ADR-056's pricing inputs, set where
	// Balance is: an ok single-line replace on a non-prose path, and whether
	// --strict-balance would have refused it. Unexported: not receipt fields.
	singleLineCode bool
	wrapTail       bool
	// staleNumbered is ADR-200's mark: the hunk is a numbered candidate that
	// landed (a candidate with a line no read showed is refused, ADR-203, and
	// never reaches a result as ok). Counted, never acted on. Unexported: not a
	// receipt field.
	staleNumbered bool
	// newSpan is where a replace or insert put its body in the written file,
	// and quotedFile says every hunk on the file was licensed by a quote with
	// no fresh ledger entry behind it (ADR-190): the writer then records spans,
	// not ADR-005's whole-file licence. Unexported: not receipt fields.
	newSpan    [2]int
	quotedFile bool

	Path    string `json:"path"`
	Addr    string `json:"addr"`
	Op      string `json:"op"`
	Status  Status `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Removed int    `json:"removed"`
	Added   int    `json:"added"`
	SrcLine int    `json:"plan_line"`

	// RemovedFirst and RemovedLast are the first and last line a DELETE took,
	// both through trim, and empty for every other op. A BODYLESS delete is
	// the one edit that consumes a range while asserting nothing about it: a
	// replace's body is those lines' replacement, and an insertion consumes no
	// range at all. Two bounded strings — the same two whatever the size of
	// the range — are what make a wrong range visible in the receipt instead
	// of in the next build. A delete that carries an expected body (T2) has
	// already said what it believed was there; these report what was (ADR-008).
	//
	// Their PRESENCE in --json is keyed on the op, not on these being
	// non-empty: see MarshalJSON.
	RemovedFirst string `json:"removed_first"`
	RemovedLast  string `json:"removed_last"`

	// Echo is the opt-in pad (ADR-052): N lines after the new body, numbered
	// as they sit in the written file, so a surviving closer is visible.
	// Empty unless Options.EchoPad > 0. A closer here does not fail the hunk.
	Echo []string `json:"echo,omitempty"`

	// Balance is ADR-054's delimiter-balance delta: for an applied hunk on a
	// non-prose path, each family among `{}` `()` `[]` whose net count in the
	// original addressed lines differs from the net in the body, rendered as
	// `{ +1 → 0}`. Empty when every family matches, on a prose path, on a
	// failed or skipped hunk, and on create. It is visibility, not a
	// checker: the hunk stays ok. Naive rune counts — braces inside string
	// literals miscount, which is why this reports rather than refuses
	// (ADR-048), and a balanced insert in the wrong place is invisible to it.
	Balance string `json:"balance,omitempty"`

	// Closer is ADR-119's hint: on an applied replace, a line within the next
	// four non-blank lines after the body that repeats the body's last line,
	// when that line is a closer (a fence, `}`, `</div>`, `@endif`, …) that the
	// replaced range did not end in — the closer the file already had, which
	// the body may now duplicate. Judged on
	// the written file, as Echo is. Advice: the hunk stays ok, and
	// --strict-balance never refuses on it. Empty otherwise, and on a skipped
	// or failed hunk.
	Closer string `json:"closer,omitempty"`

	// Before and After are ADR-164's preview: the lines a replace hunk takes
	// out and the body that goes in, filled only under Options.Preview, for an
	// ok replace. Empty otherwise, so a real write's receipt is unchanged.
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`

	// Start is the first line of the span Before took out, in the file as it
	// was. Set with Before; not a receipt field.
	Start int `json:"-"`
	// Span is the range a line-after refusal resolved (first and last line of
	// the replace), for the surfaces that name the read: not a receipt field.
	Span [2]int `json:"-"`

	// Kind classifies a refusal the parser also makes, and the not-read
	// refusal, so a caller compares kinds instead of Reason's words (ADR-087).
	// Not a receipt field.
	Kind refusal.Kind `json:"-"`

	// BodyFrom, CopiedFirst and CopiedLast describe a from= copy (ADR-167):
	// the source span as PATH:A-B, and the first and last copied line through
	// trim, as removed_first does. Present on every from= hunk, whatever their
	// values, and on no other: see MarshalJSON. A refused copy discloses no
	// line.
	BodyFrom    string `json:"body_from,omitempty"`
	CopiedFirst string `json:"copied_first,omitempty"`
	CopiedLast  string `json:"copied_last,omitempty"`

	// fromForm marks a from= hunk; srcPath, srcStart and srcEnd are the span a
	// SourceNotRead refusal is about, for the surfaces that name the source.
	// Not receipt fields.
	fromForm         bool
	srcPath          string
	srcStart, srcEnd int
}

// Source is the file and span a from= refusal is about (ADR-167): ok is false
// for a hunk that is not one, or whose source never resolved to a span.
func (h HunkResult) Source() (path string, start, end int, ok bool) {
	return h.srcPath, h.srcStart, h.srcEnd, h.fromForm && h.srcEnd > 0
}

// MarshalJSON emits removed_first/removed_last on a delete hunk and on no
// other, which is what the contract promises.
//
// `omitempty` cannot express that. It keys on the VALUE, so a delete that
// removed blank lines — a common edit — marshalled with neither field, leaving
// a consumer unable to tell it from a replace, while the human receipt line
// (keyed on the op) said `from "" to ""`. The two surfaces disagreed for the
// one delete whose bounds are least self-evident.
func (h HunkResult) MarshalJSON() ([]byte, error) {
	type wire HunkResult // no methods, so no recursion
	// AND applied. The bounds are only ever populated in the splice, which
	// runs for hunks that landed — so a failed or skipped delete would
	// otherwise marshal the pair as "" and be indistinguishable from a
	// successful delete of blank lines, which is the one case this exists to
	// make legible. Presence now means "this delete removed these lines" on
	// both surfaces (PR #11 review, N3).
	if h.Op == "delete" && h.Status == StatusOK {
		return marshalLiteral(wire(h))
	}
	// body_from, copied_first and copied_last are keyed on the FORM, as the
	// delete pair is on the op: a pointer is present when set, empty or not
	// (ADR-167). marshalLiteral keeps <, > and & literal (issue #496).
	out := struct {
		wire
		RemovedFirst string  `json:"removed_first,omitempty"`
		RemovedLast  string  `json:"removed_last,omitempty"`
		BodyFrom     *string `json:"body_from,omitempty"`
		CopiedFirst  *string `json:"copied_first,omitempty"`
		CopiedLast   *string `json:"copied_last,omitempty"`
	}{wire: wire(h)}
	if h.fromForm {
		out.BodyFrom, out.CopiedFirst, out.CopiedLast = &h.BodyFrom, &h.CopiedFirst, &h.CopiedLast
	}
	return marshalLiteral(out)
}

// marshalLiteral is json.Marshal that writes <, > and & as themselves. A
// Marshaler's output reaches the encoder already escaped, so the CLI's
// SetEscapeHTML(false) cannot undo it: a failed hunk's reason still showed
// the escape sequence for > (issue #496). The MCP encoder still escapes whatever it is
// handed, so that surface's bytes do not change.
func marshalLiteral(v any) ([]byte, error) {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(sb.String(), "\n")), nil
}

// FileResult reports one file's outcome, including the SHA-256 it had before
// and after, so a caller can chain a later plan onto this one's result.
type FileResult struct {
	Path      string `json:"path"`
	Created   bool   `json:"created,omitempty"`
	Written   bool   `json:"written"`
	SHABefore string `json:"sha_before,omitempty"`
	SHAAfter  string `json:"sha_after,omitempty"`
	LinesFrom int    `json:"lines_before"`
	LinesTo   int    `json:"lines_after"`
	// Removed is true when this path was unlinked, or was the source of a rename.
	Removed bool `json:"removed,omitempty"`
	// RenamedTo is the dest path of a rename, root-relative.
	RenamedTo string `json:"renamed_to,omitempty"`
	// Target is the file a write through an in-root symlink changed, when it
	// is not Path: ADR-005 §2 follows the link, and ADR-076 names where it led.
	// Root-relative; absent otherwise.
	Target string `json:"target,omitempty"`
	// Spans and QuotedOnly carry what the writer records for a file whose
	// hunks a quote alone licensed (ADR-190): the lines written, in the new
	// file's numbering, in place of a whole-file licence. Not receipt fields.
	Spans      [][2]int `json:"-"`
	QuotedOnly bool     `json:"-"`
	// NotProduced is set on a moved link, whose destination may read bytes
	// mrw did not write: its target is not read, the record carries no
	// content fields, and it licenses nothing (#712). Not a receipt field.
	NotProduced bool `json:"-"`
	// NotHeld and NotHeldWhy are set on a file whose path, after a failed commit's
	// undo, is missing or holds something other than the bytes mrw wrote
	// (ADR-209 Decision 6): its record stays written, its hunks are failed with the
	// reason, and the ledger does not record it. Not receipt fields.
	NotHeld    bool   `json:"-"`
	NotHeldWhy string `json:"-"`
}

// Result is the whole run's receipt.
type Result struct {
	Root    string       `json:"root"`
	DryRun  bool         `json:"dry_run"`
	Applied bool         `json:"applied"`
	Files   []FileResult `json:"files"`
	Hunks   []HunkResult `json:"hunks"`
	Failed  int          `json:"failed"`
	// Advisories is how many ok hunks carry a Balance (ADR-055): the count
	// the summary line and every receipt consumer read, so a row that
	// reports without failing is not invisible to a caller who reads only
	// the summary. Skipped and failed hunks contribute nothing.
	Advisories int `json:"advisories"`
	// Hints is how many ok hunks carry a Closer (ADR-119). It is separate from
	// Advisories, which ADR-111 keeps meaning balance rows, so the pattern line
	// and the strict-balance pricing do not move. Absent when zero.
	Hints int `json:"hints,omitempty"`
	// DirsCreated names the directories a create or a rename made because they
	// were not there, root-relative and parents first (ADR-076). Absent when
	// none were made, and on a dry run, which makes none.
	DirsCreated []string `json:"dirs_created,omitempty"`
	// LeftBehind names what this run made in the tree and did not take away,
	// root-relative (ADR-105): a temp file or a directory whose removal
	// failed, a probe that could not be removed, or an aside kept as a
	// recovery file. A directory still holding something is not named —
	// whatever is in it is named itself, or is not mrw's. Absent when nothing
	// was left, which is every run whose cleanups succeeded.
	LeftBehind []string `json:"left_behind,omitempty"`
	// SyncNote says, when it is present, that a sync this write asked for is not
	// supported by the volume the files are on, so they are synced as far as the
	// volume allows and a power loss can still lose them (ADR-210): a drain
	// answered ENOTSUP on macOS, or a directory flush answered "not supported"
	// on Windows. The write landed; this is not an error. Absent otherwise.
	SyncNote string `json:"sync_note,omitempty"`
	// StrictSingleLine and StrictWouldRefuse feed ADR-056's pricing of
	// --strict-balance and are NOT receipt fields: the balance rows already
	// show the hunks. StrictSingleLine counts ok single-line replaces on
	// non-prose paths (what the flag looks at); StrictWouldRefuse counts
	// those the flag would have refused. Both are zero when the flag is on,
	// because a refused hunk is not ok.
	StrictSingleLine  int `json:"-"`
	StrictWouldRefuse int `json:"-"`
	// StaleNumbered is ADR-200's count, and like the two above NOT a receipt
	// field: the validated hunks that are numbered candidates (a numbered
	// address, no anchor=, a file mrw wrote and holds whole). Since ADR-203 a
	// candidate whose line no read showed is refused, so every one counted here
	// addressed a shown line.
	StaleNumbered int `json:"-"`
}

// pending is one file the run is about to commit: a content write, an unlink,
// or a rename. Declared at package scope so commitPathOps can see it.
type pending struct {
	file     FileResult
	out      text
	full     string
	unlink   bool
	renameTo string // absolute dest; empty if not a rename
	destRel  string // root-relative dest
	// edited marks the rename of a file this plan also edits (ADR-114): its
	// content pending lands the edit first, and this one moves the result,
	// rewriting the source's record rather than adding a second.
	edited bool
	// seen is the target as validation stat'ed it, its file ID loaded then;
	// nil for a file the plan creates (ADR-106).
	seen fs.FileInfo
	// src is the entry an unlink or a rename acts on, as validation lstat'ed it,
	// its file ID loaded then; nil when it could not be read. A rename of a file the
	// plan also edits carries none, since its edit replaces it (#730).
	src fs.FileInfo
}

// hunk is the subset of plan.Hunk this package needs. It is declared here so
// apply does not import plan: the engine is testable with hand-built hunks, and
// the plan format can change without touching the write path.
type hunk struct {
	Path   string
	Start  int // resolved, 1-based
	End    int // resolved, 1-based inclusive; equals Start-1 for insertions
	Op     string
	Body   []string
	SHA    string
	Lines  int
	Anchor string
	// Occurrence carries plan.Hunk.Occurrence (ADR-118): pick the Nth match of
	// StartPat, every match before it served.
	Occurrence int
	// Quote carries plan.Hunk.Quote (ADR-190): the mark that says the SEARCH
	// block quoted the lines this replace covers. planFile verifies it.
	Quote string

	// StartPat and EndPat are ADR-013's pattern address, carried through
	// unresolved. Resolution happens in the loop below, against the ORIGINAL
	// file, and the resolved span then meets the ledger check like any other.
	StartPat *regexp.Regexp
	EndPat   *regexp.Regexp
	// RelEnd carries plan.Addr.RelEnd — the `A,+N` form (ADR-026) — and is
	// applied once the start has resolved and the file's length is known.
	RelEnd int
	// CountedBody carries plan.Hunk.CountedBody — whether the caller DECLARED a
	// body= count (ADR-027). Without it here, a direct Apply caller could
	// create an empty file with no body at all, which is what the parser
	// refuses; plan.validate protects the CLI, the MCP server and the curve
	// scorer, and this protects everyone else. Same shape as the RelEnd check
	// above, and found the same way.
	CountedBody bool
	// SrcOp and SrcAddr are the op and address exactly as the caller wrote
	// them. Every verdict echoes these rather than the resolved form, so a
	// report line can be matched back to the plan line that produced it.
	SrcOp   string
	SrcAddr string
	SrcLine int
	Index   int
	// staleNumbered carries ADR-200's mark to the result, and staleLine is the
	// first addressed line no read has shown (ADR-203), which the overlap check
	// lets through to a refusal.
	staleNumbered bool
	staleLine     int
}

// resolveTo returns a copy of h with its address and op rewritten to the form
// the splicer works in, keeping the caller's own wording for the verdict.
func (h hunk) resolveTo(start, end int, op string) hunk {
	h.Start, h.End, h.Op = start, end, op
	return h
}

// Input is one hunk as the caller describes it, with addresses still unresolved
// (EOF sentinels intact).
type Input struct {
	Path        string
	Start       int
	End         int
	Op          string
	Body        []string
	SHA         string
	Lines       int
	Anchor      string
	StartPat    *regexp.Regexp
	EndPat      *regexp.Regexp
	RelEnd      int
	CountedBody bool
	Occurrence  int
	Quote       string
	SrcLine     int
	// Index is retained for historical test fixtures. Apply assigns positions
	// from the input slice so each verdict has a distinct slot.
	Index int
	// From, if set, makes the body the lines FromStart..FromEnd of that file as
	// it is on disk before the plan (ADR-167), in place of Body. The span is
	// numeric: FromEnd may be EOF, FromStart may be EOF for the last line, and
	// FromRelEnd is the `A,+N` form. It is licensed by its own gate, which no
	// Force waives.
	From       string
	FromStart  int
	FromEnd    int
	FromRelEnd int
	// Pointer is the working-set pointer (@N) the caller expanded into Path, as
	// typed, or empty when Path was typed. Only a refusal of a rooted Path reads
	// it, to say which entry holds the spelling (ADR-215 Decision 5).
	Pointer string
}

// EOF mirrors plan.EOF; resolution happens here because only this package knows
// how long the file actually is.
const EOF = -1

// Options controls one Apply run.
type Options struct {
	// DryRun validates and computes the result without writing.
	DryRun bool

	// Seen maps a path to what mrw last OBSERVED of it: the whole-file sha, and
	// the line spans actually served to the caller. When it is non-nil, a hunk
	// touching an EXISTING file is refused unless mrw has seen that file's
	// current contents — because the path is absent from the ledger, because
	// what is on disk no longer matches what was recorded, or because the lines
	// the hunk addresses were never rendered.
	//
	// This is the read-before-modify guarantee. A range address like "42-58"
	// only means something in the version of the file those numbers were
	// counted in, and only to a caller who counted them — so a read that
	// printed nothing, or printed somewhere else, licenses nothing here.
	//
	// A nil ledger disables the check entirely, which is what the engine's own
	// tests use — they construct the file and the hunks in the same breath.
	Seen map[string]Seen

	// Force bypasses the Seen check. The escape hatch, not the habit.
	Force bool

	// NoForce says the caller's surface has no Force (ADR-128): mrw_write takes
	// none, so a refusal there does not advise passing it.
	NoForce bool

	// EchoPad is how many lines after an applied body to attach on the
	// hunk's Echo. 0 (the default) attaches nothing. Not a checker: a
	// closer in the pad does not fail the hunk (ADR-052).
	EchoPad int

	// StrictBalance (ADR-055, opt-in) refuses a single-line replace on a
	// non-prose path whose consumed line has a non-zero delimiter net that
	// the body does not match — the wrap-tail signature. A refusal is a
	// failed hunk: siblings skip, nothing is written. Off by default; the
	// same hunk then applies with a balance row.
	StrictBalance bool

	// Preview fills HunkResult.Before and After for each ok replace hunk
	// (ADR-164). A plan maker's dry run sets it; nothing else does.
	Preview bool

	// Computed says mrw made the plan from the file as it is in this call
	// (--sub, --rewrite, a foreign format): its numbers are the file's own, so
	// ADR-200 does not count its hunks as numbered candidates.
	Computed bool

	// SameCallRewrite marks a plan made by `--ast-grep P --rewrite R` in this very
	// call: its spans are the matches mrw found, and the plan maker licensed the
	// line after each (ADR-208 Decision 3). A plan from `read --rewrite`, written
	// by a later call, is not marked.
	SameCallRewrite bool

	// RemedyRoot is the checkout as the command line named it, when that is not
	// the working directory: the read a refusal tells the caller to make is
	// pasted where the caller is, so it names the root (`mrw --root DIR read ...`).
	// Empty when the root is the working directory, or the surface has no
	// command line (MCP).
	RemedyRoot string

	// NoShowing says reads in this caller's session record no showing (ADR-218,
	// MRW_SHOWN=off): a program stands between mrw's output and the reader who
	// writes the plan. A number alone is then refused on any line with no
	// recorded showing, on a partial licence too, and a refusal that rests on a
	// showing names a remedy that needs no read. The CLI sets it; MCP does not.
	NoShowing bool

	// aliases is the ledger's spellings, found once per apply: set by apply.
	aliases *seen.AliasIndex
}

// Apply validates every hunk against the working tree rooted at root and, if
// all of them pass and opt.DryRun is false, writes the results. It returns a
// receipt in every case; err is non-nil only for an I/O failure that made the
// verdict itself unknowable.
//
// The advisory count is taken here, once, over whatever the run returned —
// apply has several return points (refused plan, dry run, staging failure,
// success) and a count taken at one of them is a count the others forget
// (ADR-055).
func Apply(root string, in []Input, opt Options) (Result, error) {
	res, err := apply(root, in, opt)
	for _, h := range res.Hunks {
		// ADR-200 Decision 2: the marks are those of every hunk that passed
		// validation, whatever became of it at commit. A guard at validation
		// would have stopped the whole plan, so a partial commit whose marked
		// hunk never reached disk still counts. A plan that failed validation
		// lands nothing and is not counted by the writer.
		if h.staleNumbered {
			res.StaleNumbered++
		}
		if h.Status != StatusOK {
			continue
		}
		if h.Balance != "" {
			res.Advisories++
		}
		if h.Closer != "" {
			res.Hints++
		}
		if h.singleLineCode {
			res.StrictSingleLine++
		}
		if h.wrapTail {
			res.StrictWouldRefuse++
		}
	}
	return res, err
}

func apply(root string, in []Input, opt Options) (Result, error) {
	if opt.Seen != nil {
		opt.aliases = seen.NewAliasIndex(root, opt.Seen, aliasStatFn)
	}
	dryRun := opt.DryRun
	res := Result{Root: root, DryRun: dryRun}

	byPath := map[string][]hunk{}
	var order []string
	dirSpelled := map[string]dirSpelling{}
	// The hunk's identity is its POSITION in the plan, not the Index the caller
	// filled in: two inputs sharing an Index would share a slot in the verdict
	// map, and one hunk's report would silently become another's.
	// ADR-167: a from= hunk's body is read from the source NOW, before anything
	// is validated or written, so it is the original's lines whatever else the
	// plan does to the source; a source the caller was not served is a failed
	// hunk, handled below.
	//
	// ADR-215: a rooted path is refused first, before anything is looked up or
	// loaded, and the refusal ends the run as a refused source does.
	copies, srcFails := map[int]copied{}, rootedPlanPaths(root, in)
	if len(srcFails) == 0 {
		copies, srcFails = resolveSources(root, in, opt)
	}
	for n, i := range in {
		// One file, one key. The path is cleaned so that two spellings of the
		// same file — "a.go" and "./a.go" — are one entry here and one entry
		// in the seen ledger, which is keyed the same way. Without it a file
		// read under one spelling is refused as unread under the other.
		p := filepath.Clean(i.Path)
		if _, ok := dirSpelled[p]; !ok && rooted.SpelledAsDirectory(i.Path) {
			dirSpelled[p] = dirSpelling{raw: i.Path, index: n}
		}
		if _, seen := byPath[p]; !seen {
			order = append(order, p)
			// Generated plans group their hunks by file. Reserve this run
			// once rather than repeatedly copying its bodies and metadata.
			next := n + 1
			for next < len(in) && in[next].Path == i.Path {
				next++
			}
			byPath[p] = make([]hunk, 0, next-n)
		}
		body := i.Body
		if c, ok := copies[n]; ok {
			body = c.body
		}
		byPath[p] = append(byPath[p], hunk{
			Path: p, Start: i.Start, End: i.End, Op: i.Op, Body: body,
			SHA: i.SHA, Lines: i.Lines, Anchor: i.Anchor,
			StartPat: i.StartPat, EndPat: i.EndPat, RelEnd: i.RelEnd, Occurrence: i.Occurrence, CountedBody: i.CountedBody, Quote: i.Quote,
			SrcOp: i.Op, SrcAddr: srcAddrOf(i), SrcLine: i.SrcLine, Index: n,
		})
	}

	var (
		writes []pending
		// failed holds files the plan addressed but could not validate. They
		// are reported alongside the rest so the receipt names every file the
		// run was about to touch, not only the survivors.
		failed  []FileResult
		results = make(map[int]HunkResult, len(in))
	)

	// reportAddressed fills res.Files with every file the plan addressed, in
	// plan order, none of them marked written.
	//
	// Both abort paths need it and for the same reason: ADR-001 rule 3 says
	// every file the plan addressed appears in the receipt, written or not. A
	// receipt naming only the files that validated — or only the one whose
	// staging failed — is a narrower promise than the rule makes, and leaves
	// the caller unable to tell an untouched sibling from a file the plan
	// never mentioned.
	reportAddressed := func() {
		addressed := make(map[string]FileResult, len(writes)+len(failed))
		for _, w := range writes {
			addressed[w.file.Path] = w.file
		}
		for _, f := range failed {
			addressed[f.Path] = f
		}
		for _, p := range order {
			if f, ok := addressed[p]; ok {
				f.Written = false
				res.Files = append(res.Files, f)
			}
		}
	}

	// A refused source ends the run here, as any failed hunk does: every other
	// hunk reports skipped and nothing is written (ADR-001). The files are
	// still reported as addressed (rule 3).
	loopOrder := order
	if len(srcFails) > 0 {
		loopOrder = nil
		for _, p := range order {
			failed = append(failed, FileResult{Path: p})
		}
		for n, r := range srcFails {
			results[n] = r
		}
	}

	// ONE FILE, ONE SPELLING. byPath keys on the cleaned path STRING, and two
	// strings can name one inode: Same.txt and same.txt on a case-insensitive
	// filesystem, or a symlink and its target anywhere. Grouped as two files,
	// both would stage a copy of the same bytes and the second rename would
	// replace the first — two hunks reported ok, one of them silently undone
	// (ADR-021, measured 2026-09-04). So every file is stat'ed once as it is
	// resolved and compared with os.SameFile against the files already
	// grouped: the filesystem's own answer, as issue #47 chose for the ledger,
	// with nothing folded. Only an EXISTING file has an inode to compare; names
	// that do not exist yet are compared by case in foldClashes (ADR-071).
	unlinked := map[string]bool{}
	produced := map[string]bool{}
	destCount := map[string]int{}
	for _, i := range in {
		p := filepath.Clean(i.Path)
		if i.Op == "unlink" {
			unlinked[p] = true
		}
		if i.Op != "unlink" && i.Op != "rename" {
			produced[p] = true
		}
		if i.Op == "rename" && len(i.Body) == 1 {
			if d := filepath.Clean(i.Body[0]); d != "" && d != "." { // the body line as written (ADR-069)
				destCount[d]++
			}
		}
	}
	// loadErr is the first failure to load a file that no refusal names (a
	// directory, an I/O error). It is still exit 2, but it is carried on its
	// hunk and the other files are still judged, so the receipt keeps every
	// verdict: returned at once, it left the receipt with none (#703).
	var loadErr error
	var (
		nest  *nesting
		clash map[int]string
	)
	if len(srcFails) == 0 {
		nest = newNesting(root, in)
		clash = foldClashes(in, existsUnder(root))
	}
	seenFiles := groupedFiles{planned: len(order)}
	for _, path := range loopOrder {
		hs := byPath[path]
		// ADR-076: a trailing separator names a directory, and the clean above
		// dropped it, so `@@ a.txt/` edited a.txt at exit 0. A plan names files,
		// so the spelling is refused whether or not the path exists.
		if spelled, ok := dirSpelled[path]; ok {
			// The refusal is carried by the hunk that spelled it (review of
			// #237): the first hunk of the file may be a sibling that did not.
			at := 0
			for k, h := range hs {
				if h.Index == spelled.index {
					at = k
				}
			}
			refuseFile(results, path, hs, at, fmt.Sprintf("%s %v; a plan edits files — name the file itself", spelled.raw, rooted.ErrNotADirectory))
			failed = append(failed, FileResult{Path: path})
			continue
		}
		full, err := resolve(root, path)
		if err != nil {
			// A path that leaves the root is refused per hunk rather than
			// aborting the run, so the receipt still reports every other file.
			for _, h := range hs {
				results[h.Index] = HunkResult{
					Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine,
					Status: StatusFailed, Reason: err.Error(),
				}
			}
			failed = append(failed, FileResult{Path: path})
			continue
		}
		afterTargetResolveFn()
		// ADR-071: a name that differs only by case from one an earlier hunk
		// leaves on disk, where one of the two does not exist yet. One refusal,
		// on the hunk that collides; the file's other hunks skip.
		if at := clashAt(hs, clash); at >= 0 {
			for i, h := range hs {
				r := HunkResult{Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine, Status: StatusSkipped}
				if i == at {
					r.Status, r.Reason = StatusFailed, clash[h.Index]
				}
				results[h.Index] = r
			}
			failed = append(failed, FileResult{Path: path})
			continue
		}
		var seen fs.FileInfo
		if info, statErr := statHeld(root, full); statErr == nil {
			// ADR-106: kept for the identity recheck before commit. On Windows
			// os.SameFile reads a file ID lazily, by name, when it compares, so
			// the ID is loaded now — at the moment validation read the file.
			seen = info
			// ADR-107: a load that fails leaves the ID to be read lazily at
			// comparison — the blindness loading it now exists to avoid — so
			// the file is refused. On darwin and Linux this cannot fail.
			if !sameFileFn(info, info) {
				refuseFile(results, path, hs, 0, identityRefusal(root, path, full))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			// ADR-107: apply reads the file whole below, before its licence is
			// checked, so a file over the limit read refuses is refused here,
			// on its hunk, before it is read.
			if info.Mode().IsRegular() && info.Size() > maxLoadBytes {
				refuseFile(results, path, hs, 0, fmt.Sprintf("%s is %d bytes, over the %d-byte limit mrw edits (ADR-104, ADR-107)", path, info.Size(), maxLoadBytes))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			// ADR-073: a FIFO, a socket or a device named in a plan blocked the
			// write in os.ReadFile below. It is refused before it is opened.
			if !info.Mode().IsRegular() && !info.IsDir() {
				refuseFile(results, path, hs, 0, fmt.Sprintf("%s is %s", path, lines.NotRegular))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			// ADR-076: a read-only mark is a statement by whoever set it. A
			// replace renames a new file over it and an unlink removes the
			// entry, and neither needs the file to be writable, so both went
			// through at exit 0.
			if ro := readOnlyFor(path, full, info, hs); ro != "" {
				refuseFile(results, path, hs, 0, ro)
				failed = append(failed, FileResult{Path: path})
				continue
			}
			if prior, dup := seenFiles.add(groupedFile{path: path, info: info, line: hs[0].SrcLine}); dup {
				// One refusal per file, carried by its FIRST hunk (ADR-021
				// Decision 3); the file's other hunks are skipped, which is
				// how ADR-001 rule 3 has every sibling of a failure report.
				// Marking them all failed would count one refusal several
				// times in the receipt.
				for i, h := range hs {
					r := HunkResult{Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine, Status: StatusSkipped}
					if i == 0 {
						r.Status = StatusFailed
						r.Reason = fmt.Sprintf("%s names the same file as %s (plan line %d); one file, one spelling per plan",
							path, asPlan(prior.path), prior.line)
					}
					results[h.Index] = r
				}
				failed = append(failed, FileResult{Path: path})
				continue
			}
		}
		// #744 review: the entry's identity is taken before the bytes are read and
		// compared with the one taken after, so a file replaced in between is not
		// judged by the sha of the old bytes and the identity of the new file.
		pre, _ := os.Lstat(resolvedAt(full))
		if pre != nil {
			_ = sameFileFn(pre, pre) // loads the file ID now, where it is read lazily
		}
		orig, existed, err := loadFn(root, full)
		// ADR-107: a file that grew past the limit after its size was taken is
		// refused on its hunk like one that was over it then, so the receipt
		// keeps every verdict (the Codex review of #302).
		var over errOverLoadLimit
		if errors.As(err, &over) {
			refuseFile(results, path, hs, 0, fmt.Sprintf("%s: %v", path, err))
			failed = append(failed, FileResult{Path: path})
			continue
		}
		// ADR-109: a file swapped for a FIFO, a socket or a device after the
		// check above is refused on its hunk too, with ADR-073's words.
		if errors.Is(err, regular.ErrNotRegular) {
			refuseFile(results, path, hs, 0, fmt.Sprintf("%s is %s", path, lines.NotRegular))
			failed = append(failed, FileResult{Path: path})
			continue
		}
		// ADR-125: a failure to open the file whose cause mrw can name — a
		// permission, another process holding it, a name the system refuses —
		// is refused on its hunk, so the receipt keeps every verdict. Returned
		// bare, it printed one line at exit 2 and no receipt. Any other failure
		// (a directory, an I/O error) stays the exit-2 failure it was.
		if err != nil && causeOf(err) != "" {
			refuseFile(results, path, hs, 0, openRefusal(path, err))
			failed = append(failed, FileResult{Path: path})
			continue
		}
		// ADR-199: a path below something that is not a directory cannot be
		// opened (macOS and Linux: "not a directory", which causeOf does not
		// name) or is reported as missing (Windows). It is a fact about the
		// plan and the tree, so it is a failed hunk. Only a path that could
		// not be found is looked at, after the boundary, the clash and
		// same-file refusals above.
		if err != nil || !existed {
			if why := belowAFile(root, path, full); why != "" {
				refuseFile(results, path, hs, 0, why)
				failed = append(failed, FileResult{Path: path})
				continue
			}
		}
		if err != nil {
			e := fmt.Errorf("%s: %w", path, err)
			if loadErr == nil {
				loadErr = e
			}
			refuseFile(results, path, hs, 0, e.Error())
			failed = append(failed, FileResult{Path: path})
			continue
		}
		// ADR-073: a line edit to a file mrw cannot split into lines — a UTF-16
		// or UTF-32 byte-order mark, or a NUL in its first 8 KiB — rewrote it at
		// exit 0 with its encodings mixed. unlink and rename do not split it.
		// The refusal is carried by the hunk that would split the file, and the
		// receipt reports the file as it is (review of #230).
		if at := lineEditAt(hs); orig.foreign != "" && at >= 0 {
			refuseFile(results, path, hs, at, fmt.Sprintf("%s %s: mrw edits UTF-8 text line by line, and a line edit would corrupt it", path, orig.foreign))
			failed = append(failed, FileResult{Path: path, LinesFrom: len(orig.lines), SHABefore: shaOf(orig)})
			continue
		}

		fr := FileResult{Path: path, LinesFrom: len(orig.lines)}
		if existed {
			fr.SHABefore = shaOf(orig)
		}

		out, ok, kind := planFile(root, path, full, hs, orig.lines, orig.final, existed, fr.SHABefore, opt, unlinked, produced, destCount, nest, results)
		if !ok {
			// The plan ADDRESSED this file even though nothing will be written
			// to it. Dropping it here is how a two-file plan reported one file
			// and left the failing one out of --json's files[] — the caller
			// then under-reads how much the run was about to touch.
			failed = append(failed, fr)
			continue
		}
		for _, h := range hs {
			if r := results[h.Index]; r.quotedFile {
				fr.QuotedOnly = true
				if r.newSpan[0] > 0 {
					fr.Spans = append(fr.Spans, r.newSpan)
				}
			}
		}
		switch kind {
		case "unlink":
			src, ok := lstatSource(full)
			if !ok {
				refuseFile(results, path, hs, 0, identityRefusal(root, path, full))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			if why := entryDrift(pre, src); why != "" {
				refuseFile(results, path, hs, 0, fmt.Sprintf("%s changed while mrw read it: %s; read it again and send the plan again", path, why))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			writes = append(writes, pending{file: fr, full: full, unlink: true, src: src})
			continue
		case "rename":
			destRel := filepath.Clean(hs[0].Body[0]) // not TrimSpace: "d " is a name (ADR-069)
			destFull, err := resolve(root, destRel)
			if err != nil {
				for _, h := range hs {
					results[h.Index] = HunkResult{
						Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine,
						Status: StatusFailed, Reason: reasonOf(err, destRel),
					}
				}
				failed = append(failed, fr)
				continue
			}
			fr.RenamedTo = destRel
			src, ok := lstatSource(full)
			if !ok {
				refuseFile(results, path, hs, 0, identityRefusal(root, path, full))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			if why := entryDrift(pre, src); why != "" {
				refuseFile(results, path, hs, 0, fmt.Sprintf("%s changed while mrw read it: %s; read it again and send the plan again", path, why))
				failed = append(failed, FileResult{Path: path})
				continue
			}
			writes = append(writes, pending{file: fr, out: orig, full: full, renameTo: destFull, destRel: destRel, src: src})
			continue
		}
		// ADR-114: a file this plan edits and renames lands its edit through
		// the ordinary content commit, then moves; the destination is resolved
		// now, from the rename hunk itself (not hs[0], which may be an edit).
		var moveTo *pending
		if kind == "editrename" {
			var rh hunk
			for _, h := range hs {
				if h.Op == "rename" {
					rh = h
				}
			}
			destRel := filepath.Clean(rh.Body[0])
			destFull, err := resolve(root, destRel)
			if err != nil {
				for _, h := range hs {
					results[h.Index] = HunkResult{
						Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine,
						Status: StatusFailed, Reason: reasonOf(err, destRel),
					}
				}
				failed = append(failed, fr)
				continue
			}
			moveTo = &pending{full: full, renameTo: destFull, destRel: destRel, edited: true}
		}
		fr.Created = !existed
		// A file created by a plan always ends with a newline, and so does one
		// that held no lines: it had no last line whose terminator could be
		// kept (ADR-076). An edited file keeps whatever it had, so mrw never
		// silently adds or strips one.
		final := orig
		final.final = orig.final || !existed || len(orig.lines) == 0
		// ADR-214 Decision 4: a marked file an edit leaves with no lines is the
		// mark alone, with no terminator.
		if len(out) == 0 && hasMark(orig.lines) {
			out, final.final = []string{utf8Mark}, false
		}
		final = final.with(out)
		fr.LinesTo = landedLines(final, hasMark(orig.lines))
		fr.SHAAfter = shaOf(final)
		writes = append(writes, pending{file: fr, out: final, full: full, seen: seen})
		if moveTo != nil {
			moveTo.out = final
			moveTo.file = fr
			moveTo.file.RenamedTo = moveTo.destRel
			writes = append(writes, *moveTo)
		}
	}

	if len(in) > 0 {
		res.Hunks = make([]HunkResult, 0, len(in))
	}
	for n, i := range in {
		r, ok := results[n]
		if !ok {
			r = HunkResult{Path: filepath.Clean(i.Path), Op: i.Op, SrcLine: i.SrcLine, Status: StatusOK}
			// A row no validation reached (a run the preflight or a source
			// refused first) echoes the address as written, as its failed
			// sibling does: /needle/ and 3,+1 are not their numeric bounds.
			r.Addr = srcAddrOf(i)
		}
		if c, has := copies[n]; has {
			r.fromForm, r.BodyFrom = true, c.span
			// A refused hunk discloses no copied line, whatever refused it
			// (ADR-167 Decision 4); a skipped one is cleared by clearWriteRows.
			if r.Status == StatusOK {
				r.CopiedFirst, r.CopiedLast = c.first, c.last
			}
		} else if i.From != "" && !r.fromForm {
			// A run another hunk refused before the sources were resolved
			// (ADR-215's preflight): the row still names its copy (ADR-167).
			r.fromForm, r.BodyFrom = true, filepath.Clean(i.From)+":"+fromAddrString(i)
		}
		if r.Status == StatusFailed {
			res.Failed++
		}
		res.Hunks = append(res.Hunks, r)
	}
	if res.Failed > 0 {
		for i := range res.Hunks {
			if res.Hunks[i].Status == StatusOK {
				res.Hunks[i].Status = StatusSkipped
				// A pad describes a write. Skip means nothing was written,
				// so leaving Echo would report the original tail (or a
				// sibling's closer) as if the hunk had landed (ADR-052).
				// Balance is the same kind of claim about a write that did
				// not happen, and it was left in place until ADR-055 T1's
				// test asked (ADR-054 T2 said skip omits it; nothing pinned it).
				res.Hunks[i].clearWriteRows()
			}
		}
		reportAddressed()
		return res, loadErr
	}

	if dryRun {
		// ADR-114: an edited rename is listed once, as its content record
		// naming where it would move.
		movedTo := map[string]string{}
		for _, w := range writes {
			if w.edited {
				movedTo[w.file.Path] = w.destRel
			}
		}
		for _, w := range writes {
			if w.edited {
				continue
			}
			f := w.file
			if d, ok := movedTo[f.Path]; ok && w.renameTo == "" {
				f.RenamedTo = d
			}
			res.Files = append(res.Files, f)
		}
		res.Applied = false
		return res, nil
	}

	// TWO PHASES: stage every file beside its target, then rename them all.
	//
	// A write-then-next-file loop left the tree PARTIALLY APPLIED when a later
	// file could not be written: the files before it were already renamed into
	// place, the caller saw a bare "permission denied" and no receipt at all,
	// and — because the ledger is recorded from the returned receipt — mrw then
	// refused the next edit to a file it had changed itself, reporting it as
	// "changed since mrw last saw it". ADR-001 rule 2 says one failure aborts
	// the run; staging is what makes that hold against a FILESYSTEM failure and
	// not only a validation one.
	//
	// Staging is where the realistic failures land — an unwritable directory,
	// a read-only mount, ENOSPC — and at that point nothing has been renamed,
	// so the abort leaves the tree as it found it: temp files unlinked and
	// any directories staging created removed with them. Only the rename loop
	// can still leave it partial, and a rename that fails says which files
	// were already written rather than leaving the caller to find out.
	var content, pathOps []pending
	for _, w := range writes {
		if w.unlink || w.renameTo != "" {
			pathOps = append(pathOps, w)
		} else {
			content = append(content, w)
		}
	}
	staged := make([]staged, 0, len(content))
	// The root as staging spells every path, so a link's target and the
	// directories made are reported root-relative (ADR-076).
	absRoot, absErr := rooted.Abs(root)
	// ADR-106: every change from staging on goes through the root, held open;
	// opened just before staging, and read by discard, which runs only after.
	var tr *tree
	var destAbsent []bool
	// nameDirs records the directories staging made that are still on disk:
	// every one after a commit, and after a failed commit those a committed
	// file still holds, since discard has taken back the rest (Codex review
	// of #237).
	nameDirs := func() {
		if absErr != nil {
			return
		}
		res.DirsCreated = nil
		for _, sf := range staged {
			for _, d := range sf.dirs {
				if _, err := os.Stat(d); err != nil {
					continue
				}
				if rel, err := filepath.Rel(absRoot, d); err == nil {
					res.DirsCreated = append(res.DirsCreated, rel)
				}
			}
		}
		sort.Strings(res.DirsCreated)
	}
	// ADR-004: mrw leaves nothing in the working tree. An abort must unlink
	// what it staged, or a failed plan litters .mrw-* beside every target it
	// got to — and it must take the DIRECTORIES back too. Staging a create
	// into a new path calls MkdirAll, so an abort that removed only the temp
	// files left `newdir/deep` standing: a change to the tree made by a run
	// that reported writing nothing, four lines under a comment quoting
	// ADR-004. Removing them deepest-first is what makes the abort the no-op
	// this claims it is.
	//
	// os.Remove refuses a non-empty directory, and that refusal is the guard:
	// a directory something else has put a file into is left alone rather
	// than fought over.
	discard := func(from int) {
		var dirs []string
		for _, sf := range staged[from:] {
			res.cleanUp(tr, sf.tmp)
			dirs = append(dirs, sf.dirs...)
		}
		sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
		for _, d := range dirs {
			res.cleanUp(tr, d)
		}
	}
	// abortStage assigns the verdicts of a staging failure: the hunks of the
	// file that could not be staged are failed with the filesystem error, and
	// every other hunk is skipped, because nothing was written.
	//
	// ADR-001 rule 3 stayed OPEN on exactly this path: a filesystem failure
	// returned here with no receipt at all, so a caller learned which error
	// occurred but not which hunks it affected or which files the plan had
	// addressed. The verdicts are assigned here rather than by the validation
	// loop above, which has already run by the time staging begins — every
	// hunk was still StatusOK, and "ok but not written" is the one lie this
	// format exists to avoid. ADR-066 shares it with the rename-directory loop.
	// commitFailed assigns the verdicts of a failure AFTER the first commit
	// rename (ADR-066). Some files may already be on disk, so the staging
	// rule — everything else skipped — would deny a write that happened:
	// a hunk whose file is recorded written stays ok, the hunk whose commit
	// failed is failed, and every other hunk is skipped. A hunk that is not
	// ok describes no write, so it carries no Echo or Balance. files[] keeps
	// the written records and lists every other addressed file unwritten.
	commitFailed := func(path string, fromPathOps bool, cause, ret error) (Result, error) {
		nameDirs()
		written := map[string]bool{}
		removed := map[string]bool{}
		notHeld := map[string]string{}
		have := map[string]bool{}
		for _, f := range res.Files {
			have[f.Path] = true
			if f.Written {
				written[f.Path] = true
			}
			if f.NotHeld {
				notHeld[f.Path] = f.NotHeldWhy
			}
			if f.Removed {
				removed[f.Path] = true
			}
		}
		for i := range res.Hunks {
			h := &res.Hunks[i]
			switch {
			// ADR-114: a rename's verdict is its own, apart from the edits
			// on the same file: the rename that failed is failed — only when
			// the path ops were running, since a content failure on its file
			// means it never ran — one that landed and was not undone is ok,
			// and the rest are skipped.
			case h.Op == "rename" && h.Path == path && fromPathOps:
				h.Status = StatusFailed
				h.Reason = cause.Error()
				res.Failed++
			case h.Op == "rename":
				if !removed[h.Path] {
					h.Status = StatusSkipped
				}
			// An edit whose file's content landed stays ok even when a
			// later step on the same path failed: it is on disk.
			// ADR-209: the edit of a file whose rename failed was put back with it: the
			// rename is the hunk that failed, and the edit did not land.
			case fromPathOps && h.Path == path && h.Op != "unlink" && !written[h.Path]:
				h.Status = StatusSkipped
			case h.Path == path && !written[h.Path]:
				h.Status = StatusFailed
				h.Reason = cause.Error()
				res.Failed++
			// ADR-209: a file whose path no longer holds what the hunk wrote, after an undo
			// that could not put it back, is written and its hunks failed.
			case written[h.Path] && notHeld[h.Path] != "":
				h.Status = StatusFailed
				h.Reason = notHeld[h.Path]
				res.Failed++
			case written[h.Path]:
			default:
				h.Status = StatusSkipped
			}
			if h.Status != StatusOK {
				h.clearWriteRows()
			}
		}
		for _, p := range order {
			if have[p] {
				continue
			}
			for _, w := range writes {
				if w.file.Path == p && !w.edited {
					f := w.file
					f.Written = false
					res.Files = append(res.Files, f)
				}
			}
		}
		return res, ret
	}
	abortStage := func(path string, err error) (Result, error) {
		for i := range res.Hunks {
			if res.Hunks[i].Path == path {
				res.Hunks[i].Status = StatusFailed
				res.Hunks[i].Reason = err.Error()
				res.Hunks[i].clearWriteRows()
				res.Failed++
				continue
			}
			res.Hunks[i].Status = StatusSkipped
			res.Hunks[i].clearWriteRows()
		}
		reportAddressed()
		return res, fmt.Errorf("%s: %w", path, err)
	}
	// refuseStage is abortStage for a refusal whose cause is the target's
	// (ADR-132): the same verdicts and nothing written, and no error, so the
	// caller reports a refused plan — exit 1 — as it does for every refusal
	// found at validation. A cause that is not the target's stays an error.
	refuseStage := func(path string, err error, target bool) (Result, error) {
		r, aerr := abortStage(path, err)
		// What mrw made and could not take away is its own leftover, not the
		// target's doing: the plan did not stop clean, so it stays exit 2, as
		// a probe left behind does (the in-process review of #347).
		if target && len(r.LeftBehind) == 0 {
			return r, nil
		}
		return r, aerr
	}
	if len(content)+len(pathOps) > 0 {
		first := pathOps
		if len(content) > 0 {
			first = content
		}
		if absErr == nil {
			tr, absErr = openTree(absRoot, root)
		}
		if absErr != nil {
			return abortStage(first[0].file.Path, fmt.Errorf("the root cannot be opened: %w", absErr))
		}
		defer tr.close()
		// What did not exist at validation, noted before staging makes
		// directories: see the recheck before the first rename.
		destAbsent = make([]bool, len(pathOps))
		for i, w := range pathOps {
			if w.renameTo != "" {
				_, err := os.Lstat(w.renameTo)
				destAbsent[i] = os.IsNotExist(err)
			}
		}
	}
	for _, w := range content {
		sf, err := stageFileFn(tr, w.full, w.out)
		if err != nil {
			// The FAILING stage counts too. It may have created directories
			// before it failed — MkdirAll succeeds, then WriteString, Close or
			// Chmod hits ENOSPC or EIO — and dropping sf here would leave
			// exactly the directories the comment above says an abort takes
			// back. ENOSPC is one of the three failures that comment names.
			staged = append(staged, sf)
			discard(0)
			var te *tempSyncError
			return refuseStage(w.file.Path, err, targetCause(err) && !errors.As(err, &te))
		}
		staged = append(staged, sf)
		// ADR-086: a name that does not exist yet is asked of the filesystem
		// now, while nothing has been written. APFS refuses a name that is not
		// valid UTF-8 and lstat of it answers "does not exist", so a create only
		// found out at commit, after the plan's other files had landed.
		if w.file.Created {
			if err := probeNameFn(tr, sf.target); err != nil {
				res.noteProbe(tr, sf.target, err)
				discard(0)
				return refuseStage(w.file.Path, err, targetCause(err))
			}
		}
	}
	// ADR-066: a rename's destination directory is made HERE, while nothing
	// has been written, and not at commit. Made at commit, a directory that
	// could not be created (a component too long for the filesystem, a byte
	// it refuses) was found after the plan's other files were already renamed
	// into place, and every hunk still read ok. The entries are appended
	// after the content entries so staged[i] still pairs with content[i] in
	// the commit loop, and discard takes these directories back like any
	// other staged directory.
	for i := range pathOps {
		w := &pathOps[i]
		if w.renameTo == "" {
			continue
		}
		// ADR-106: the destination is resolved as far as it exists, parent
		// by parent with its last component literal, so the root is handed a
		// path with no link left in it; the rename at commit reuses it.
		// A link to nothing in the destination's directory is refused, as
		// MkdirAll refused it before: resolving it would make its target
		// (Windows CI on #300, TestAStagingAbortKeepsAPreExistingDanglingSymlink).
		if d := danglingLink(filepath.Dir(w.renameTo)); d != "" {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("rename dest %s is under %s, a link to nothing; mrw will not make its target", asPlan(w.destRel), d), true)
		}
		dir := rooted.RealAsFarAsItExists(filepath.Dir(w.renameTo))
		if _, err := tr.rel(dir); err != nil {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("rename dest %s: %w", asPlan(w.destRel), err), true)
		}
		w.renameTo = filepath.Join(dir, filepath.Base(w.renameTo))
		sf := dirsOnly(missingDirs(dir))
		err := tr.mkdirAll(dir, 0o755)
		staged = append(staged, sf)
		// With its parents made, the destination is asked again: a name the
		// filesystem rejects under a parent that did not exist answered "does
		// not exist" at validation and would otherwise fail at commit, after
		// the plan's other files had landed.
		if err == nil {
			if _, lerr := tr.lstat(w.renameTo); lerr != nil && !os.IsNotExist(lerr) {
				err = lerr
			} else if lerr != nil {
				// ADR-086: "does not exist" is not "can be created" — ask.
				err = probeNameFn(tr, w.renameTo)
			}
		}
		if err != nil {
			res.noteProbe(tr, w.renameTo, err)
			discard(0)
			return refuseStage(w.file.Path, err, targetCause(err))
		}
	}
	// ADR-106: every existing target is checked against what validation read
	// before the first rename, so a file another process replaced or rewrote
	// meanwhile stops the plan with nothing written. Each is checked again
	// just before its own rename below, which narrows the window further but
	// can no longer undo the files already renamed (ADR-066).
	for i, w := range content {
		if why, cause := changedSince(tr, staged[i].target, w.seen); why != "" {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("%s changed after mrw read it: %s; read it again and send the plan again", w.file.Path, why), cause == nil || targetCause(cause))
		}
	}
	// ADR-125: every existing target, unlink source and rename source is asked
	// whether it can be replaced, before the first rename. On Windows a file
	// held without delete sharing failed its rename at commit, after the
	// files before it had landed; asked here, it writes nothing.
	for i, w := range content {
		if w.file.Created {
			continue
		}
		if err := replaceableFn(tr, staged[i].target); err != nil {
			discard(0)
			return refuseStage(w.file.Path, errors.New(openRefusal(w.file.Path, err)), targetCause(err))
		}
	}
	for _, w := range pathOps {
		if err := replaceableFn(tr, resolvedAt(w.full)); err != nil {
			discard(0)
			return refuseStage(w.file.Path, errors.New(openRefusal(w.file.Path, err)), targetCause(err))
		}
	}
	// #730: an unlink and a rename act on the entry at the path, so the entry
	// validation saw must still be there; a file swapped in since is not mrw's
	// to remove or move. Asked again just before each step (commitPathOps).
	for _, w := range pathOps {
		if why := srcChangedSince(tr, w); why != "" {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("%s changed after mrw read it: %s; read it again and send the plan again", w.file.Path, why), true)
		}
	}
	// #701 review: where a path resolves is the filesystem's to say, through a
	// link that may not exist until an earlier create makes its target, so
	// validation cannot predict it. With every temp and directory staged, each
	// create target and each rename destination that was absent at validation
	// is asked again. One that exists now was reached by another path of this
	// plan (a directory staging made, a link redirecting a name) or by another
	// process, and two that reach one place would land one over the other: the
	// plan stops here with nothing written, exit 1, as ADR-132 does for a cause
	// that is the target's.
	reached := map[string]string{} // staged target -> plan path
	for i, w := range content {
		if !w.file.Created {
			continue
		}
		t := filepath.Clean(staged[i].target)
		if _, err := tr.stat(t); err == nil {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("%s exists now: another path in this plan, or a link it passes through, reached it while staging; nothing was written", w.file.Path), true)
		}
		if other, ok := reached[t]; ok {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("%s and %s reach the same place while staging (another path in this plan, or a link it passes through); nothing was written", w.file.Path, other), true)
		}
		reached[t] = w.file.Path
	}
	for i, w := range pathOps {
		if w.renameTo == "" {
			continue
		}
		t := filepath.Clean(w.renameTo)
		if _, err := tr.lstat(t); err == nil && destAbsent[i] {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("%s exists now: another path in this plan, or a link it passes through, reached it while staging; nothing was written", asPlan(w.destRel)), true)
		}
		if other, ok := reached[t]; ok {
			discard(0)
			return refuseStage(w.file.Path, fmt.Errorf("rename dest %s and %s reach the same place while staging (another path in this plan, or a link it passes through); nothing was written", asPlan(w.destRel), other), true)
		}
		reached[t] = w.file.Path
	}
	// ADR-210: every temp was synced as it was staged; on a platform whose
	// per-file sync is not a drain, one drain per device makes them stable before
	// the first rename. A failure here writes nothing.
	// The directories the write is about to change, with their identity, are
	// recorded here, while every path is already resolved and every directory
	// exists; the sync after the renames opens exactly those.
	var changed []dirRef
	if SyncsDirs {
		changed = recordDirs(tr, staged, pathOps)
	}
	// stagedNoBarrier is set only once the drains have succeeded, and reaches the
	// receipt only if the write lands: a failed write is not "files written".
	stagedNoBarrier := false
	if len(content) > 0 {
		p, noBarrier, err := syncStaged(tr, staged)
		if err == nil {
			stagedNoBarrier = noBarrier
		}
		if err != nil {
			discard(0)
			// The file named is one whose temp is on the device that failed, not
			// the first file of the plan.
			who := content[0].file.Path
			for i := range content {
				if filepath.Dir(staged[i].tmp) == p {
					who = content[i].file.Path
					break
				}
			}
			return abortStage(who, &tempSyncError{Err: fmt.Errorf("the drain of the device holding %s: %w", tr.shown(p), err)})
		}
	}
	// ADR-209: every existing content target is hard-linked under a fresh aside
	// name before the first rename, so a commit that fails partway can put the
	// files it renamed back. A link that cannot be made does not stop the write:
	// that file commits as before and, if the commit later fails, is named as one
	// the undo could not put back.
	asideOf := make([]string, len(content))
	asideErr := make([]error, len(content))
	listedOf := make([]string, len(content))
	listing := map[string][]fs.DirEntry{}
	for i, w := range content {
		if !w.file.Created {
			var listedOK bool
			if listedOf[i], listedOK = listedName(tr, staged[i].target, listing); !listedOK {
				asideErr[i] = errors.New("its directory lists it under more than one name and none is the plan's spelling, so the aside could not be linked back by name")
				continue
			}
			asideOf[i], asideErr[i] = makeAside(tr, staged[i].target)
			// The aside is the file the link reached at that instant. It is checked here,
			// under its own stable name, against what the plan loaded: if another file stood
			// at the path for that instant and the original came back before the commit's
			// own check, a failed commit would otherwise put the stranger back.
			if a := asideOf[i]; a != "" && w.seen != nil {
				ai, aerr := lstatFn(tr, a)
				if aerr != nil || !sameFileFn(w.seen, ai) {
					for _, made := range asideOf { // names mrw just made itself, so it removes them whatever they link to
						res.cleanUp(tr, made)
					}
					discard(0)
					if aerr != nil {
						// The look failed: that is the environment's, not a stranger at the path.
						return refuseStage(w.file.Path, fmt.Errorf("%s: its aside could not be looked at: %w", w.file.Path, aerr), targetCause(aerr))
					}
					return refuseStage(w.file.Path, fmt.Errorf("%s changed after mrw read it: another file stood at its path when its aside was made; read it again and send the plan again", w.file.Path), true)
				}
			}
		}
	}
	var done []contentFile
	// failCommit ends a commit that failed after its checks: the asides of the
	// files not yet renamed are removed, the files renamed in are put back, and
	// the error is built after both, so what it says of what was written is what
	// is on disk (ADR-209 Decision 6). A nil cause is the error built.
	failCommit := func(unrenamed int, path string, fromPathOps bool, cause error, text func() error) (Result, error) {
		for j := unrenamed; j < len(content); j++ {
			removeAside(tr, &res, asideOf[j], content[j].seen)
		}
		left := undoContent(tr, &res, done)
		ret := text()
		if left != "" {
			if strings.Contains(ret.Error(), "UNDO INCOMPLETE: ") { // the path ops' undo already said so: one list
				ret = fmt.Errorf("%w; %s", ret, left)
			} else {
				ret = fmt.Errorf("%w; UNDO INCOMPLETE: %s", ret, left)
			}
		}
		if cause == nil {
			cause = ret
		}
		return commitFailed(path, fromPathOps, cause, ret)
	}
	for i, w := range content {
		// ADR-071: a create whose target exists by now was made by an earlier
		// rename in this commit under a name the filesystem folds into this one
		// — ß.txt and ss.txt on APFS, the NFC and NFD spellings of one name —
		// or by another process. Renaming over it would lose that body at exit
		// 0, so the commit stops, and the files renamed before it are put back
		// (ADR-209). foldClashes refuses the case pairs before anything is
		// written; this catches the folds no name comparison can see (review of
		// #228).
		if w.file.Created {
			if _, err := tr.stat(staged[i].target); err == nil {
				discard(i)
				err := fmt.Errorf("%s appeared before commit: another name in this plan reaches the same file, or another process created it", w.file.Path)
				return failCommit(i, w.file.Path, false, err, func() error { return fmt.Errorf("%w (%s)", err, writtenSoFar(res.Files)) })
			}
		}
		if why, _ := changedSince(tr, staged[i].target, w.seen); why != "" {
			discard(i)
			err := fmt.Errorf("%s changed after mrw read it: %s; read it again and send the plan again", w.file.Path, why)
			return failCommit(i, w.file.Path, false, err, func() error { return fmt.Errorf("%w (%s)", err, writtenSoFar(res.Files)) })
		}
		// A create's install must not replace a file that appeared (#731); an edit
		// of a file that exists replaces it, guarded by changedSince above.
		itr := tr
		if w.file.Created {
			itr = tr.noReplace()
		}
		// What the temp is, with its file ID loaded now: the undo removes the path
		// only while it is still this file (ADR-209 Decision 3).
		tmpInfo, tmpErr := lstatFn(tr, staged[i].tmp)
		if tmpInfo != nil {
			_ = sameFileFn(tmpInfo, tmpInfo)
		}
		if err := commitRenameFn(itr, staged[i].tmp, staged[i].target); err != nil {
			res.noteExtraName(tr, err)
			discard(i)
			if w.file.Created && errors.Is(err, fs.ErrExist) {
				err = fmt.Errorf("%s appeared before commit: another name in this plan reaches the same file, or another process created it", w.file.Path)
				return failCommit(i, w.file.Path, false, err, func() error { return fmt.Errorf("%w (%s)", err, writtenSoFar(res.Files)) })
			}
			return failCommit(i, w.file.Path, false, err, func() error { return fmt.Errorf("%s: %w (%s)", w.file.Path, err, writtenSoFar(res.Files)) })
		}
		done = append(done, contentFile{path: w.file.Path, target: staged[i].target, created: w.file.Created, aside: asideOf[i], asideErr: asideErr[i], tmp: tmpInfo, tmpErr: tmpErr, dirs: staged[i].dirs, listed: listedOf[i], seen: w.seen})
		w.file.Written = true
		if rel, err := filepath.Rel(absRoot, staged[i].target); absErr == nil && err == nil && !sameSpelling(rel, w.file.Path) {
			w.file.Target = rel
		}
		res.Files = append(res.Files, w.file)
	}
	if path, err := commitPathOps(tr, &res, pathOps); err != nil {
		// The rename directories staging made for renames that never ran
		// (ADR-066 T1) are taken back; one a completed rename still uses is
		// not empty, and os.Remove leaves it.
		discard(len(content))
		var f *pathOpFailure
		if !errors.As(err, &f) {
			return failCommit(len(content), path, true, nil, func() error { return err })
		}
		return failCommit(len(content), path, true, nil, func() error {
			return fmt.Errorf("%s: %w (%s)%s", path, f.cause, writtenSoFar(res.Files), f.suffix)
		})
	}
	// ADR-209 Decision 7: the commit landed, so every aside goes; one that cannot is named.
	for j, a := range asideOf {
		removeAside(tr, &res, a, content[j].seen)
	}
	nameDirs()
	res.Applied = true
	// ADR-210: after the last change, every directory the write changed is made
	// stable, once, before Apply returns and so before the ledger is written. The
	// files are in place, so a failure is a landed write with an error.
	noBarrier, err := syncChanged(tr, changed)
	if noBarrier || stagedNoBarrier {
		res.SyncNote = NoBarrierNote
	}
	if err != nil {
		return res, err
	}
	return res, nil
}

// writtenSoFar names the files already renamed into place when a later rename
// fails, because the tree is then partially applied and the caller cannot see
// it from the error alone. Staging makes this path rare; it does not make it
// impossible, and an unreported partial write is the thing ADR-001 rule 2
// calls worse than no change.
func writtenSoFar(files []FileResult) string {
	if len(files) == 0 {
		// The i == 0 case: the FIRST rename failed, so nothing reached the
		// tree. Correct, and the only way this branch is reached — res.Files
		// grows one entry per successful rename.
		return "nothing was written"
	}
	// Only records whose file reached disk: an addressed-but-unwritten record
	// named here would send the caller to inspect a file mrw never touched.
	var names []string
	for _, f := range files {
		if f.Written {
			names = append(names, asPlan(f.Path))
		}
	}
	if len(names) == 0 {
		return "nothing was written"
	}
	return "ALREADY WRITTEN: " + strings.Join(names, ", ")
}

// forceRemedy drops the "or pass --force" advice from a refusal's FORMAT on a
// surface that has no Force to pass (ADR-128): advice a caller cannot take is
// noise. It works on the format, before the caller's paths and patterns are
// put in, so a file name or a regex holding the phrase is left as it is (the
// Codex review of #343).
func forceRemedy(format string, noForce bool) string {
	if !noForce {
		return format
	}
	format = strings.Replace(format, ", or pass --force to overwrite blind", "", 1)
	format = strings.Replace(format, ", or pass --force", "", 1)
	// ADR-132: the read advice names the tool a caller on this surface has.
	return strings.Replace(format, "Run `mrw read %s` first", "Read %s with mrw_read first", 1)
}

// planFile validates one file's hunks and splices its new content. It records a
// verdict for every hunk and returns ok=false if any of them failed.
func planFile(root, path, full string, hs []hunk, orig []string, origFinal, existed bool, shaBefore string, opt Options, unlinked, produced map[string]bool, destCount map[string]int, nest *nesting, out map[int]HunkResult) ([]string, bool, string) {
	total := len(orig)
	ok := true
	fail := func(h hunk, format string, a ...any) {
		out[h.Index] = HunkResult{
			Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine,
			Status: StatusFailed, Reason: fmt.Sprintf(forceRemedy(format, opt.NoForce), a...),
		}
		ok = false
	}
	// failK is fail with the refusal's kind (ADR-087).
	failK := func(h hunk, k refusal.Kind, format string, a ...any) {
		fail(h, format, a...)
		r := out[h.Index]
		r.Kind = k
		out[h.Index] = r
	}
	// #701: a plan cannot make one path both a file and a directory. Creates
	// of new and new/child.txt validated, a dry run passed, then staging made
	// directory new and the commit failed after other files had landed. The
	// plan's own paths are compared here, lexically; only the path that sits
	// under another written path fails. Where a link sends a path is judged by
	// the filesystem, after staging.
	if produced[path] {
		if other, hit := nest.above(nest.prod, path); hit {
			fail(hs[0], "%s and %s are both written by this plan, and one sits under the other: a path is a file or a directory, not both", asPlan(path), asPlan(other))
			return nil, false, ""
		}
	}
	// failStale is ADR-203's refusal: a number alone on a line no read has shown
	// in this version of a file mrw wrote.
	failStale := func(h hunk, line int) {
		if opt.NoShowing {
			// ADR-218 Decision 4: a read here records no showing, so the reason
			// names what checks text against the file, and no read.
			failK(h, refusal.StaleNumber, "line %d of %s has no recorded showing in this version, and a line number alone cannot say which line you mean. "+
				"Address it by pattern, give anchor=, or send the edit as a search_replace block %s", line, asPlan(path), noShowingNote)
			return
		}
		failK(h, refusal.StaleNumber, "line %d of %s has no recorded showing in this version, and a line number alone cannot say which line you mean. "+
			"Read it whole (%s; a --quiet read, or a line --max-cols cut, shows nothing), address it by pattern, or give anchor=", line, asPlan(path), staleRemedy(opt.RemedyRoot, asPlan(path), line))
	}

	// ADR-118, mirrored from the parser (ADR-030) and checked next, as the
	// parser checks it, so a hunk carrying it is refused for this and not for
	// something a later check finds (the #701 nesting refusal above comes first,
	// and names a different fault): occurrence= picks among a pattern's
	// matches, and a line address or a path op has none.
	for _, h := range hs {
		if h.Occurrence > 0 && h.StartPat == nil {
			failK(h, refusal.OccurrenceAddress, "occurrence= picks among a start pattern's matches, so it needs a /pattern/ address")
			return nil, false, ""
		}
	}

	// ONE FILE IS ONE OBSERVATION, WHATEVER THE PLAN CALLS IT (ADR-029). The
	// ledger is keyed on the path a caller typed, and a file has more than one
	// valid name: an in-root symlink, or a case-only variant where the
	// filesystem is case-insensitive. So the lookup is resolved ONCE, here,
	// alias recovery included, and every check below consumes this value.
	//
	// It used to be looked up twice — once for the file-level check, which
	// recovered an alias, and once for the per-line gate, which did not. The
	// per-line gate then read "no observation for this path" as the shape of a
	// caller who has read nothing, which the file-level check has already
	// refused, and let every line through. A write to lines the caller was
	// never served APPLIED, at exit 0.
	evidence := opt.aliases.File(full, path, shaBefore)
	recorded, known := evidence.Primary()

	var pathLevel, lineLevel bool
	for _, h := range hs {
		if isPathOp(h.Op) {
			pathLevel = true
		} else {
			lineLevel = true
		}
	}
	// ADR-114: line edits and ONE rename may share a file — the edit lands,
	// then the file moves. An unlink beside edits, or two path ops on one
	// file, stay refused.
	editRename := false
	if pathLevel && lineLevel {
		n, renames := 0, 0
		for _, h := range hs {
			if isPathOp(h.Op) {
				n++
				if h.Op == "rename" {
					renames++
				}
			}
		}
		editRename = n == 1 && renames == 1
	}
	if pathLevel && !editRename && (lineLevel || len(hs) != 1) {
		for _, h := range hs {
			fail(h, "unlink/rename cannot mix with other hunks on %s", asPlan(path))
		}
		return nil, false, ""
	}

	// ADR-190. A hunk that carries quote= is licensed for the lines it quotes,
	// and only those, when the mark verifies against orig, the file as this
	// run holds it under the write lock: this process made the mark for exactly
	// these bytes at exactly this range, and they occur once. The kept tail is
	// the number of lines after the range the quote covers (ADR-052). The mark
	// proves a quote of a replace, so any other op carrying one is refused, and
	// a mark that fails is refused, Force or not.
	quoted := map[int]int{}
	for _, h := range hs {
		if len(h.Quote) == 0 {
			continue
		}
		if h.Op != "replace" || h.StartPat != nil || h.RelEnd > 0 || h.Start < 1 || h.End < h.Start {
			fail(h, "a quote mark belongs to a replace of numbered lines made by --format search_replace, and %s is not one", h.SrcOp)
			continue
		}
		if !existed {
			continue
		}
		tail, err := quote.Check(h.Quote, path, h.Start, h.End, orig)
		if err != nil {
			fail(h, "%s", err.Error())
			continue
		}
		quoted[h.Index] = tail
	}
	if !ok {
		return nil, false, ""
	}
	// lead is the hunk a file-level refusal travels through: the first one the
	// quote does not license, so a quoted sibling is never blamed for it.
	lead, unquoted := hs[0], 0
	for _, h := range hs {
		if _, q := quoted[h.Index]; !q {
			if unquoted == 0 {
				lead = h
			}
			unquoted++
		}
	}
	// A file whose every hunk a quote licensed records only the lines written,
	// whatever the ledger held before: a partial read must not become ADR-005's
	// whole-file licence through a quoted write (ADR-190).
	quotedOnly := unquoted == 0

	// READ BEFORE MODIFY. An existing file may only be edited if mrw has seen
	// what it currently holds. Checked once per file, before any hunk, because
	// it is a fact about the file rather than about a hunk — but reported
	// THROUGH the first hunk so it travels in the same receipt as every other
	// verdict, and still aborts the whole run.
	if existed && opt.Seen != nil && !opt.Force && unquoted > 0 {
		switch {
		case len(hs) == 1 && hs[0].Op == "create" && (!known || recorded.SHA != shaBefore):
			// A create never overwrites, so neither the read the generic refusal asks
			// for nor --force would let it apply, whether the ledger has no record of
			// the path or holds one at another version (#754): say what is true (ADR-142).
			fail(hs[0], "create: %s already exists — a create never overwrites; read it and use replace or delete, or unlink it first", asPlan(path))
		case !known:
			if pathLevel && !lineLevel {
				failK(lead, refusal.NotRead, "%s has not been read: mrw does not know what it currently holds. %s "+
					"takes no line address — read the path, or pass --force", path, hs[0].Op)
			} else {
				failK(lead, refusal.NotRead, "%s has not been read: mrw does not know what it currently holds, and a "+
					"line address means nothing without that. Run `mrw read %s` first, or pass --force", path, asPlan(path))
			}
		case recorded.SHA != shaBefore:
			// The dangerous case, and the reason the ledger is written on WRITE
			// as well as on read: mrw produced or read this file, something else
			// changed it since, and the caller's line numbers now point
			// somewhere else in a file they have not seen.
			fail(lead, "%s changed since mrw last saw it (recorded %s, now %s): re-read it before "+
				"editing, or pass --force to overwrite blind", path, short(recorded.SHA), short(shaBefore))
		}
		if !ok {
			return nil, false, ""
		}
	}

	// A hunk may only address lines the caller has actually BEEN SHOWN. The
	// ledger records what each read served, so a --stat read (which renders no
	// content) licenses nothing, and a read of lines 1-5 licenses an edit to
	// lines 1-5 and not to line 40. Whoever counted the line numbers is the
	// caller, and an address counted in lines they never saw is exactly the
	// stale picture ADR-002 exists to refuse — the same failure as an edited
	// file, one level finer.
	obs, haveObs := recorded, known
	covered := func(h hunk, from, to int) (Seen, bool) {
		if !haveObs || opt.Force {
			return Seen{}, true
		}
		licence, ok := evidence.Licence(from, to)
		if ok {
			return licence, true
		}
		if isPathOp(h.Op) {
			fail(h, "%s has not been fully read: mrw served %s. %s takes no line address — read "+
				"the whole path, or pass --force", path, licence.Served(), h.Op)
		} else {
			failK(h, refusal.NotRead, "%s of %s has not been read: mrw served %s. A line address means nothing in lines "+
				"you have not seen — read them, or pass --force (a line --max-cols served cut is not read: read it whole, or --quiet)",
				addrString(from, to), asPlan(path), licence.Served())
		}
		return licence, false
	}

	if pathLevel && !lineLevel {
		if !planPathOp(root, path, full, hs[0], orig, existed, shaBefore, missingServed(existed, root, path, opt.Seen), unlinked, produced, destCount, nest, covered, fail, out) {
			return nil, false, ""
		}
		return nil, true, hs[0].Op
	}
	// ADR-114: the rename is validated as any rename — the whole file read,
	// the destination free — and the edits beside it as any edit.
	if editRename {
		edits := make([]hunk, 0, len(hs)-1)
		for _, h := range hs {
			if h.Op == "rename" {
				// A link's edit goes to what it points at and its rename moves
				// the link, so the two would not move one file: refused, rather
				// than reported as "the edited file moves".
				if fi, err := os.Lstat(filepath.Join(root, path)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
					fail(h, "%s is a link: an edit goes to the file it points at and a rename moves the link itself, "+
						"so they do not move one file — send them as two plans", path)
					return nil, false, ""
				}
				if !planPathOp(root, path, full, h, orig, existed, shaBefore, missingServed(existed, root, path, opt.Seen), unlinked, produced, destCount, nest, covered, fail, out) {
					return nil, false, ""
				}
				continue
			}
			edits = append(edits, h)
		}
		hs = edits
	}

	// Resolve EOF sentinels and check each hunk in isolation.
	resolved := make([]hunk, 0, len(hs))
	// ADR-071: two creates of one path were two inserts into one new file, and
	// both bodies landed under two ok verdicts. A file is created once.
	created, createdAt := false, 0
	for _, h := range hs {
		if h.SHA != "" {
			switch {
			case !existed:
				fail(h, "sha=%s given but %s does not exist%s", h.SHA, asPlan(path), servedAs(root, path, opt.Seen))
				continue
			case !strings.HasPrefix(shaBefore, h.SHA):
				fail(h, "file changed: sha is %s, plan expected %s", shaShown(shaBefore, h.SHA), h.SHA)
				continue
			}
		}

		// THE ENGINE REFUSES WHAT THE PARSER REFUSES (ADR-030). plan.validate
		// protects the CLI, the MCP server and the curve scorer, because each
		// builds its Inputs from plan.Parse. Apply is a public entry point whose
		// doc comment says it validates every hunk, and this repository's own
		// tests build Inputs directly — so every rule of validate's that does
		// not need the parse tree is asserted again here, with validate's own
		// message, so the two sites cannot say different things about one
		// mistake. It cannot call validate: internal/apply importing
		// internal/plan inverts the dependency the split exists to keep.
		//
		// ⚠ THE LIST CAME FROM ENUMERATION, NOT MEMORY. ADR-026 closed this hole
		// for a relative end and ADR-027 for a body-less create, each assuming
		// it was the last. Driving Apply with the shapes that came to mind found
		// seven open, including a `replace` with no body that DELETED the
		// addressed lines and reported ok — and THAT pass was itself incomplete,
		// because probing shapes is not walking validate's branches. Two more
		// came out of the branch walk in review.
		//
		// ⚠ THIS BLOCK RUNS BEFORE RESOLUTION, so the pattern fields are still
		// here to be asked about — StartPat and EndPat are on Input and on the
		// hunk, and resolution happens further down. An earlier cut of this
		// comment said the opposite: that a pattern had already been resolved by
		// the time Apply could look, and that validate's `patterned` gate
		// therefore could not be mirrored. Both halves were false, and a
		// patterned create and a patterned insertion range were accepted while
		// the comment explained why they could not be checked. `patterned` is
		// not a rule at all — it is a gate choosing WHICH rule applies — and
		// both sides of it are mirrored below.
		if h.Op == "create" && len(h.Body) == 0 && !h.CountedBody {
			failK(h, refusal.CreateEmptyBody, "create with an empty body: say body=0 if you mean an empty file, "+
				"and check the body did not go missing if you do not")
			continue
		}
		// A pattern IS an address, so a create refuses it exactly as it refuses
		// a line number — and the engine CAN ask, because Input carries both
		// pattern fields and this block runs before resolution. An earlier cut
		// of ADR-030 named this rule "deliberately absent, unresolvable here",
		// which was false twice over: the field is right there, and a patterned
		// create was accepted. Found by the review of PR #130, on the question
		// the record said it must not get wrong.
		if h.Op == "create" && h.StartPat != nil {
			failK(h, refusal.CreateAddress, "create takes no address, use %q or %q", "-", "0")
			continue
		}
		if h.Op == "create" && (h.Start != 0 || h.End != 0) {
			failK(h, refusal.CreateAddress, "create takes no address, use %q or %q", "-", "0")
			continue
		}
		if h.Op == "create" && h.RelEnd > 0 {
			failK(h, refusal.CreateRelEnd, "create takes no address, so it takes no relative end either: use %q or %q", "-", "0")
			continue
		}
		if h.Op == "create" && (h.Anchor != "" || h.Lines >= 0) {
			failK(h, refusal.CreateGuard, "create takes no anchor= or lines= (the file must not exist yet)")
			continue
		}
		if h.Op == "insert-after" || h.Op == "insert-before" {
			// A RANGE is a range however it was written, and an insertion
			// addresses one line. The relative-end form is the same mistake
			// spelled differently, which is why it is refused beside it.
			// A RANGE is a range however it was written — two patterns, two
			// line numbers, or a relative end — and an insertion addresses one
			// line. The pattern form is checked FIRST because it is the one the
			// numeric comparison cannot see: an unresolved pattern range has
			// Start == End == 0, so it passed the check below, resolved later,
			// and then silently used the start and ignored the end the caller
			// wrote. The wording is validate's own, which differs between the
			// two forms because only one of them has a range to name yet.
			if h.EndPat != nil {
				failK(h, refusal.InsertRange, "%s takes a single line, not a range", h.Op)
				continue
			}
			if h.RelEnd > 0 || h.Start != h.End {
				failK(h, refusal.InsertRange, "%s takes a single line, not the range %s", h.Op, h.SrcAddr)
				continue
			}
			if len(h.Body) == 0 {
				failK(h, refusal.InsertEmptyBody, "%s with an empty body would change nothing", h.Op)
				continue
			}
		}
		// The one that matters most: a body lost in transit is indistinguishable
		// from a body never written, and this shape removed code while handing
		// back a receipt that said it succeeded.
		if h.Op == "replace" && len(h.Body) == 0 {
			failK(h, refusal.ReplaceEmptyBody, "replace with an empty body would delete %s — say delete if that is "+
				"what you mean, and check the body did not go missing if it is not", h.SrcAddr)
			continue
		}

		if h.Op == "create" {
			if created {
				fail(h, "%s is created twice in this plan (plan lines %d and %d); one create per file", path, createdAt, h.SrcLine)
				continue
			}
			created, createdAt = true, h.SrcLine
			if existed {
				fail(h, "create: %s already exists (%d lines) — use replace or delete", asPlan(path), total)
				continue
			}
			resolved = append(resolved, h.resolveTo(1, 0, "insert"))
			continue
		}
		if !existed {
			fail(h, "%s does not exist%s", path, servedAs(root, path, opt.Seen))
			continue
		}

		// ADR-013: a pattern address resolves HERE, against `orig` — the file
		// as it was before any hunk in this run applied, which is ADR-001's
		// rule and the reason patterns and line numbers in one plan cannot
		// disagree about what they address.
		//
		// ⚠ THE ORDER IS THE SAFETY ARGUMENT. Resolution happens before the
		// `covered()` call below, and `covered()` takes the RESOLVED span, so a
		// pattern meets the same per-line ledger check a typed number meets. A
		// pattern is not a way to edit a file the caller has not read. Moving
		// resolution after the ledger check would turn this feature into a
		// bypass — TestARegexAddressIsStillSubjectToTheLedger is what notices.
		if h.StartPat != nil {
			resolve := func(re *regexp.Regexp, which string) (int, bool) {
				at := matchLines(re, orig)
				// ADR-118: occurrence=N picks the Nth start match, provided
				// every match before it was served — the ledger is per sha, so
				// the caller counted them in the file as it is, which answers
				// ADR-013's objection that the order moves when code does.
				if n := h.Occurrence; n > 0 && len(at) > 0 {
					if n > len(at) {
						fail(h, "pattern %s matched %d line(s) in %s (%s), fewer than occurrence %d", re, len(at), asPlan(path), joinInts(at), n)
						return 0, false
					}
					// Not obs.Whole(): a file mrw wrote is wholly licensed but
					// was not shown; only the lines served count (ADR-118).
					if haveObs && !opt.Force {
						var unread []int
						for _, l := range at[:n-1] {
							if !evidence.Shows(l, l) {
								unread = append(unread, l)
							}
						}
						if len(unread) > 0 && opt.NoShowing {
							// ADR-218 Decision 4: the read this reason advises
							// would show nothing here.
							fail(h, "%s also matches %s of %s before occurrence %d, and they have not been shown: "+
								"name the line by number with anchor=, or pass --force %s",
								re, joinInts(unread), asPlan(path), n, noShowingNote)
							return 0, false
						}
						if len(unread) > 0 {
							all, _ := evidence.All()
							fail(h, "%s also matches %s of %s before occurrence %d, and they have not been read: "+
								"mrw served %s — read them, or pass --force",
								re, joinInts(unread), asPlan(path), n, all.Served())
							return 0, false
						}
					}
					return at[n-1], true
				}
				switch len(at) {
				case 1:
					return at[0], true
				case 0:
					fail(h, "%spattern %s matched no line in %s", which, re, asPlan(path))
				default:
					// Naming the lines is what lets the caller act: narrow the
					// pattern, address by number, or pick one. A refusal that
					// only says "ambiguous" leaves them guessing.
					fail(h, "%spattern %s matched %d lines in %s (%s) — narrow it, address by line number, or pick one with occurrence=N",
						which, re, len(at), asPlan(path), joinInts(at))
				}
				return 0, false
			}
			from, ok := resolve(h.StartPat, "")
			if !ok {
				continue
			}
			to := from
			if h.EndPat != nil {
				// ⚠ THE END IS A DELIMITER, NOT A SITE — the first match AT OR
				// AFTER the start, which is what ed, sed and mrw's own `read`
				// mean by /a/,/b/.
				//
				// It deliberately does NOT get the exactly-once rule. That rule
				// exists to answer WHICH SITE the caller means, and the start
				// asks and answers it; once the start is unique, "the first ^}
				// after it" is one deterministic line, not a choice among
				// candidates. Applying exactly-once here shipped in the first
				// cut and made this record's own headline example —
				// /^func X/,/^}/ — fail on any file with two functions, because
				// ^} closes both. Caught in review of PR #74.
				at := matchLines(h.EndPat, orig)
				to = 0
				for _, n := range at {
					if n >= from {
						to = n
						break
					}
				}
				if to == 0 {
					if len(at) == 0 {
						fail(h, "end pattern %s matched no line in %s", h.EndPat, asPlan(path))
					} else {
						fail(h, "end pattern %s matched only above the start line %d (%s) in %s",
							h.EndPat, from, joinInts(at), asPlan(path))
					}
					continue
				}
			}
			h.Start, h.End = from, to
		}

		start, end := h.Start, h.End
		if start == EOF {
			start = total
		}
		if end == EOF {
			end = total
		}

		// `A,+N` (ADR-026): the end is N lines after the resolved start.
		//
		// ⚠ IT REFUSES TO RUN PAST THE LAST LINE, where a READ clamps. That is
		// not an inconsistency between the two paths, it is each path's own
		// existing rule: `mrw read f.txt:2-99` serves what exists, while a plan
		// addressed `5-9999` is already refused as out of range. A write that
		// quietly did less than the address it was given is the failure this
		// tool exists to make visible, so the relative form is refused for the
		// same reason the explicit one is. Found by the Codex review of #125,
		// which measured the two spellings disagreeing.
		if h.RelEnd > 0 {
			// Compared before it is added, for the reason the read path gives:
			// start+RelEnd overflows at a large count and a wrapped end reads
			// as in range. Refusing needs the comparison to be right.
			if start > total || h.RelEnd > total-start {
				fail(h, "range %s is out of range (file has %d lines)", h.SrcAddr, total)
				continue
			}
			end = start + h.RelEnd
		}

		// A guard the caller wrote is checked whatever the op. An insertion
		// addresses exactly one line, so lines= must be 1 and anchor= must
		// appear in that line: an insertion at a drifted address puts the
		// right text in the wrong place exactly as a replacement does, and a
		// guard that is parsed and then discarded is worse than no guard,
		// because the caller believes the edit is pinned.
		guard := func(at int) bool {
			// lines= is "the addressed range covers exactly N lines", and an
			// insertion's address is a POSITION, not a span. A position that
			// names a real line covers one; the two boundary positions —
			// insert-after 0, and insert-before one past the last line — name
			// no line and cover zero. Accepting lines=1 at a position where
			// there is no line would let a guard assert something false.
			covers := 1
			if at < 1 || at > total {
				covers = 0
			}
			if h.Lines >= 0 && h.Lines != covers {
				fail(h, "lines=%d but %s addresses %d line(s)", h.Lines, addrString(start, start), covers)
				return false
			}
			if h.Anchor == "" {
				return true
			}
			if at < 1 || at > total {
				fail(h, "anchor %q cannot be checked: %s addresses no line of the file (it has %d)",
					h.Anchor, addrString(start, start), total)
				return false
			}
			if !strings.Contains(orig[at-1], h.Anchor) {
				fail(h, "%s", anchorMiss(h.Anchor, at, orig, path))
				return false
			}
			return true
		}

		switch h.Op {
		case "insert-after":
			if start < 0 || start > total {
				fail(h, "line %d is out of range (file has %d lines)", start, total)
				continue
			}
			// covered() FIRST, then guard(): the guard's anchor comparison
			// quotes the line the file holds, and only the ledger establishes
			// that the caller was served it (ADR-028). `||` short-circuits, so
			// an unserved line is refused by the ledger and the anchor is never
			// evaluated. The two insertion ops had this order the wrong way
			// round after the replace/delete fix, which is how the first cut of
			// ADR-028 could claim "every guard" while two still leaked.
			at := min(max(start, 1), total)
			licence, ok := covered(h, at, at)
			if !ok || !guard(start) {
				continue
			}
			rh := h.resolveTo(start+1, start, "insert")
			rh.staleNumbered, rh.staleLine = staleMarks(h, licence, opt, quoted, total, start, start)
			resolved = append(resolved, rh)
		case "insert-before":
			if start < 1 || start > total+1 {
				fail(h, "line %d is out of range (file has %d lines)", start, total)
				continue
			}
			at := min(max(start, 1), total)
			licence, ok := covered(h, at, at)
			if !ok || !guard(start) {
				continue
			}
			rh := h.resolveTo(start, start-1, "insert")
			rh.staleNumbered, rh.staleLine = staleMarks(h, licence, opt, quoted, total, start, start)
			resolved = append(resolved, rh)
		case "replace", "delete":
			// A reversed range is caught at PARSE time when both ends are
			// literal, but $ resolves here — so `$-1` on a 5-line file arrived
			// as 5-1 and was reported as "out of range", which it is not. The
			// caller needs to be told the ends are the wrong way round.
			if end < start {
				fail(h, "range %s ends before it starts (it resolved to %d-%d)", h.SrcAddr, start, end)
				continue
			}
			if start < 1 || end > total {
				fail(h, "range %s is out of range (file has %d lines)", addrString(start, end), total)
				continue
			}
			if h.Lines >= 0 && end-start+1 != h.Lines {
				fail(h, "lines=%d but range %s covers %d line(s)", h.Lines, addrString(start, end), end-start+1)
				continue
			}
			tail, isQuoted := quoted[h.Index]
			var licence Seen
			if !isQuoted {
				var ok bool
				licence, ok = covered(h, start, end)
				if !ok {
					continue
				}
			}
			// Checked BELOW covered() for the reason ADR-008 gives three lines
			// down about its own guard: the mismatch message quotes the line
			// the file actually holds, and only the ledger check establishes
			// that the caller was served it. Above it, a failed anchor guess
			// read back a line nobody had shown them — ADR-002 and ADR-005's
			// "mrw does not tell you what it has not shown you", false on the
			// one path that had this guard first (ADR-028).
			if h.Anchor != "" && !strings.Contains(orig[start-1], h.Anchor) {
				fail(h, "%s", anchorMiss(h.Anchor, start, orig, path))
				continue
			}
			// ADR-035. A replace addressing more than one line must say what it
			// is replacing. mrw models no target syntax: it puts the lines it
			// was given where it was told, so a range that is wrong by a few
			// lines writes the new body over content nobody looked at, and the
			// receipt cannot show the damage because the damage is outside the
			// lines the hunk named. Two such ranges reached a build — a short
			// address, and a stale one where the file had not changed at all
			// and only the caller's belief about which line held what was
			// wrong. `anchor=` is the only guard that catches both, because it
			// is the only one that speaks about the content AT the address:
			// `lines=` compares the address against its own arithmetic, and
			// `sha=` asks whether the whole file moved, which the stale case
			// answers "no". Both stay available and neither satisfies this.
			//
			// Scoped to replace, not delete: every measured incident is a
			// replace, a wrong delete leaves an absence rather than plausible
			// wrong content, and ADR-008 already gives delete the stronger
			// opt-in guard of an expected body. Extending it on shape alone is
			// the symmetry argument ADR-027's deferral refuses.
			//
			// Checked here, after resolution, so `3-6`, `/a/,/b/`, `A,+N` and
			// `$` are one case. In plan.validate a pattern has no span yet, so
			// the requirement would have been conditional on address form —
			// the hole ADR-026 and ADR-027 each found once.
			if h.Op == "replace" && end > start && h.Anchor == "" {
				// ADR-164 T1: a field report's caller gave a matching sha= and
				// took it for this guard; lines= can be taken for it the same
				// way. Each clause is said only when its guard is there.
				guardNote := ""
				if h.SHA != "" {
					guardNote += "; sha= checks that the whole file is unchanged, not which lines this range covers"
				}
				if h.Lines >= 0 {
					guardNote += "; lines= checks how many lines this range covers, not which"
				}
				fail(h, "replace of %s covers %d lines and carries no anchor=: say anchor=\"<text from the first line>\" so a wrong range fails instead of overwriting%s",
					addrString(start, end), end-start+1, guardNote)
				continue
			}
			// ADR-052. A multi-line replace whose ledger never covered the
			// line after End is the wrap-tail miss: the surviving closer sits
			// there, and the receipt cannot show it. Line spans only. Force
			// does not waive a partial observation — Force is for the hunk's
			// own lines. A nil ledger still skips every ledger check, which
			// is what the engine's own tests use.
			//
			// EOF (end == last line) skips: there is no End+1. Requiring
			// Start-1 would be a different miss. Insert falls out.
			//
			// The refusal names the line number, not the closer's text:
			// quoting End+1 would read back a line nobody was served
			// (ADR-028).
			// ADR-190: a quote licenses the line after the range only as its kept
			// tail. Any other quoted hunk needs that line from a ledger entry that
			// still describes this file, and a file with none is refused, where
			// covered() would wave it through.
			after := obs
			if haveObs && h.Op == "replace" && end > start && end < total &&
				(obs.SHA != shaBefore || !obs.ServedLine(end+1)) {
				after, _ = evidence.All()
			}
			needAfter := haveObs && !after.Covers(end+1, end+1)
			writtenRec := haveObs && after.Written && !opt.SameCallRewrite
			if writtenRec {
				needAfter = after.SHA != shaBefore || !after.ServedLine(end+1)
			}
			if isQuoted {
				needAfter = tail == 0 && opt.Seen != nil && (!haveObs || after.SHA != shaBefore || needAfter)
			}
			if h.Op == "replace" && end > start && end < total && needAfter {
				hint := ""
				if isQuoted {
					hint = "; or end SEARCH and REPLACE in the same line, which keeps it and quotes it"
				}
				// ADR-208 Decision 5: on a file mrw wrote, the reason ends with the
				// read to make (ADR-203's remedy: --max-cols 0, so a line cut by
				// MRW_MAX_COLS is read whole and licensed).
				kind := refusal.Kind("")
				if writtenRec {
					kind = refusal.LineAfter
					hint += "; the read to make is " + staleRemedySpan(opt.RemedyRoot, asPlan(path), start, end+1)
				}
				if opt.NoShowing {
					// ADR-218 Decision 4: no read here can show the line; the
					// block form quotes it, whatever the plan's format was.
					failK(h, kind, "replace of %s needs a served line after %d (the closer sits below the body): "+
						"send the edit as a search_replace block (mrw write --format=search_replace) whose SEARCH and REPLACE end in the same line, which keeps that line and quotes it; to only remove lines, a delete with anchor= %s",
						addrString(start, end), end, noShowingNote)
				} else {
					failK(h, kind, "replace of %s needs a served line after %d: read line %d (the closer sits below the body)%s",
						addrString(start, end), end, end+1, hint)
				}
				if kind == refusal.LineAfter {
					r := out[h.Index]
					r.Span = [2]int{start, end}
					out[h.Index] = r
				}
				continue
			}
			// ADR-055 --strict-balance: the single-line sibling of the licence
			// above, keyed on nets rather than the ledger. A replace of ONE
			// line whose consumed line opens (or closes) more than it closes
			// (or opens), replaced by a body that does not — the wrap-tail
			// shape, three of the four field breakages. Opt-in: the general
			// "refuse on any delta" was rejected in ADR-054 (strings, generated
			// code). Prose is exempt as in ADR-054; multi-line is the licence's.
			if opt.StrictBalance && h.Op == "replace" && end == start && !IsProse(path) {
				if d, refuse := balanceDelta(orig[start-1:end], h.Body, true); refuse {
					fail(h, "replace of %s under --strict-balance: %s — the replaced line's delimiters do not balance and the body does not match them (the wrap-tail shape); drop the flag for this plan if the brace is inside a string",
						addrString(start, end), d)
					continue
				}
			}
			// A delete is the only op with no body, so a body on one is not
			// content to write: it is the caller's expectation of what the
			// range holds, and it is the one guard mrw cannot compute for them
			// — everything it could derive here comes from the same bytes it
			// would check against (ADR-008). A mismatch fails the hunk, which
			// by ADR-001 abandons the whole plan.
			//
			// Checked AFTER covered() on purpose: the mismatch message quotes
			// the line the file actually holds, and only the ledger check
			// establishes that the caller was served that line (ADR-005). A
			// guard must not become the one thing that reads a file back to
			// someone who never read it.
			if h.Op == "delete" && len(h.Body) > 0 {
				if covers := end - start + 1; len(h.Body) != covers {
					fail(h, "expected removal is %d line(s) but %s covers %d",
						len(h.Body), addrString(start, end), covers)
					continue
				}
				differs := false
				for i, want := range h.Body {
					if orig[start-1+i] == want {
						continue
					}
					// Named the way an anchor failure is: the expectation
					// beside the line actually there, so one attempt is enough
					// to see which of the two is wrong.
					//
					// clip, NOT trim. The commonest mismatch a hand-written
					// body produces is whitespace — a tab against four spaces,
					// a dropped trailing space, a stray CR — and trimming both
					// sides before printing them renders the two IDENTICAL on
					// screen, which is the refusal this task's Stop Condition
					// names as worse than no guard. %q makes what is left
					// legible: a tab as \t, a CR as \r, a trailing space held
					// inside the quotes.
					fail(h, "expected removal differs at line %d: plan says %q, file has %q%s",
						start+i, clip(want), clip(orig[start-1+i]), markTeach(orig, start+i, want))
					differs = true
					break
				}
				if differs {
					continue
				}
			}
			rh := h.resolveTo(start, end, h.Op)
			rh.staleNumbered, rh.staleLine = staleMarks(h, licence, opt, quoted, total, start, end)
			resolved = append(resolved, rh)
		default:
			fail(h, "unsupported op %q", h.Op)
		}
	}
	if !ok {
		// Another hunk of this file failed validation: report the stale numbers
		// too, so one round of reads covers them (ADR-203). The overlap check
		// below does not run, so an overlap among them is not judged here.
		for _, h := range resolved {
			if h.staleLine != 0 {
				failStale(h, h.staleLine)
			}
		}
		return nil, false, ""
	}

	// Order by the original line each hunk begins at. Insertions sort before
	// consuming hunks at the same position so that "insert before N" and
	// "replace N-M" compose predictably; ties break on plan order.
	sort.SliceStable(resolved, func(i, j int) bool {
		a, b := resolved[i], resolved[j]
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		ai, bi := a.Op == "insert", b.Op == "insert"
		if ai != bi {
			return ai
		}
		return a.Index < b.Index
	})

	var (
		res    []string
		cursor = 1
		// padAfter is the written-file index (len(res) after this hunk's
		// body) at which a later echoPad should start. Attaching during
		// the splice used the original tail; a later hunk that rewrites
		// that tail then left the receipt describing a line the file
		// no longer holds (ADR-052).
		padAfter []struct{ index, after int }
		// closerAfter is padAfter's twin for ADR-119's closer hint: judged on
		// the written file once every hunk has spliced, because a later hunk
		// may rewrite the lines after this body.
		closerAfter []struct {
			index, after   int
			replaced, body []string
		}
	)
	// ADR-214: line1 is where original line 1 sits in res (-1 when a hunk
	// consumed it) and firstHunk the hunk whose body is res[0] (-1 when it is
	// not a body), the provenance settleMark judges the first output line by.
	line1, firstHunk := -1, -1
	putBody := func(h hunk) {
		if len(res) == 0 && len(h.Body) > 0 {
			firstHunk = h.Index
		}
		res = append(res, h.Body...)
	}
	for _, h := range resolved {
		if h.Start < cursor {
			fail(h, "overlaps an earlier hunk: %s begins before line %d, which a previous hunk already consumed",
				addrString(h.Start, h.End), cursor)
			continue
		}
		// ADR-203: judged after the overlap check, so an overlap is reported as it
		// was before this refusal existed; the refused hunk still consumes its
		// lines, so a hunk it overlaps is reported as overlapping, not as stale.
		if h.staleLine != 0 {
			failStale(h, h.staleLine)
			if h.Op == "insert" {
				cursor = h.Start
			} else {
				cursor = h.End + 1
			}
			continue
		}
		if cursor == 1 && h.Start > 1 {
			line1 = len(res)
		}
		res = append(res, orig[cursor-1:h.Start-1]...)
		cursor = h.Start

		r := HunkResult{Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine, Status: StatusOK}
		r.staleNumbered = h.staleNumbered
		// The lines this hunk CONSUMES, for the balance delta: an insert
		// consumes none, so its original net is zero by construction — which
		// is exactly why a balanced insert in the wrong place is invisible to
		// arm 2 (ADR-054).
		var consumed, written []string
		switch h.Op {
		case "insert":
			putBody(h)
			r.newSpan = [2]int{len(res) - len(h.Body) + 1, len(res)}
			r.Added = len(h.Body)
			written = h.Body
		case "replace":
			putBody(h)
			r.newSpan = [2]int{len(res) - len(h.Body) + 1, len(res)}
			r.Removed, r.Added = h.End-h.Start+1, len(h.Body)
			consumed, written = orig[h.Start-1:h.End], h.Body
			if opt.Preview {
				r.Before, r.After, r.Start = append([]string(nil), consumed...), append([]string(nil), h.Body...), h.Start
			}
			cursor = h.End + 1
		case "delete":
			r.Removed = h.End - h.Start + 1
			r.RemovedFirst, r.RemovedLast = trim(orig[h.Start-1]), trim(orig[h.End-1])
			// A delete WRITES nothing, so its body net is zero by Decision.
			// h.Body here may be ADR-008's expected removal — the consumed
			// lines verbatim — and feeding it in made every guarded delete
			// report nothing. Found by TestRandomisedApplyBalanceFollowsTheDecision.
			consumed = orig[h.Start-1 : h.End]
			cursor = h.End + 1
		}
		// Keyed on SrcOp, not h.Op: resolve turns a create into an insert at
		// line 1 of an empty file, and a create has no replaced lines for its
		// body to be compared against — a row there would be about nothing
		// (ADR-054 §2; found in review after 3b9f772).
		if !IsProse(path) && h.SrcOp != "create" {
			var wrapTail bool
			r.Balance, wrapTail = balanceDelta(consumed, written, false)
			// ADR-056: price --strict-balance with the flag's own predicate.
			// With the flag ON this hunk was already refused above if it
			// matched, so an ok hunk here never counts as would-refuse.
			if h.SrcOp == "replace" && h.End == h.Start {
				r.singleLineCode = true
				r.wrapTail = wrapTail
			}
		}
		if h.SrcOp == "replace" {
			closerAfter = append(closerAfter, struct {
				index, after   int
				replaced, body []string
			}{h.Index, len(res), consumed, h.Body})
		}
		if opt.EchoPad > 0 && (h.Op == "replace" || h.Op == "insert") {
			padAfter = append(padAfter, struct{ index, after int }{h.Index, len(res)})
		}
		r.quotedFile = quotedOnly
		out[h.Index] = r
	}
	if !ok {
		return nil, false, ""
	}
	if cursor == 1 && len(orig) > 0 {
		line1 = len(res)
	}
	res = append(res, orig[cursor-1:]...)
	settleMark(orig, res, line1, firstHunk, out)
	// ADR-214 Decision 5: an original line 1 that was the mark alone, moved to the
	// end of a file with no last terminator, is an empty line that does not land
	// (the splitter does not count it), so the pad and the closer hint judge the
	// lines without it.
	landed := res
	if !origFinal && line1 > 0 && line1 == len(res)-1 && res[line1] == "" {
		landed = res[:line1]
	}
	for _, p := range padAfter {
		r := out[p.index]
		r.Echo = echoPad(landed[:p.after], landed[p.after:], opt.EchoPad)
		out[p.index] = r
	}
	for _, c := range closerAfter {
		r := out[c.index]
		r.Closer = closerHint(c.replaced, c.body, landed[c.after:], c.after+1)
		out[c.index] = r
	}
	if editRename {
		return res, true, "editrename"
	}
	return res, true, ""
}

// text is a file's contents split for editing: its lines with their terminator
// removed, the terminator itself, and whether the last line had one.
//
// The terminator is carried rather than assumed because mrw is an editor, not a
// formatter: a CRLF file must come back CRLF, and — just as important — join()
// must reproduce the ORIGINAL bytes exactly, since internal/seen hashes the raw
// file and a disagreement would make every CRLF file read as "changed behind
// matchLines returns the 1-based numbers of every line the pattern matches.
//
// It returns ALL of them rather than the first, because ADR-013 makes ambiguity
// a refusal and the refusal has to say how many and where. A resolver that
// stopped at the first match could not tell a caller what it was competing with,
// and would be one edit away from silently choosing.
func matchLines(re *regexp.Regexp, lines []string) []int {
	var at []int
	for i, l := range lines {
		if re.MatchString(l) {
			at = append(at, i+1)
		}
	}
	return at
}

// echoPad is the ADR-052 opt-in pad: the first n lines of after, numbered
// as they sit in the written file (one past the body already in written).
func echoPad(written, after []string, n int) []string {
	if n <= 0 || len(after) == 0 {
		return nil
	}
	if n > len(after) {
		n = len(after)
	}
	out := make([]string, n)
	start := len(written) + 1
	for i := 0; i < n; i++ {
		out[i] = fmt.Sprintf("%5d| %s", start+i, after[i])
	}
	return out
}

// delimiterNets counts ASCII opens minus closes in brace, paren, bracket order.
// Delimiters in string literals count too (ADR-054).
func delimiterNets(lines []string) (nets [3]int) {
	for _, line := range lines {
		for _, c := range line {
			switch c {
			case '{':
				nets[0]++
			case '}':
				nets[0]--
			case '(':
				nets[1]++
			case ')':
				nets[1]--
			case '[':
				nets[2]++
			case ']':
				nets[2]--
			}
		}
	}
	return nets
}

// balanceDelta describes the changed nets and reports whether any changed
// family started unbalanced. Strict refusals name only those families (ADR-055).
func balanceDelta(consumed, body []string, strictOnly bool) (description string, wrapTail bool) {
	before, after := delimiterNets(consumed), delimiterNets(body)
	var parts []string
	for i, open := range "{([" {
		if before[i] == after[i] {
			continue
		}
		if before[i] != 0 {
			wrapTail = true
		} else if strictOnly {
			continue
		}
		parts = append(parts, fmt.Sprintf("%c %+d → %+d", open, before[i], after[i]))
	}
	return strings.Join(parts, "; "), wrapTail
}

// joinInts renders line numbers for a refusal message.
func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return "lines " + strings.Join(parts, ", ")
}

// mrw's back".
type text struct {
	lines []string
	eol   string
	final bool // the file ended with a terminator
	// foreign says why the bytes cannot be split into lines (ADR-073), or "".
	foreign string
}

// join renders the text back to the bytes it came from.
func (t text) join() string {
	body := strings.Join(t.lines, t.eol)
	if t.final && len(t.lines) > 0 {
		body += t.eol
	}
	return body
}

// with returns a copy holding different lines and the same conventions.
func (t text) with(lines []string) text { t.lines = lines; return t }

// utf8Mark is the UTF-8 byte order mark (ADR-214).
const utf8Mark = "\xef\xbb\xbf"

// hasMark reports whether a file's first line begins with the mark.
func hasMark(ls []string) bool { return len(ls) > 0 && strings.HasPrefix(ls[0], utf8Mark) }

// landedLines is the line count of the bytes t joins to, as the splitter reads
// them (ADR-214 Decision 5), for a file whose original began with the mark
// (marked): its moved line 1 can leave a trailing empty line the splitter does
// not count. Any other file keeps the count it had before ADR-214.
func landedLines(t text, marked bool) int {
	if !marked {
		return len(t.lines)
	}
	ls, _, _ := lines.Split(t.join())
	return len(ls)
}

// settleMark is ADR-214 Decisions 1 to 3, judged on the assembled output res of
// a file whose original began with the mark. A mark on original line 1 that is
// no longer first is taken off it; the first output line carries exactly one
// mark: original line 1 in place already does, a body that begins with one
// brings the file's own, and anything else (a body without it, a line promoted
// by a deletion) gets it put in front. The previews of the hunk that supplied
// the first line follow it.
func settleMark(orig, res []string, line1, first int, out map[int]HunkResult) {
	if !hasMark(orig) {
		return
	}
	if line1 > 0 {
		res[line1] = strings.TrimPrefix(res[line1], utf8Mark)
	}
	if len(res) == 0 || line1 == 0 {
		return
	}
	if first < 0 || !strings.HasPrefix(res[0], utf8Mark) {
		res[0] = utf8Mark + res[0]
	}
	if r, ok := out[first]; ok && first >= 0 && len(r.After) > 0 {
		r.After[0] = res[0]
		out[first] = r
	}
}

// markTeach is Decision 7's sentence for an exact-match refusal on line 1 of a
// marked file when the caller's text is that line without its mark.
func markTeach(orig []string, n int, want string) string {
	if n != 1 || !hasMark(orig) || strings.TrimPrefix(orig[0], utf8Mark) != want {
		return ""
	}
	return fmt.Sprintf("; line 1 begins with a UTF-8 byte order mark (U+FEFF); an exact match must include it, and a pattern can say ^\\x{FEFF}%s$", regexp.QuoteMeta(want))
}

// readLinesIn splits file path, one under root that rooted.Resolve returned for
// a hunk's path, into lines, reporting the conventions it used and whether it
// existed at all. A missing file is not an error here — create needs to know,
// and so does a hunk that must fail loudly.
//
// It opens through a root held open (rooted.OpenRead, regular.OpenIn), so a
// directory swapped for a link after the boundary decision cannot lead outside
// the root (#727, ADR-007), and a file validation judged regular that was then
// swapped for a FIFO is refused rather than blocking (ADR-109).
//
// The terminators are lines.Split's (ADR-005 §3, moved there by ADR-065 so read,
// --grep, MCP paging and the plan compilers number a file exactly as this does).
func readLinesIn(root, path string) (t text, existed bool, err error) {
	f, _, openErr := rooted.OpenRead(root, path)
	return readLinesFrom(f, openErr)
}

// readLinesFrom splits the open file f, which openErr says whether it opened.
func readLinesFrom(f *os.File, openErr error) (t text, existed bool, err error) {
	if os.IsNotExist(openErr) {
		return text{eol: "\n"}, false, nil
	}
	if openErr != nil {
		return text{eol: "\n"}, false, openErr
	}
	defer func() { _ = f.Close() }()
	// ADR-107: read through a bound, for a file that grew after validation
	// took its size.
	b, err := io.ReadAll(io.LimitReader(f, maxLoadBytes+1))
	if err != nil {
		return text{eol: "\n"}, false, err
	}
	if int64(len(b)) > maxLoadBytes {
		return text{eol: "\n"}, true, errOverLoadLimit{limit: maxLoadBytes}
	}
	if len(b) == 0 {
		return text{eol: "\n"}, true, nil
	}

	t.foreign = lines.Unsplittable(b)
	t.lines, t.eol, t.final = lines.Split(string(b))
	return t, true, nil
}

// maxLoadBytes is the largest file apply reads to edit (ADR-107): the same
// limit as read's maxFileBytes (ADR-104), a variable so a test can set a
// small one.
var maxLoadBytes int64 = 1 << 30

// errOverLoadLimit is readLines' refusal of a file that grew past
// maxLoadBytes after validation took its size (ADR-107).
type errOverLoadLimit struct{ limit int64 }

func (e errOverLoadLimit) Error() string {
	return fmt.Sprintf("the file grew past the %d-byte limit mrw edits while it was read", e.limit)
}

// loadFn is the seam validation reads a file through. A file that grows
// between its stat and its read is not one a test can arrange without it.
var loadFn = readLinesIn

// afterTargetResolveFn runs between the boundary decision on a hunk's file and
// the load of it. It is a seam for a test to swap a directory for a link there
// (#727).
var afterTargetResolveFn = func() {}

// stageFileFn is the seam the staging phase is driven through. A test swaps it
// to fail on a chosen file, because the realistic trigger — an unwritable
// directory — is not one a test can rely on: `chmod 0555` is a no-op for uid 0,
// so a permission-based test silently exercises nothing when CI runs as root,
// which is the defect class this whole guard exists to catch.
var stageFileFn = stageFile

// probeNameFn is the seam the staging probe goes through (ADR-086). A real
// refusal needs a filesystem that refuses a name: APFS does for bytes that are
// not valid UTF-8, and ext4 for none a test can spell.
var probeNameFn = probeName

// probeName asks the filesystem whether it can hold a name that does not exist
// yet, by creating it exclusively and removing it again. lstat of a name APFS
// refuses answers "does not exist", so only a create finds out (ADR-086).
//
// It makes the real path, an empty file another process can see for an instant
// (a probe elsewhere in the directory would not test the name), and removes only
// the file it made: a file another process swapped in meanwhile is not the
// probe, is not mrw's to remove, and stays for the commit to refuse (#728). The
// instant between the identity check and the removal remains.
func probeName(tr *tree, target string) error {
	f, err := tr.createExcl(target, 0o600)
	if err != nil {
		return fmt.Errorf("the filesystem will not create this name: %w", err)
	}
	// The probe file stays open until it is removed: while it is, its inode number
	// cannot be given to another file. Closed first, ext4 reused it for the file
	// swapped in, and identity alone read that file as the probe (review of #744).
	// Windows opens without delete sharing, so the file is closed before its
	// removal there; the file must also be empty and keep the time it was made.
	closed := false
	defer func() {
		if !closed {
			_ = closeProbeFn(f)
		}
	}()
	made, serr := f.Stat()
	if serr != nil {
		return &probeLeftError{err: serr}
	}
	now, lerr := lstatFn(tr, target)
	if errors.Is(lerr, fs.ErrNotExist) {
		return nil
	}
	if lerr != nil {
		return &probeLeftError{err: lerr}
	}
	if !sameFileFn(made, now) || now.Size() != 0 || !now.ModTime().Equal(made.ModTime()) {
		return nil
	}
	if runtime.GOOS == "windows" {
		_ = closeProbeFn(f)
		closed = true
	}
	if err := removeFn(tr, target); err != nil {
		return &probeLeftError{err: err}
	}
	return nil
}

// closeProbeFn is how probeName closes its file, a seam for the test that the file
// is still open when it is removed.
var closeProbeFn = func(f *os.File) error { return f.Close() }

// probeLeftError is probeName's refusal when the probe it created could not be
// removed. Only then is the name mrw's leftover: a create that failed — the
// filesystem refused the name, or another process made it first — left nothing
// of mrw's there (the Codex review of #297).
type probeLeftError struct{ err error }

func (e *probeLeftError) Error() string {
	return "the probe for this name could not be removed and is left in the tree: " + e.err.Error()
}

func (e *probeLeftError) Unwrap() error { return e.err }

// targetCause reports whether err is the target's doing rather than the
// environment's (ADR-132): a cause causeOf names — a permission, another
// process holding the file, a name the system refuses — or a target that no
// longer exists. Everything else, an error nothing names included, is the
// environment's and keeps exit 2: an unknown error keeps the exit it had. A
// probe mrw could not remove is mrw's own leftover (ADR-105), never the
// target's.
func targetCause(err error) bool {
	var left *probeLeftError
	if errors.As(err, &left) {
		return false
	}
	var dotGit *dotGitError
	if errors.As(err, &dotGit) {
		return true
	}
	return causeOf(err) != "" || errors.Is(err, fs.ErrNotExist)
}

// noteProbe names target in LeftBehind when err says the probe mrw created
// there could not be removed, and never otherwise.
func (res *Result) noteProbe(tr *tree, target string, err error) {
	var left *probeLeftError
	if errors.As(err, &left) {
		res.noteIfLeft(tr, target)
	}
}

// commitRenameFn is the seam every COMMIT move goes through: a create's temp
// onto its target, an unlink's file into its aside, a rename, and each step of
// the undo that follows a failure (ADR-066). A realistic trigger — a directory
// that becomes unwritable between staging and commit — is not one a test can
// rely on, so the tests fail one chosen rename here instead.
//
// A tree made by noReplace refuses to replace (#726, #731): the undo, a create's
// install and a rename's destination go through it, so that what another process
// made at the destination is left alone. An edit of a file that exists replaces
// it, through the tree itself.
var commitRenameFn = (*tree).rename

// removeFn is the seam every cleanup removal in this package goes through
// (ADR-105): a staged temp, a directory staging made, a probe, an unlink's
// placeholder and aside. A removal that fails for real — a directory made
// unwritable, a file held open on Windows — is not one a test can rely on, so
// the tests refuse chosen paths here instead.
var removeFn = (*tree).remove

// lstatFn is the seam noteIfLeft asks whether a path is still there. A path
// whose inspection fails for a reason other than "does not exist" — a parent
// that lost search permission — is not one a test can arrange as root.
var lstatFn = (*tree).lstat

// statFn is the seam changedSince asks for a target's state now (ADR-132): a
// stat that fails says whether the target went away or the system failed, and
// the two are classified apart.
var statFn = os.Stat

// cleanUp removes p, which this run made in the tree, and names it in
// LeftBehind when the removal failed and p is still there (ADR-105). The
// error itself is not the verdict: a removal that reports a failure for a path
// that is gone left nothing behind. An empty p is a staged entry that holds
// only directories.
func (res *Result) cleanUp(tr *tree, p string) {
	if p == "" {
		return
	}
	if err := removeFn(tr, p); err != nil {
		res.noteIfLeft(tr, p)
	}
}

// noteIfLeft names p in LeftBehind unless it is known to be gone. Only "does
// not exist" clears it: a path mrw made whose inspection fails for any other
// reason may still be there, and is named (the Codex review of #297). A
// directory still holding something is not named: os.Remove refusing a
// non-empty directory is the guard discard relies on, and whatever is inside
// is either named itself or not mrw's (ADR-004).
func (res *Result) noteIfLeft(tr *tree, p string) {
	fi, err := lstatFn(tr, p)
	// A name the system refuses was never made, so it is not left behind: its
	// lstat answers "name too long" or "invalid name", not "does not exist"
	// (found by ADR-132, whose exit reads LeftBehind).
	if errors.Is(err, fs.ErrNotExist) || platformCause(err) == nameRefused {
		return
	}
	if err == nil && fi.IsDir() {
		if ents, err := tr.readDir(p); err == nil && len(ents) > 0 {
			return
		}
	}
	res.LeftBehind = append(res.LeftBehind, res.rel(p))
}

// leave names p in LeftBehind whatever it is and whatever it holds, unless it is gone:
// a directory mrw displaced and could not put back may hold the only copy of what
// another process put at the path, and noteIfLeft, which passes over a directory that
// still holds something, would hide it (ADR-209).
func (res *Result) leave(tr *tree, p string) {
	if _, err := lstatFn(tr, p); errors.Is(err, fs.ErrNotExist) {
		return
	}
	res.LeftBehind = append(res.LeftBehind, res.rel(p))
}

// noteExtraName names the second name a move left when it could not take it
// back (extraNameError): the receipt then says so in left_behind, though the move
// itself failed and nothing is reported written.
func (res *Result) noteExtraName(tr *tree, err error) {
	var e *extraNameError
	if errors.As(err, &e) {
		res.leave(tr, e.name)
	}
}

// rel spells p root-relative for the receipt. Staging resolves through links,
// so p is compared first with the resolved root, then with the root as given;
// a path neither holds is reported as it is.
func (res *Result) rel(p string) string {
	for _, abs := range rootSpellings(res.Root) {
		if r, err := filepath.Rel(abs, p); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return r
		}
	}
	return p
}

// rootSpellings is root resolved through links, then root made absolute.
func rootSpellings(root string) []string {
	var out []string
	if abs, err := rooted.Abs(root); err == nil {
		out = append(out, abs)
	}
	if abs, err := filepath.Abs(root); err == nil {
		out = append(out, abs)
	}
	return out
}

// stageFile writes t to a temp file beside the RESOLVED target, leaving the
// target untouched. It returns the temp file AND the resolved path to rename
// it onto — both, because resolving here and renaming onto the unresolved path
// would drop the edit onto the symlink itself, which is the case the split of
// this function first got wrong and TestEditingThroughASymlinkKeepsTheSymlink
// caught. Renaming is the caller's second phase; until then nothing in the
// tree has changed.
//
// The temp file is created beside the target rather than in TMPDIR so the
// rename is same-filesystem, which is what makes it atomic. A symlink is
// followed rather than replaced — renaming over the link would leave the edit
// in a new regular file while the file the caller meant stayed untouched, and
// nothing in the receipt would say the tree's shape had changed.
func stageFile(tr *tree, path string, t text) (staged, error) {
	// Through any link, as far as the path exists: an existing file resolves
	// whole, and a file a create is about to make resolves through the
	// directory that holds it, so a create through a linked directory is
	// staged, and reported, where it lands (ADR-076). The root is then handed
	// a path with no link left in it (ADR-106).
	path = rooted.RealAsFarAsItExists(path)
	dir := filepath.Dir(path)
	// ADR-106: a path resolution carried out of the root is refused here, before
	// any directory is recorded as this run's, so a refusal never names a
	// directory outside the root as left behind (the Codex review of #300).
	if _, err := tr.rel(dir); err != nil {
		return staged{}, err
	}
	// Record the directories that are about to come into existence, before
	// creating them, because MkdirAll cannot say afterwards which ones were
	// its doing. Only these are ever removed on an abort — an ancestor that
	// was already there is not this run's to take away.
	missing := missingDirs(dir)
	if err := tr.mkdirAll(dir, 0o755); err != nil {
		// It may have created part of the chain before failing, so the list
		// goes back even here.
		return staged{dirs: missing}, err
	}
	tmp, name, err := tr.createTemp(dir, ".mrw-")
	if err != nil {
		return staged{dirs: missing}, err
	}

	perm := newFileMode // a new file; a replacement keeps its target's mode below
	if fi, err := tr.stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	// A failure below hands the temp file back rather than removing it here:
	// the caller's discard removes it and names it if it stays (ADR-105), so
	// one place both cleans up and reports. The mode and, on Windows, the
	// attributes are set through the open handle, never by name (ADR-106).
	fail := func(err error) (staged, error) {
		_ = tmp.Close() // a step already failed; discard removes the file
		return staged{tmp: name, dirs: missing}, err
	}
	if _, err := tmp.WriteString(t.join()); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	// ADR-076: a staged file is a new file, so the rename that commits it
	// dropped the attributes of the one it replaces; on Windows a Hidden file
	// came out visible. Only Windows has such attributes to carry.
	if err := keepAttributes(tr, path, tmp); err != nil {
		return fail(err)
	}
	// ADR-210: the staged bytes are made durable before the rename that
	// publishes them; the directory entry is synced after the last change.
	if err := SyncTempFn(tmp); err != nil {
		_ = tmp.Close()
		return staged{tmp: name, dirs: missing}, &tempSyncError{Err: err}
	}
	if err := tmp.Close(); err != nil {
		return staged{tmp: name, dirs: missing}, err
	}
	return staged{tmp: name, target: path, dirs: missing}, nil
}

// staged is one file written but not yet renamed into place, and the
// directories that had to be created to hold it.
type staged struct {
	tmp    string   // the temp file, beside target, awaiting its rename
	target string   // the RESOLVED path to rename onto; see stageFile
	dirs   []string // directories this run created, to be taken back on abort
}

// dirsOnly is a staged entry that holds only directories: a rename's
// destination directories made during staging (ADR-066), which discard takes
// back like any other. Its tmp is empty, and os.Remove("") is a harmless no-op.
func dirsOnly(dirs []string) staged { return staged{dirs: dirs} }

// danglingLink returns the deepest existing component of p when it is a link
// that leads nowhere, and "" otherwise: every component above the first one
// that exists exists too, so only that one can be such a link.
func danglingLink(p string) string {
	for q := p; ; q = filepath.Dir(q) {
		if fi, err := os.Lstat(q); err == nil {
			if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				if _, err := os.Stat(q); errors.Is(err, fs.ErrNotExist) {
					return q
				}
			}
			return ""
		}
		if filepath.Dir(q) == q {
			return ""
		}
	}
}

// missingDirs returns dir and each of its ancestors that does not exist yet,
// nearest first. It is called BEFORE MkdirAll, which is the only moment the
// answer is knowable: afterwards every one of them exists and nothing records
// which were already there.
func missingDirs(dir string) []string {
	var missing []string
	for d := dir; ; {
		// Lstat, not Stat: a dangling symlink EXISTS. Stat reports it
		// missing, so it was listed here and discard removed it on abort —
		// deleting a link the run did not make (Codex review of #207).
		if _, err := os.Lstat(d); err == nil {
			break
		}
		missing = append(missing, d)
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return missing
}

// errIdentityUnread is changedSince's cause when a file's identity could not
// be read and an open of it explains nothing: not a cause the target names, so
// it keeps exit 2 (ADR-132).
var errIdentityUnread = errors.New("the file's identity could not be read")

// changedSince says how the file at p differs from what validation stat'ed,
// or "" when it does not, or when validation saw no file there (ADR-106). A
// different file, size or modification time each count; an in-place rewrite
// that keeps both size and time is not seen. It asks by the resolved name: the
// answer only decides whether to refuse, and the rename that follows goes
// through the root. Beside its words it returns the cause of a failure to
// look, nil for a change it saw (ADR-132).
func changedSince(tr *tree, p string, was fs.FileInfo) (string, error) {
	if was == nil {
		return "", nil
	}
	// ADR-107: the leaf itself, through the root, first. The target was
	// resolved to a regular file; a link there now was put there after
	// validation, and a stat that follows it would see the old file and pass.
	if li, err := tr.lstat(p); err == nil && li.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 && was.Mode().IsRegular() {
		return "a link replaced it", nil
	}
	// A stat that fails says why it failed too (ADR-132): a target that is
	// gone is the target's doing, an I/O error is not.
	now, err := statFn(p)
	switch {
	case err != nil:
		return fmt.Sprintf("it can no longer be read (%v)", err), err
	case !sameFileFn(now, now):
		// On Windows os.SameFile loads a file ID lazily and answers false,
		// error swallowed, when that fails: an I/O or resource failure would
		// read as "another file replaced it", the target's doing. An open says
		// what the failure was; one nothing explains is the environment's
		// (the Codex review of #347).
		f, _, oerr := tr.openRead(p)
		if oerr != nil {
			return fmt.Sprintf("its identity could not be read (%v)", oerr), oerr
		}
		_ = f.Close()
		return "its identity could not be read", errIdentityUnread
	case !os.SameFile(was, now):
		return "another file replaced it", nil
	case now.Size() != was.Size():
		return fmt.Sprintf("its size changed from %d to %d bytes", was.Size(), now.Size()), nil
	case !now.ModTime().Equal(was.ModTime()):
		return "its modification time changed", nil
	}
	return "", nil
}

// statHeld describes the file full, under root, as the open descriptor says it
// is: the file the plan will load, and not whatever a name Stat taken first
// happens to reach (#727). What cannot be opened for reading, a FIFO or a file
// the process may not read, is described by name, its metadata only: nothing is
// read from it, and it is refused or reported on its hunk.
func statHeld(root, full string) (fs.FileInfo, error) {
	f, fi, err := rooted.OpenRead(root, full)
	if err == nil {
		_ = f.Close()
		return fi, nil
	}
	if errors.Is(err, regular.ErrNotRegular) || errors.Is(err, fs.ErrPermission) {
		return rooted.StatRead(root, full)
	}
	return nil, err
}

// entryDrift says why the entry as it was before its bytes were read is not the
// entry found after, or "": another file (identity), kind, size or time.
func entryDrift(pre, post fs.FileInfo) string {
	switch {
	case post == nil:
		// A snapshot that cannot be taken after the bytes were read is a change,
		// not a reason to skip the check.
		return "it can no longer be looked at"
	case pre == nil:
		return "it could not be looked at before mrw read it"
	case pre.Mode().Type() != post.Mode().Type():
		return "another kind of file replaced it"
	case !sameFileFn(pre, post):
		return "another file replaced it"
	case pre.Size() != post.Size():
		return fmt.Sprintf("its size changed from %d to %d bytes", pre.Size(), post.Size())
	case !pre.ModTime().Equal(post.ModTime()):
		return "its modification time changed"
	}
	return ""
}

// lstatSource is the entry an unlink or a rename will act on, resolved as the
// commit resolves it, or nil when it cannot be read now.
func lstatSource(full string) (fs.FileInfo, bool) {
	fi, err := os.Lstat(resolvedAt(full))
	if err != nil {
		return nil, true
	}
	// ADR-107: os.Lstat leaves the file ID to be loaded lazily from the path on
	// Windows, where it would read whatever is there when compared. Loaded now; an
	// entry whose ID cannot be loaded is refused, as a target is (review of #744).
	if !sameFileFn(fi, fi) {
		return nil, false
	}
	return fi, true
}

// srcChangedSince says why the entry an unlink or a rename acts on is no longer
// the one validation saw, or "" (#730). Like changedSince it compares file
// identity, size and modification time, but of the entry itself: the step acts on
// a link, not on what the link leads to. Where the identity cannot be loaded
// (Windows, lazily) the kind, size and time still decide. The instant between
// this check and the step's own rename remains.
func srcChangedSince(tr *tree, w pending) string {
	if w.src == nil {
		// No snapshot only for the move of a file this plan edited (ADR-114): its
		// entry is the one the edit just wrote. An unlink or a rename always has
		// one, or was refused at validation (entryDrift).
		return ""
	}
	now, err := tr.lstat(resolvedAt(w.full))
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		// Not a change: a path the root refuses (ADR-106, a parent swapped for a
		// link) or a lookup that failed is the step's own refusal to make, as before.
		return ""
	case err != nil:
		return fmt.Sprintf("it can no longer be read (%v)", err)
	case now.Mode().Type() != w.src.Mode().Type():
		return "another kind of file replaced it"
	case sameFileFn(now, now) && !sameFileFn(w.src, now):
		return "another file replaced it"
	case now.Size() != w.src.Size():
		return fmt.Sprintf("its size changed from %d to %d bytes", w.src.Size(), now.Size())
	case !now.ModTime().Equal(w.src.ModTime()):
		return "its modification time changed"
	}
	return ""
}

func shaOf(t text) string {
	// Joining small files costs less than a buffered writer. Count an
	// upper bound, stopping before a large file needs a full second scan.
	const block = 4096
	n := 0
	for _, line := range t.lines {
		n += len(line) + len(t.eol)
		if n > block {
			break
		}
	}
	if n <= block {
		sum := sha256.Sum256([]byte(t.join()))
		return hex.EncodeToString(sum[:])
	}

	// Feed exactly the bytes t.join stages without materializing another
	// file-sized string and byte slice. hash.Hash.Write never fails.
	h := sha256.New()
	w := bufio.NewWriterSize(h, block)
	for i, line := range t.lines {
		if line != "" {
			_, _ = w.WriteString(line)
		}
		if i+1 < len(t.lines) || t.final {
			_, _ = w.WriteString(t.eol)
		}
	}
	_ = w.Flush()
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}

func addrString(start, end int) string {
	f := func(n int) string {
		if n == EOF {
			return "$"
		}
		return fmt.Sprint(n)
	}
	if start == end {
		return f(start)
	}
	return f(start) + "-" + f(end)
}

// PathOpAddr is the address a human row prints for a hunk of op whose address renders
// as addr. An unlink or a rename has no line address: its row prints `-` whatever
// the plan's placeholder was (`-`, or the `0` plan.go accepts), because the Addr a
// failed or skipped row carries for one is the unresolved bound, `0` (#649), while
// the row of one that applies already says `-`. The JSON receipt's "addr" keeps the
// value it has (ADR-111): only the rows read by a person go through this.
func PathOpAddr(op, addr string) string {
	if op == "unlink" || op == "rename" {
		return "-"
	}
	return addr
}

// PlanAddr is PathOpAddr for a result row.
func (h HunkResult) PlanAddr() string {
	return PathOpAddr(h.Op, h.Addr)
}

// srcAddrOf renders the address AS THE CALLER WROTE IT, which for a pattern is
// the pattern and not the line it resolves to.
//
// Every verdict echoes this so a report line can be matched back to the plan
// line that produced it. Before ADR-013 that was always a line number, and a
// patterned hunk reported `0` — the unresolved bound — which named nothing the
// caller had typed and nothing the file contained.
func srcAddrOf(i Input) string {
	var s string
	if i.StartPat == nil {
		s = addrString(i.Start, i.End)
	} else {
		s = "/" + i.StartPat.String() + "/"
		if i.EndPat != nil {
			s += ",/" + i.EndPat.String() + "/"
		}
	}
	// The receipt echoes the address the caller WROTE. Dropping the relative
	// end reported `3,+1` as `3`, which hides the span the hunk consumed.
	if i.RelEnd > 0 {
		s += ",+" + strconv.Itoa(i.RelEnd)
	}
	// occurrence= is part of WHICH line the caller named (ADR-118): without it
	// two hunks picking the first and third match echo the same address.
	if i.Occurrence > 0 {
		s += " occurrence=" + strconv.Itoa(i.Occurrence)
	}
	return s
}

// staleMarks is ADR-200's predicate, taken where apply holds the selected
// observation, the op as the caller wrote it and the resolved bounds, and
// ADR-203's refusal acts on it. numbered: the hunk addresses lines by number
// alone, names at least one, carries no anchor= and no quote, in a write
// judged against a ledger, not forced and not computed by mrw, whose record of
// the file is whole and written-shaped, so a number from an earlier read can
// name another line in it. The second result is the first line it addresses
// that is not shown in that record (every line of a range; the line an insert
// names), or 0: the line the refusal names.
//
// ADR-218 Decision 4 adds a refusal that is not a mark: under Options.NoShowing
// the same hunk on a PARTIAL written-shaped record returns its first unshown
// line too, with numbered false, so ADR-200's count is what it was. There a
// ranged read is a licence with no showing, which the ledger cannot tell from
// the lines a search_replace write produced.
func staleMarks(h hunk, licence Seen, opt Options, quoted map[int]int, total, start, end int) (bool, int) {
	if opt.Force || opt.Computed || !licence.Written || (!licence.Whole() && !opt.NoShowing) {
		return false, 0
	}
	// A start of `$` names the last line wherever it is: `$` alone and `$-N`.
	if _, q := quoted[h.Index]; q || h.Anchor != "" || h.StartPat != nil || h.Start == EOF {
		return false, 0
	}
	switch h.Op {
	case "insert-after":
		// insert-after 0 is the top of the file: no line is named.
		if start < 1 {
			return false, 0
		}
	case "insert-before":
		// Line 1 and one past the last line are positions, not lines.
		if start < 2 || start > total {
			return false, 0
		}
	case "replace", "delete":
	default:
		return false, 0
	}
	return licence.Whole(), licence.FirstUnshown(start, end)
}

// staleRemedy is the read the stale-number refusal names: a command the caller
// can paste when the path (and the root, when one is named) needs no quoting in
// any shell mrw meets, and a description otherwise (ADR-203). The command carries
// --max-cols 0, so the read shows the line whole even under MRW_MAX_COLS. A
// single-letter path would read as a drive on Windows (`a:8`), so it is described,
// not commanded. root is the checkout as the command line named it when that is
// not the working directory (RemedyRoot): the command is pasted where the caller
// is, so it says where the root is.
func staleRemedy(root, p string, line int) string {
	return staleRemedySpan(root, p, line, line)
}

// staleRemedySpan is staleRemedy for the lines from through to. The line-after
// refusal names the range from the start of the edit through the line after it,
// under the plan's own spelling: the ledger is per spelling, so a read of the
// one line after, made under an alias (a case-folded name, a link), would leave a
// partial record that the retry refuses again (review of #745).
func staleRemedySpan(root, p string, from, to int) string {
	return remedyFor(runtime.GOOS == "windows", root, p, from, to)
}

// remedyFor is staleRemedySpan for a platform given, so a test can ask both.
func remedyFor(windows bool, root, p string, from, to int) string {
	cp, okP := shellForm(windows, p)
	okP = okP && p != "" && p[0] != '-' && len(p) > 1
	prefix := "mrw"
	ok := okP
	if root != "" {
		cr, okR := shellForm(windows, root)
		ok = ok && okR && root[0] != '-'
		prefix = "mrw --root " + cr
	}
	spans := fmt.Sprintf("%d", from)
	words := "line " + spans
	if from != to {
		spans = fmt.Sprintf("%d-%d", from, to)
		words = "lines " + spans
	}
	command := fmt.Sprintf("%s read --max-cols 0 %s:%s", prefix, cp, spans)
	// cmd.exe refuses a command line over 8,191 characters: such a command could not
	// run on Windows, so it is described there; 8,000 leaves room for what the shell adds.
	if ok && !(windows && len(command) > 8000) {
		return command
	}
	// A description names the file and the root as they were written, so the caller
	// can tell which read is meant when no command can be printed (issue #753).
	where := " of " + describedName(p)
	if root != "" {
		where += " under the root " + describedName(root)
	}
	return "a read that shows " + words + where
}

// describedName is a name inside a description: single-quoted as it is, so it can be
// copied as written, and Go-quoted wherever a character could split a line or mislead
// a reader: a control or format character (U+2028, U+2029, U+0085, a bidi mark, a
// zero-width one), a quote, or bytes that are not UTF-8, which JSON would otherwise
// replace silently.
func describedName(s string) string {
	if !utf8.ValidString(s) {
		return strconv.Quote(s)
	}
	for _, r := range s {
		if r == '\'' || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return strconv.Quote(s)
		}
	}
	return "'" + s + "'"
}

// psNumber is a word PowerShell may turn into a number before a native command sees
// it (`1.10` arrives as 1.1, `0x10` as 16, `007` as 7, `2kb` as 2048, `1.e2` as 100):
// any one word, with no `/`, that starts with a digit, or a dot and a digit. PowerShell's
// numeric grammar (hex, binary, decimals, exponents, type and multiplier suffixes,
// digit separators) is wide, so no attempt is made to follow it: a word that starts
// like a number is described, which costs a command for a root such as `2024-reports`.
var psNumber = regexp.MustCompile(`^\.?[0-9][^/]*$`)

// shellForm is s as a command prints it, and whether it needs no quoting in cmd.exe,
// PowerShell 7, Windows PowerShell 5.1, Git Bash and a POSIX shell. Letters, digits,
// `.`, `_`, `-` and `/` are plain, and so is a `~` that is not the first character
// (literal in all of them). On Windows a `\` is a separator, but Git Bash eats a
// backslash, so a path is printed with slashes, which every one of them runs and Go
// reads as the same directory. Git Bash also converts what looks like a POSIX path
// (find_path_start_and_type in msys2_path_conv.cc): it skips leading bytes that are
// not alphanumeric and not one of `/ \ : - .` (in the plain set, only `_`), and
// rewrites the rest if it begins with `/` (`_/worktree`, `__/x`, `_//x`, a UNC
// path); `sub/r1`, `a//b`, `tmp/x` and `./x` it leaves alone, and a drive path
// `X:/…` it copies verbatim when no further colon follows. So on Windows an argument
// is commanded unless, with its leading `_`s stripped, it begins with a separator;
// a `:` is outside the plain set but for the drive's, which also excludes the
// path-list rule (a `:` followed by `/`, `:` or `.` after an earlier `/`). A space and
// every other metacharacter (`& | < > ^ % ! ' " ( ) ; , = $`, a backtick, `@`, `#`,
// `{`, `}`, `*`, `?`, `[`), and a word PowerShell may read as a number, needs quoting.
func shellForm(windows bool, s string) (string, bool) {
	drive := false
	if windows {
		if rest := strings.TrimLeft(s, "_"); rest != "" && (rest[0] == '/' || rest[0] == '\\') {
			return s, false
		}
		s = strings.ReplaceAll(s, `\`, "/")
		drive = len(s) >= 3 && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z') && s[1] == ':' && s[2] == '/'
	}
	i := 0
	if drive {
		i = 2
	}
	for ; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' || c == '/' || c == '~' && i > 0) {
			return s, false
		}
	}
	return s, !psNumber.MatchString(s)
}

func trim(s string) string {
	return clip(strings.TrimSpace(s))
}

// anchorMiss is the refusal of an anchor= not in line n of orig. When line n
// holds the anchor once its double quotes are gone and no line holds it as
// written, the likeliest cause is the header splitter taking a " inside
// anchor="…" for quoting — `anchor="    "timeout": 30,"` arrives as
// `    timeout: 30,` — so the refusal says what it saw and names the spellings
// that keep a quote. An anchor some other line holds is a wrong range, and gets
// no such advice: re-anchoring on the addressed line would edit the wrong one.
// The line it quotes is the one the caller was served (ADR-028), quoted as the
// anchor is: exactly, so an indent the anchor keeps is not shown trimmed away.
//
// It ends with where the anchor is (ADR-197): the lines of path that hold it,
// the first anchorMissLines and a count of the rest, or that none does. Line
// numbers only, as the ambiguous-pattern refusal gives them: no content of a
// line the caller may not have been served, and the read guard still judges a
// hunk moved to one of them.
func anchorMiss(anchor string, n int, orig []string, path string) string {
	line := orig[n-1]
	msg := fmt.Sprintf("anchor %q not in line %d: %q", anchor, n, clip(line))
	var at []int
	more := 0
	for i, l := range orig {
		if !strings.Contains(l, anchor) {
			continue
		}
		if len(at) < anchorMissLines {
			at = append(at, i+1)
		} else {
			more++
		}
	}
	switch {
	case len(at) == 1:
		return fmt.Sprintf("%s; the anchor is in line %d", msg, at[0])
	case len(at) > 1 && more == 0:
		return fmt.Sprintf("%s; the anchor is in %s", msg, joinInts(at))
	case len(at) > 1:
		return fmt.Sprintf("%s; the anchor is in %s and %d more", msg, joinInts(at), more)
	case strings.Contains(strings.ReplaceAll(line, `"`, ""), anchor):
		return msg + `; the line holds the anchor without its double quotes, and a " inside anchor="…" is read as the header's quoting: write anchor='…' in single quotes, or each " as \" inside double quotes`
	}
	return fmt.Sprintf("%s; no line of %s holds it", msg, asPlan(path))
}

// anchorMissLines is how many lines holding a missed anchor the refusal names
// before it counts the rest: a short anchor such as `}` is in hundreds.
const anchorMissLines = 5

// clip bounds a line for a message WITHOUT trimming it. It is what trim is
// built on, and the difference matters in exactly one place: a message that
// reports two lines DIFFER must not first remove the whitespace they differ in.
// A caller who typed four spaces where the file has a tab was, before this,
// told `plan says "indented", file has "indented"`.
//
// The cut is on a rune boundary. `trim`'s old byte slice split multi-byte runes
// and, since ADR-008 put trimmed lines into `--json`, encoding one produced
// U+FFFD in a machine-readable field.
func clip(s string) string {
	if len(s) <= 60 {
		return s
	}
	out := make([]rune, 0, 57)
	n := 0
	for _, r := range s {
		w := len(string(r))
		if n+w > 57 {
			break
		}
		out = append(out, r)
		n += w
	}
	return string(out) + "..."
}

// short renders a sha for a message: enough to identify, short enough to read.
func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// shaShown is the on-disk prefix to print next to a mismatched sha= guard.
// Slicing to len(want) panics when the guard is longer than SHA-256.
func shaShown(have, want string) string {
	if len(want) <= len(have) {
		return have[:len(want)]
	}
	return have
}

// resolve turns a hunk's path into the absolute file it names, and refuses one
// that leaves the root.
//
// The boundary itself lives in internal/rooted, because it was implemented here
// first and therefore held only on the write path: a read served ../outside.txt
// happily while this refused it by name.
func resolve(root, path string) (string, error) {
	full, err := rooted.Resolve(root, path)
	// ADR-081: a name refused for its spelling (a device name, a name Windows
	// does not keep as written) is not an escape from the root, and the advice
	// below fits only an escape (the review of #243).
	if rooted.RefusedByName(err) || errors.Is(err, rooted.ErrOwnState) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("%w: a plan may only change files under the directory mrw was pointed at", err)
	}
	if err := rooted.GitDir(root, path); err != nil {
		return "", err
	}
	return full, nil
}

// missingServed is servedAs for a path that does not exist, and nothing for one
// that does, so planPathOp's unlink and rename refusals name what the line ops'
// do without a ledger scan on every path op.
func missingServed(existed bool, root, path string, ledger map[string]Seen) string {
	if existed {
		return ""
	}
	return servedAs(root, path, ledger)
}

// servedAs names the files mrw served the caller whose path ends in a plan path
// that does not exist (ADR-007: mrw says which path it looked for), so a plan
// written from inside a directory — parser_0.py for parsers/parser_0.py — says
// where the file is. Each is checked through resolve, the boundary a write
// meets, so a ledger entry whose file is gone, or that now leads outside the
// root, into .git or into mrw's state, names nothing (the go-reviewer pass).
func servedAs(root, path string, ledger map[string]Seen) string {
	p := filepath.ToSlash(path)
	var found []string
	for k := range ledger {
		ks := filepath.ToSlash(k)
		if !strings.HasSuffix(ks, "/"+p) {
			continue
		}
		full, err := resolve(root, k)
		if err != nil {
			continue
		}
		if fi, err := os.Stat(full); err == nil && fi.Mode().IsRegular() {
			found = append(found, ks)
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Strings(found)
	if len(found) > 3 {
		found = append(found[:3], "…")
	}
	return "; you were served " + strings.Join(found, ", ") + " — every path in a plan is relative to the root"
}

// aliasStatFn stats a ledger key's file. A seam, so a test can count the stats a
// batch pays for.
var aliasStatFn = os.Stat

// groupedFile is a plan path that resolved to an existing file, with the stat
// that identifies it and the plan line of its first hunk — what a later
// spelling of the same file is refused against.
type groupedFile struct {
	path string
	info os.FileInfo
	line int
}

// groupedFiles indexes an identity only when it comes from the captured stat.
// On Windows a second lookup by path could name a different file, so the
// original FileInfo values are compared with os.SameFile instead.
type groupedFiles struct {
	planned int
	// Most plans edit a handful of files. Their comparisons fit here without
	// allocating or hashing, and checking these slots costs at most eight
	// comparisons per file in a large plan.
	small   [8]groupedFile
	used    int
	byID    map[[2]uint64]groupedFile
	unkeyed []groupedFile
}

// add returns the first spelling when f duplicates a target already in the plan.
func (g *groupedFiles) add(f groupedFile) (groupedFile, bool) {
	for _, prior := range g.small[:g.used] {
		if os.SameFile(f.info, prior.info) {
			return prior, true
		}
	}
	if g.used < len(g.small) {
		g.small[g.used] = f
		g.used++
		return groupedFile{}, false
	}
	for _, prior := range g.unkeyed {
		if os.SameFile(f.info, prior.info) {
			return prior, true
		}
	}
	if id, ok := rooted.SnapshotID(f.info); ok {
		if prior, found := g.byID[id]; found {
			return prior, true
		}
		if g.byID == nil {
			// Creates have no captured identity. Cap the initial reservation so a
			// mixed plan with very few existing files does not reserve for all paths.
			g.byID = make(map[[2]uint64]groupedFile, min(g.planned, 512))
		}
		g.byID[id] = f
	} else {
		for _, prior := range g.byID {
			if os.SameFile(f.info, prior.info) {
				return prior, true
			}
		}
		g.unkeyed = append(g.unkeyed, f)
	}
	return groupedFile{}, false
}

// foldClashes returns, by input position, the refusal for each hunk whose name
// differs only by case from a name an earlier hunk leaves on disk, where at
// least one of the two does not exist yet (ADR-071).
//
// ADR-021's os.SameFile answers for files that exist; a create has no inode.
// n.txt and N.TXT created in one plan on APFS or NTFS left one file and lost
// the first body at exit 0. Validation cannot tell a directory that folds case
// from one that does not without writing a probe (ADR-004), so the names are
// compared on every platform. The names a plan leaves are every path with a
// non-path op and every rename destination; a rename's source is not one, so
// a case-only rename is not compared with itself. Two names that both exist
// are left to os.SameFile, so a.txt and A.txt on ext4 both still apply.
func foldClashes(in []Input, exists func(string) bool) map[int]string {
	type named struct {
		name string
		line int
	}
	first := map[string]named{}
	out := map[int]string{}
	for n, i := range in {
		var name string
		switch {
		case i.Op == "unlink":
			continue
		case i.Op == "rename":
			if len(i.Body) != 1 {
				continue
			}
			name = filepath.Clean(i.Body[0])
		default:
			name = filepath.Clean(i.Path)
		}
		if name == "." {
			continue
		}
		key := foldKey(name)
		prior, seen := first[key]
		if !seen {
			first[key] = named{name, i.SrcLine}
			continue
		}
		if prior.name == name || (exists(prior.name) && exists(name)) {
			continue
		}
		out[n] = fmt.Sprintf("%s may name the same file as %s (plan line %d) on a case-insensitive filesystem; one file, one spelling per plan",
			asPlan(name), asPlan(prior.name), prior.line)
	}
	return out
}

// existsUnder reports whether a plan name is on disk under root. A name that
// leaves the root counts as present: it is refused elsewhere, and there is
// nothing to compare it with here.
func existsUnder(root string) func(string) bool {
	return func(name string) bool {
		full, err := resolve(root, name)
		if err != nil {
			return true
		}
		_, err = os.Lstat(full)
		return err == nil
	}
}

// clashAt is the index in hs of the first hunk foldClashes refused, or -1.
func clashAt(hs []hunk, clash map[int]string) int {
	for i, h := range hs {
		if _, ok := clash[h.Index]; ok {
			return i
		}
	}
	return -1
}

// foldKey is name with every rune replaced by the smallest rune of its Unicode
// simple case-folding orbit — the equality strings.EqualFold uses — so s and ſ,
// σ and ς, K and the Kelvin sign are one key. strings.ToLower is not the
// filesystem's fold: s.txt and ſ.txt passed it and APFS kept one of them
// (review of #228). Full folding (ß and ss) and normalization (NFC and NFD)
// need tables the standard library does not carry; the commit catches those.
func foldKey(name string) string {
	var b strings.Builder
	for _, r := range name {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < least {
				least = f
			}
		}
		b.WriteRune(least)
	}
	return b.String()
}

// belowAFile is the refusal for a cleaned root-relative path that lies below
// something that is itself not a directory, or "" when there is none
// (ADR-199). full is the path as resolve returned it. The obstruction is the
// shortest proper prefix that the boundary accepts and whose own entry is
// neither a directory nor a link: a file, or a FIFO or a device.
//
// A link is never the obstruction. One that leads to a directory is walked
// through, so a file below it is found; one that leads anywhere else (a file,
// nothing, itself) ends the search and the path is left to what happens today.
// Where a link leads is the system's to say, differently on each platform (on
// Windows "the path was not found" is also "not a directory", and a junction
// is an irregular file), and another hunk of the plan may make the directory a
// link leads to. A prefix the boundary refuses, or one that cannot be examined,
// ends the search too, so the refusals that exist for those keep their place.
//
// The nearest ancestor of full that exists is found first, by Lstat alone,
// upwards from its parent, and when it is a directory nothing more is done:
// every create of a new file and every rename to a new name comes here, and a
// plan that makes its own directories does so for every file. Judging each
// prefix through the boundary for those cost such a plan a tenth more on
// macOS and a quarter more on Windows (measured on 2,000 creates). full has
// passed the boundary, and these are the names resolving it walked.
func belowAFile(root, path, full string) string {
	if rooted.IsRooted(path) {
		return ""
	}
	if nearestIsDir(filepath.Dir(full)) {
		return ""
	}
	parts := strings.Split(path, string(filepath.Separator))
	for i := 1; i < len(parts); i++ {
		anc := filepath.Join(parts[:i]...)
		full, err := resolve(root, anc)
		if err != nil {
			return ""
		}
		entry, err := os.Lstat(full)
		if err != nil {
			return ""
		}
		mode := entry.Mode()
		switch {
		case mode.IsDir():
			continue
		case mode&(os.ModeSymlink|os.ModeIrregular) != 0:
			// A link, or on Windows a junction or another reparse point: go on
			// to what lies below it. If it does not lead to a directory, the
			// next prefix cannot be examined and the search ends there.
			continue
		case mode.IsRegular():
			return fmt.Sprintf("%s cannot be written: %s is a file, not a directory", asPlan(path), asPlan(anc))
		default:
			return fmt.Sprintf("%s cannot be written: %s is not a directory", asPlan(path), asPlan(anc))
		}
	}
	return ""
}

// nearestIsDir reports whether the nearest ancestor of a path that can be
// examined, the path itself included, is itself a directory. Anything else
// there (a file, a link, wherever it leads) is false: the caller then looks at
// each prefix with care, asking the boundary first. The entry is read with
// Lstat and never followed, so a link is not judged by what it leads to before
// the boundary has been asked about it (the Codex review of #646). A name
// that cannot be examined is passed over like one that does not exist: on
// unix a path below a file answers "not a directory" for every level under
// it, and the file is found above.
func nearestIsDir(dir string) bool {
	for {
		if entry, err := os.Lstat(dir); err == nil {
			return entry.IsDir()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// refuseFile fails hs[at] with reason and skips the file's other hunks: one
// refusal per file, the shape ADR-021 Decision 3 set, reused by ADR-073.
func refuseFile(results map[int]HunkResult, path string, hs []hunk, at int, reason string) {
	for i, h := range hs {
		r := HunkResult{Path: path, Addr: h.SrcAddr, Op: h.SrcOp, SrcLine: h.SrcLine, Status: StatusSkipped}
		if i == at {
			r.Status, r.Reason = StatusFailed, reason
		}
		results[h.Index] = r
	}
}

// lineEditAt is the first of a file's hunks that edits it by line, or -1
// (ADR-073). An unlink or a rename moves the file whole, and a create over an
// existing file is refused later with its own reason, which this must not hide
// (review of #230).
func lineEditAt(hs []hunk) int {
	for i, h := range hs {
		if h.Op != "unlink" && h.Op != "rename" && h.Op != "create" {
			return i
		}
	}
	return -1
}

// readOnlyFor is the refusal for a file whose owner cannot write it, or "". A
// line edit judges the file it reaches, through a link; an unlink or a rename
// moves the entry itself, so it is judged by Lstat, and a link to a read-only
// file may still be removed (ADR-076). The fix it names is this platform's.
func readOnlyFor(path, full string, info os.FileInfo, hs []hunk) string {
	// A create over an existing file is refused for that, with its own
	// reason; the read-only mark must not hide it (review of #237).
	if allCreates(hs) {
		return ""
	}
	mode := info.Mode()
	if lineEditAt(hs) < 0 {
		li, err := os.Lstat(full)
		if err != nil {
			return ""
		}
		mode = li.Mode()
	}
	if !mode.IsRegular() || mode.Perm()&0o200 != 0 {
		return ""
	}
	fix := "chmod u+w " + path
	if runtime.GOOS == "windows" {
		fix = "attrib -r " + path
	}
	return fmt.Sprintf("%s is read-only (%v); mrw does not override a read-only file — clear the mark first: %s", path, mode.Perm(), fix)
}

// sameSpelling reports whether a staged file's path is the plan's own spelling.
// On Windows EvalSymlinks canonicalises a name's case, so readme.md staged as
// README.md is the same file reached by its own name, not through a link — a
// target named there was a false one (Codex review of #237). A link and its
// target differing only by case cannot share a directory on a filesystem that
// folds case.
func sameSpelling(staged, planned string) bool {
	return staged == planned || (runtime.GOOS == "windows" && strings.EqualFold(staged, planned))
}

// allCreates reports whether every one of a file's hunks is a create.
func allCreates(hs []hunk) bool {
	for _, h := range hs {
		if h.Op != "create" {
			return false
		}
	}
	return true
}

// dirSpelling is a plan path spelled as a directory, and the hunk that spelled
// it.
type dirSpelling struct {
	raw   string
	index int
}
