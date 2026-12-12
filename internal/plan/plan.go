// Package plan parses mrw edit plans: a line-oriented format for describing
// several range edits across several files in one document.
//
// The format is deliberately not JSON. A plan is written by an LLM, and output
// tokens are the scarce currency — JSON would escape every newline and quote in
// every code body, inflating the one part of the document that is already large.
// The `@@` header line carries all the structure; everything after it is the
// body, verbatim.
//
//	# comment
//	@@ <path> <addr> <op> [key=value ...]
//	<body line>
//	<body line>
//	@@ ...
//
// Addresses are 1-based and inclusive, and every address in a plan resolves
// against the ORIGINAL file — never against the partially edited one. That is
// what lets a caller read a file once, note several line ranges, and write them
// all in one plan without recomputing offsets after each hunk.
package plan

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/addr"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/lines"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/refusal"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/regular"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/rooted"
)

// EOF is the sentinel address component meaning "the last line of the file".
// It is resolved against the file's real length at apply time, so a plan
// written against a file of unknown length is still exact.
const EOF = -1

// Op is the kind of change a hunk makes.
type Op string

// The operations a hunk may perform. Anything else in the op column is a parse
// error: silently ignoring an unknown op would apply a plan the caller did not
// write.
const (
	OpReplace      Op = "replace"
	OpInsertAfter  Op = "insert-after"
	OpInsertBefore Op = "insert-before"
	OpDelete       Op = "delete"
	OpCreate       Op = "create"
	OpUnlink       Op = "unlink"
	OpRename       Op = "rename"
)

// Addr is an inclusive 1-based line range, or a pair of patterns that resolve
// to one. Start may be 0 for the position before the first line, and either
// bound may be EOF.
//
// ⚠ AN ADDRESS IS LINES OR PATTERNS, NEVER BOTH. When StartPat is non-nil the
// line bounds are meaningless and whoever reads the file fills them in; when it
// is nil the patterns are absent. A half-set pair is the shape that invites a
// resolver to read the wrong field, so ParseAddr never produces one and
// TestAPatternAddressParses asserts it.
//
// Patterns are compiled HERE, at parse time, so a plan carrying an
// uncompilable one is refused as a malformed document before anything touches
// the tree — a cheap refusal, and a parse error rather than a hunk failure.
// ADR-013 records the decision; resolving a pattern to a line belongs to
// internal/apply, which is the only package that knows how long a file is.
type Addr struct {
	Start int
	End   int

	// StartPat and EndPat are the pattern form. EndPat is nil for the
	// single-pattern address `/re/`; both are nil for a line address.
	StartPat *regexp.Regexp
	EndPat   *regexp.Regexp

	// RelEnd is the `A,+N` form (ADR-026): the address ends N lines after its
	// resolved start. 0 means absent — `,+0` is refused, so no caller means it.
	// internal/read.Range.RelEnd is the same field for the read grammar; the
	// two are kept identical by contract §64, which drives both paths.
	RelEnd int
}

// String renders an address in the same syntax the parser accepts, so a
// diagnostic can be pasted back into a plan.
func (a Addr) String() string {
	f := func(n int) string {
		if n == EOF {
			return "$"
		}
		return strconv.Itoa(n)
	}
	var s string
	switch {
	case a.StartPat != nil:
		// A pattern address rendered as a line number was a real defect: an
		// address carrying only a pattern has Start 0, so `/two/,+1` printed
		// as "0,+1" — a number the caller never wrote and cannot paste back.
		s = "/" + a.StartPat.String() + "/"
		if a.EndPat != nil {
			s += ",/" + a.EndPat.String() + "/"
		}
	case a.Start == a.End:
		s = f(a.Start)
	default:
		s = f(a.Start) + "-" + f(a.End)
	}
	if a.RelEnd > 0 {
		s += ",+" + strconv.Itoa(a.RelEnd)
	}
	return s
}

// Hunk is one change to one file.
type Hunk struct {
	Path string
	Addr Addr
	Op   Op
	Body []string

	// SHA, if set, is a prefix of the file's SHA-256 that must match before any
	// hunk in that file applies. It is the whole-file precondition.
	SHA string
	// Lines, if not -1, is how many lines the addressed range must contain.
	// A cheap guard: it costs one token to write and catches the drifted line
	// numbers that a body-less range edit would otherwise silently mangle.
	Lines int
	// Anchor, if set, must appear in the first line of the addressed range.
	// This is the property Edit has and Write lacks — a wrong address fails
	// loudly instead of overwriting the wrong lines.
	Anchor string
	// Raw suppresses the check that refuses a counted body line which parses as
	// a valid header. It is the escape hatch for the one thing body= exists to
	// make possible and the overcount check would otherwise forbid: writing a
	// REAL hunk header as content, which any plan editing this project's own
	// documentation or test fixtures has to do.
	Raw bool
	// CountedBody records that the hunk DECLARED a body= count, whatever the
	// count was. After parsing, a hunk with no body and a hunk written
	// `body=0` are otherwise identical — which is exactly why a `create` whose
	// body went missing could report ok (ADR-027). The count itself is spent
	// during parsing; this is the declaration surviving it.
	CountedBody bool
	// BodyFile, if set, is a root-relative path whose contents are the hunk
	// body (ADR-060). Parse stores the path; LoadBodyFiles fills Body.
	BodyFile string
	// BodyFrom, if set, is a root-relative path whose lines BodyFromAddr names
	// (ADR-167): apply copies them as the hunk body, from the file as it was
	// before the plan, once the ledger shows the caller was served them. A
	// from= hunk carries no Body, no BodyFile and never CountedBody.
	BodyFrom     string
	BodyFromAddr Addr
	// Occurrence, if positive, picks the Nth line the start pattern matches,
	// counted from 1 over the original file (ADR-118). 0 means absent: the start
	// must then match exactly once.
	Occurrence int
	// Quote is the quote= mark the --format=search_replace compiler writes
	// (ADR-190). Parse keeps it as given: only apply, holding the file under
	// the write lock, can say whether it proves the lines it covers.
	Quote string

	// SrcLine is the plan's own line number, for diagnostics.
	SrcLine int
}

// bodyCountLine is a body= option written on a line of its own. In blind
// reading 04 four of seven trials put it under the header (body=1, and
// body=status: x), where an uncounted hunk took it as content and mrw wrote it
// into the file (ADR-070).
var bodyCountLine = regexp.MustCompile(`^\s*body=`)

// MaxLineBytes is the scanner's limit on one native plan line, including its newline.
const MaxLineBytes = 16 * 1024 * 1024

// Parse reads a plan document. It returns every syntax error it found rather
// than the first, because a caller that has to re-emit the plan should learn
// about all of its mistakes in one round trip.
func Parse(r io.Reader) ([]Hunk, error) {
	var (
		hunks      []Hunk
		errs       []string
		cur        *Hunk
		body       []string
		want       int  // remaining explicit body lines, -1 when scanning to next @@
		fixed      bool // whether this hunk declared body=N at all
		strayN     int  // extra non-empty lines after a satisfied body=
		strayFirst string
		strayAt    int
		// broken is set by a header that did not parse and cleared by the next
		// one that does: the lines under a broken header are its body, and
		// reporting each as "text before the first @@ header" buried the one
		// real error under a line per body line (ADR-078).
		broken bool
	)
	flush := func() {
		if cur == nil {
			return
		}
		// body=N is a count, and a count the document does not honour means the
		// caller's picture of their own plan is wrong — the same class of
		// mistake as a drifted line number, which this format refuses.
		if fixed && want > 0 {
			errs = append(errs, fmt.Sprintf("line %d: body=%d declared, %d body line(s) received before end of plan "+
				"(%d missing). Check for missing lines before changing the count", cur.SrcLine, len(body)+want, len(body), want))
		}
		if strayN > 0 {
			errs = append(errs, fmt.Sprintf("line %d: body=%d is satisfied; %d extra line(s) before the next @@; %q is not part of any hunk — recount, omit body=, or body=@path",
				strayAt, len(body), strayN, strayFirst))
		}
		cur.Body = body
		cur.CountedBody = fixed
		hunks = append(hunks, *cur)
		cur, body, want, fixed, strayN, strayFirst, strayAt = nil, nil, -1, false, 0, "", 0
	}

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), MaxLineBytes)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		// Strip a UTF-8 BOM before deciding whether this line is a HEADER, on
		// EVERY line — not just the first.
		//
		// Windows PowerShell 5.1, the powershell.exe that ships with Windows,
		// writes a BOM for `-Encoding utf8` and has no BOM-less option
		// (utf8NoBOM arrived in PowerShell 7). So the obvious way to author a
		// plan there produced a file mrw refused, with a message that said
		// "text before the first @@ header" about a line that IS a header.
		//
		// ⚠ THE FIRST VERSION OF THIS FIX STRIPPED ONLY LINE 1, AND THAT WAS A
		// SILENT WRONG-WRITE. A PowerShell user builds a plan by concatenating
		// fragments, and every fragment carries its own BOM — so the SECOND
		// header arrived as "<BOM>@@ f.txt 3 replace", was not recognised as a
		// header, and became BODY TEXT of the first hunk. Two hunks applied as
		// one, at exit 0, writing the swallowed header into the caller's source
		// file. The same input was REFUSED before that fix: it made a loud
		// failure into a quiet corruption, which is the exact defect class this
		// format exists to prevent. Found in review, 2026-09-03.
		//
		// The strip is for the HEADER TEST ONLY. `line` keeps its original
		// bytes, so a BOM inside a body is still content and is written back
		// verbatim — stripping there would silently edit the caller's text,
		// which is the same sin one layer down. A body line that IS a valid
		// header after the strip is treated exactly as an un-BOM'd one would
		// be: as a header, unless raw= or a body= count says otherwise.
		// Every leading mark, not one: Windows PowerShell 5.1 with a UTF-8
		// $OutputEncoding that has a preamble pipes two (issue #537).
		hdr := strings.TrimLeft(line, "\xef\xbb\xbf")
		// An explicit body= count takes precedence over header detection, so a
		// body may contain lines that themselves start with "@@ ".
		if cur != nil && want > 0 {
			// An OVERCOUNTED body= is the last silent way to lose a hunk: the
			// count runs past this hunk's text and eats the next header and
			// its body as content, after which the plan applies — correctly by
			// its own rules — missing an edit nobody will notice.
			//
			// A body line is refused only when it is a COMPLETE, VALID header,
			// so prose about the format still passes through, and `raw=true`
			// turns the check off for a body that means to contain one. The
			// narrower rule of "fire only when the count runs past the end of
			// the document" was weighed and rejected: the incident that
			// produced this check did not run past the end — the count landed
			// exactly on a header boundary and the plan parsed clean.
			if strings.HasPrefix(hdr, "@@ ") && !cur.Raw {
				if _, _, err := parseHeader(hdr, n); err == nil {
					errs = append(errs, fmt.Sprintf("line %d: %q is a valid header. The hunk on line %d declared body=%d, "+
						"received %d body line(s) before this header, and still owes %d. "+
						"If this starts the next hunk, check the preceding body and its count. "+
						"If the body really contains a header, say raw=true", n, line, cur.SrcLine, len(body)+want, len(body), want))
				}
			}
			body = append(body, line)
			want--
			continue
		}
		// An exhausted count means the hunk is complete. Anything before the
		// next header is text the caller did not account for; absorbing it
		// silently is what made body=0 mean "unbounded" instead of "empty".
		if cur != nil && fixed && want == 0 && !strings.HasPrefix(hdr, "@@ ") {
			// Counted once per hunk, reported at flush: a satisfied count
			// followed by a hundred lines is one mistake. The message names
			// declared N vs extra M so a miscount is visible (ADR-060).
			if t := strings.TrimSpace(line); t != "" {
				strayN++
				if strayN == 1 {
					strayFirst, strayAt = line, n
				}
			}
			continue
		}
		if !strings.HasPrefix(hdr, "@@ ") {
			if cur != nil {
				// Only the first line of an uncounted body, and never a
				// rename's, whose body is a path: that is where the mistake
				// lands. A counted body is the escape for a file that really
				// starts with such a line (ADR-070).
				if len(body) == 0 && cur.Op != OpRename && bodyCountLine.MatchString(line) {
					errs = append(errs, fmt.Sprintf("line %d: %q sits under the @@ header; body= belongs ON "+
						"the header line: @@ <path> <addr> <op> body=<n>. To write this line as content, "+
						"count the body on the header", n, line))
				}
				body = append(body, line)
				continue
			}
			// A header written with a tab after @@ read as prose, and the plan
			// was refused for "text before the first @@ header" on the very
			// line that was meant to be one (ADR-078). Asked before `broken`:
			// under a header that did not parse, a second tab header was
			// swallowed as its body (the review of #239).
			if strings.HasPrefix(hdr, "@@\t") {
				errs = append(errs, fmt.Sprintf("line %d: a header is \"@@ \" with a space, and this line has a tab after @@: %q", n, line))
				broken = true
				continue
			}
			if broken {
				continue
			}
			if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
				errs = append(errs, fmt.Sprintf("line %d: text before the first @@ header: %q", n, line))
			}
			continue
		}
		flush()
		h, explicit, err := parseHeader(hdr, n)
		if err != nil {
			// ADR-015: if a hunk has already been seen, a `@@` line that will
			// not parse is far more often a BODY line than a broken header —
			// documenting this format means writing this format inside a body,
			// and the escape for that is documented in three places and named
			// in none of the errors. Before this the caller was told their op
			// was "starts", plus two consequential errors about the wreckage.
			//
			// Conditional on len(hunks) > 0 deliberately: on the first line
			// there is no body it could belong to, and a hint that fires on
			// every parse failure is noise, which is how a real hint stops
			// being read. TestTheHintsStayQuietOnOrdinaryFailures pins that.
			hint := ""
			if len(hunks) > 0 {
				hint = " — if this is a BODY line that begins with @@, declare body=<n> raw=true" +
					" on the hunk it belongs to, so the count says where the body ends"
			}
			errs = append(errs, fmt.Sprintf("line %d: %v%s", n, err, hint))
			broken = true
			continue
		}
		cur, body, want, fixed, strayN, strayFirst, strayAt, broken = &h, nil, explicit, explicit >= 0, 0, "", 0, false
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading plan: %w", err)
	}
	flush()

	// One kind per reported error, in the same order: what the scan above
	// found is not classified, so it is "".
	kinds := make([]refusal.Kind, len(errs))
	for i := range hunks {
		if err := validate(&hunks[i]); err != nil {
			errs = append(errs, fmt.Sprintf("line %d: %v", hunks[i].SrcLine, err))
			kinds = append(kinds, refusal.KindOf(err))
		}
	}
	if len(errs) > 0 {
		return nil, &ParseError{msg: fmt.Sprintf("plan has %d error(s):\n  %s", len(errs), strings.Join(errs, "\n  ")), Kinds: kinds}
	}
	if len(hunks) == 0 {
		return nil, fmt.Errorf("plan is empty: no @@ headers found")
	}
	return hunks, nil
}

// optionField is a key=value option, whose value may hold a "/" for reasons
// of its own (anchor="a/b", body=@dir/file).
var optionField = regexp.MustCompile(`^\w+=`)

// earlyEnd is the clause an unknown op gets when its address is a pattern that
// a later field shows ended early: an unescaped "/" inside a pattern closes it,
// and the rest of the header is read as the op — a peer's
// `/^\| `scripts/release.mjs` \| edit/` was refused `unknown op "\\|"` (ADR-164 T6).
func earlyEnd(fields []string) string {
	a := fields[1]
	if len(a) < 2 || a[0] != '/' {
		return ""
	}
	// Where the pattern closes, read as splitHeader reads it: a backslash takes
	// the next byte, and `/a/,/b/` is one address. A pattern that closed inside
	// this field left the rest of it in the same token.
	rest, closed := "", false
	for i := 1; i < len(a); i++ {
		switch {
		case a[i] == '\\' && i+1 < len(a):
			i++
		case a[i] == '/' && strings.HasPrefix(a[i+1:], ",/"):
			i += 2
		case a[i] == '/':
			rest, closed = a[i+1:], true
		}
		if closed {
			break
		}
	}
	early := closed && rest != "" && !relEndSuffix.MatchString(rest)
	// A "/" in a later word shows the pattern ran on only when the op the
	// caller meant comes after it: a misspelled op beside `x/y` is just that.
	if !early && laterOp(fields[3:]) {
		for _, f := range fields[2:] {
			if !optionField.MatchString(f) && strings.Contains(f, "/") {
				early = true
			}
		}
	}
	if !early {
		return ""
	}
	// The address is quoted as written: %q would double each backslash.
	return ` — the address "` + a + `" ended at the first unescaped "/"; write a "/" inside a pattern as "\/"`
}

// laterOp reports whether a field names an op, as the one an early end displaced.
func laterOp(fields []string) bool {
	for _, f := range fields {
		switch Op(f) {
		case OpReplace, OpInsertAfter, OpInsertBefore, OpDelete, OpCreate, OpUnlink, OpRename:
			return true
		}
	}
	return false
}

// relEndSuffix is what may follow a pattern in one address: a relative end.
var relEndSuffix = regexp.MustCompile(`^,\+\d+$`)

// parseHeader splits an "@@ path addr op key=value..." line. It returns the
// explicit body line count (-1 when the body runs to the next header).
func parseHeader(line string, srcLine int) (Hunk, int, error) {
	if err := refuseUnquotedAnchorQuote(line); err != nil {
		return Hunk{}, 0, err
	}
	fields, quoted, err := splitHeader(strings.TrimPrefix(line, "@@ "))
	if err != nil {
		return Hunk{}, 0, err
	}
	fields = joinUnquotedAnchorOptions(fields, quoted)
	if len(fields) < 3 {
		return Hunk{}, 0, fmt.Errorf("header needs at least <path> <addr> <op>, got %d field(s)", len(fields))
	}

	h := Hunk{Path: fields[0], Op: Op(fields[2]), Lines: -1, SrcLine: srcLine}
	switch h.Op {
	case OpReplace, OpInsertAfter, OpInsertBefore, OpDelete, OpCreate, OpUnlink, OpRename:
	default:
		return Hunk{}, 0, fmt.Errorf("unknown op %q (want replace, insert-after, insert-before, delete, create, unlink or rename)%s", fields[2], earlyEnd(fields))
	}
	if h.Addr, err = ParseAddr(fields[1]); err != nil {
		// The tokenizer consumed the quotes of a JSON path (`$["a,b"]` reached
		// ParseAddr as `$[a,b]`), and the refusal names the address it was given:
		// it names the address as written instead (#719). Whenever the field is a
		// JSON path, the raw field is used verbatim: only a quote around the `$`
		// itself is left out (`"$".x` is refused as it always was, naming `$.x`),
		// because that quote hides nothing of the address. A key named `$`
		// (`$["$"]`) is not that quote and keeps its own.
		if strings.HasPrefix(fields[1], "$.") || strings.HasPrefix(fields[1], "$[") {
			if rawFields, _, rerr := splitHeaderMode(strings.TrimPrefix(line, "@@ "), true); rerr == nil && len(rawFields) > 1 {
				raw := rawFields[1]
				if rest, ok := strings.CutPrefix(raw, `"$"`); ok {
					raw = "$" + rest
				}
				if raw != fields[1] {
					err = jsonPathRefusal(rawFields[1])
				}
			}
		}
		return Hunk{}, 0, err
	}

	explicit := -1
	// A REPEATED key was last-wins and silent, which is this file's own stated
	// principle inverted: apply.go says "a guard that is parsed and then
	// discarded would be worse than no guard at all — the caller believes the
	// edit is pinned". A hunk written `anchor="NOPE" anchor="a"` applied at
	// exit 0 with the false guard gone (probed 2026-09-01, still true
	// 2026-09-03). Every key is affected, sha= and lines= included.
	//
	// Refused rather than resolved, because there is no correct winner: two
	// guards on one hunk are two different claims about the same edit, and
	// picking either one silently is how the caller keeps believing the other.
	seen := map[string]bool{}
	opts := fields[3:]
	for i, opt := range opts {
		k, v, ok := strings.Cut(opt, "=")
		if !ok {
			if i > 0 && strings.HasPrefix(opts[i-1], "anchor=") {
				return Hunk{}, 0, fmt.Errorf("option %q is not key=value: quote a spaced anchor= with double quotes (anchor=\"…\")", opt)
			}
			return Hunk{}, 0, fmt.Errorf("option %q is not key=value", opt)
		}
		if seen[k] {
			return Hunk{}, 0, fmt.Errorf("%s= given twice: two guards on one hunk are two "+
				"different claims about the same edit, and mrw will not pick one for you", k)
		}
		seen[k] = true
		switch k {
		case "sha":
			// Length AND alphabet. The message has always promised "hex", and
			// checking only the length let sha=zzzzzzzz through to fail later
			// as a content mismatch — which sends the caller looking at their
			// file instead of at their plan (probed 2026-09-01).
			if len(v) < 8 {
				return Hunk{}, 0, fmt.Errorf("sha= needs at least 8 hex characters, got %q", v)
			}
			if len(v) > 64 {
				return Hunk{}, 0, fmt.Errorf("sha= is at most 64 hex characters, got %d", len(v))
			}
			if strings.TrimLeft(strings.ToLower(v), "0123456789abcdef") != "" {
				return Hunk{}, 0, fmt.Errorf("sha= is not hexadecimal: %q", v)
			}
			h.SHA = strings.ToLower(v)
		case "lines":
			if h.Lines, err = strconv.Atoi(v); err != nil || h.Lines < 0 {
				return Hunk{}, 0, fmt.Errorf("lines= wants a non-negative integer, got %q", v)
			}
		case "anchor":
			// An empty anchor asserts nothing while reading exactly like an
			// assertion, and apply reads an empty Anchor as "no anchor given".
			if v == "" {
				return Hunk{}, 0, fmt.Errorf("anchor= needs a value")
			}
			h.Anchor = v
		case "raw":
			if v != "true" {
				return Hunk{}, 0, fmt.Errorf("raw= takes only %q, got %q", "true", v)
			}
			h.Raw = true
		case "occurrence":
			// Digits only, no sign and no leading zero: Atoi alone took "+2"
			// and "02", spellings no read or refusal ever prints (review of #320).
			if v == "" || v[0] == '0' || strings.Trim(v, "0123456789") != "" {
				return Hunk{}, 0, fmt.Errorf("occurrence= wants a positive integer, got %q", v)
			}
			if h.Occurrence, err = strconv.Atoi(v); err != nil || h.Occurrence < 1 {
				return Hunk{}, 0, fmt.Errorf("occurrence= wants a positive integer, got %q", v)
			}
		case "body":
			if strings.HasPrefix(v, "@") {
				p := strings.TrimPrefix(v, "@")
				if p == "" {
					return Hunk{}, 0, fmt.Errorf("body=@ needs a path")
				}
				h.BodyFile = p
				explicit = 0
			} else if explicit, err = strconv.Atoi(v); err != nil || explicit < 0 {
				return Hunk{}, 0, fmt.Errorf("body= wants a non-negative integer, got %q", v)
			}
		case "from":
			if h.BodyFrom, h.BodyFromAddr, err = parseFrom(v); err != nil {
				return Hunk{}, 0, err
			}
		case "quote":
			if v == "" {
				return Hunk{}, 0, fmt.Errorf("quote= needs a value")
			}
			h.Quote = v
		default:
			return Hunk{}, 0, fmt.Errorf("unknown option %q (want sha, lines, anchor, body, from, raw or occurrence)", k)
		}
	}
	if h.BodyFrom != "" {
		switch {
		case h.Op == OpDelete || h.Op == OpUnlink || h.Op == OpRename:
			return Hunk{}, 0, fmt.Errorf("from= copies a body, and %s takes none: its body is an expected removal or a destination", h.Op)
		case explicit >= 0 || h.BodyFile != "":
			return Hunk{}, 0, fmt.Errorf("from= is the hunk's body: it cannot be combined with body= or body=@")
		}
		// The count only exists to stop a body at a header, and a from= hunk has
		// none; validate refuses a line under the header.
		explicit = -1
	}
	// raw= switches off the valid-header check INSIDE a counted body, so
	// without body= there is no body for it to act on and the caller has
	// written a guard that cannot fire — the same class as the duplicate key
	// above, and refused for the same reason.
	if h.Raw && explicit < 0 {
		return Hunk{}, 0, fmt.Errorf("raw=true without body=: raw= only switches off the header " +
			"check inside a counted body, so on its own it guards nothing")
	}
	return h, explicit, nil
}

// workingSetPointer is `@N`, the working set's pointer to a file (ADR-167
// refuses it as a from= source: pointers resolve for the hunk's own path only).
var workingSetPointer = regexp.MustCompile(`^@\d+$`)

// parseFrom reads a from= value, PATH:ADDR (ADR-167). The split is at the LAST
// colon so a source whose name holds one still resolves; a value holding ":/"
// is a pattern address and is refused by name rather than split inside it.
// ADDR is held to the numeric forms N, N-M, A,+N, $ and N-$: the read that
// licensed the copy printed line numbers.
func parseFrom(v string) (string, Addr, error) {
	if strings.Contains(v, ":/") {
		return "", Addr{}, fmt.Errorf("from=%s: a pattern is not a source address: read the lines, then name the numbers the read printed (from=PATH:N-M)", v)
	}
	i := strings.LastIndex(v, ":")
	if i < 0 {
		return "", Addr{}, fmt.Errorf("from=%s: want PATH:ADDR, such as from=%s:3-5", v, v)
	}
	path, tail := v[:i], v[i+1:]
	// Only the path part is asked: the whole value `a:3` reads on Windows as the
	// drive `a:`, which would refuse a one-letter source file.
	if rooted.IsRooted(path) {
		return "", Addr{}, fmt.Errorf("from=%s is a rooted path; from= takes PATH:ADDR with PATH relative to the root", v)
	}
	if path == "" || workingSetPointer.MatchString(path) {
		return "", Addr{}, fmt.Errorf("from=%s: the source is a root-relative path, not a working-set pointer: name the file", v)
	}
	a, err := ParseAddr(tail)
	if err != nil {
		return "", Addr{}, fmt.Errorf("from=%s: %q is not a line address (want N, N-M, A,+N, $ or N-$): %w", v, tail, err)
	}
	// ParseAddr reads "N-" as "N-$" and "-" as no address; a source names its lines.
	if strings.HasSuffix(tail, "-") || a.Start < 1 && a.Start != EOF ||
		a.Start == EOF && (a.End != EOF || a.RelEnd > 0) ||
		a.RelEnd > 0 && a.Start != a.End {
		return "", Addr{}, fmt.Errorf("from=%s: %q is not a source address (want N, N-M, A,+N, $ or N-$, counting from line 1)", v, tail)
	}
	return path, a, nil
}

// joinUnquotedAnchorOptions folds following non-key tokens into an unquoted
// anchor= so `anchor=func openTestStore body=1` is one option. Only that key:
// Accept named the field-report fixture, not sha=/lines=/body=/raw=. Path,
// addr and op are left alone so a file named `anchor=x` is not eaten.
func joinUnquotedAnchorOptions(fields []string, quoted []bool) []string {
	if len(fields) < 4 {
		return fields
	}
	out := append([]string{}, fields[:3]...)
	for i := 3; i < len(fields); {
		f := fields[i]
		if !strings.HasPrefix(f, "anchor=") {
			out = append(out, f)
			i++
			continue
		}
		// A quoted value is already one field. Joining further tokens would
		// swallow a leftover (README's `anchor="class=" ← what you meant`).
		// "Contains a space" is the stripped form of `anchor="func foo"`; a
		// quoted value with no space still must not join.
		if (i < len(quoted) && quoted[i]) || strings.Contains(strings.TrimPrefix(f, "anchor="), " ") {
			out = append(out, f)
			i++
			continue
		}
		cur := f
		i++
		for i < len(fields) && !strings.Contains(fields[i], "=") {
			if strings.HasSuffix(cur, "=") {
				cur += fields[i]
			} else {
				cur += " " + fields[i]
			}
			i++
		}
		out = append(out, cur)
	}
	return out
}

// splitHeader splits on whitespace but keeps double-quoted fields together,
// and single-quoted key=value fields together, so a path with a space or an
// anchor= holding a phrase survives. A single-quoted path is literal.
func splitHeader(s string) ([]string, []bool, error) {
	return splitHeaderMode(s, false)
}

// splitHeaderMode is splitHeader; with raw, the quotes and escaping backslashes
// stay in the fields, which then read as the header was written.
func splitHeaderMode(s string, raw bool) ([]string, []bool, error) {
	var (
		out       []string
		quoted    []bool
		cur       strings.Builder
		inTok     bool
		inQ       bool
		inSQ      bool
		wasQuoted bool
		// inPat is ADR-013's pattern address. A regex is a single token even
		// though it contains spaces — `/^func (s *Store) Get/` is the whole
		// point of the feature and it has two. Without this the header splits
		// mid-pattern and the op is reported as `\(s`, which is what the
		// end-to-end run reported before this existed: the unit tests passed
		// because they called ParseAddr directly and never went through here.
		inPat bool
	)
	// Bytes, not runes (ADR-086): every delimiter below is ASCII and a UTF-8
	// continuation byte is never one, so valid text splits as before, while a
	// byte that is not valid UTF-8 survives instead of becoming U+FFFD — which
	// turned `@@ bad\xffname.txt 0 create` into a file of another name.
	rs := []byte(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case inPat && r == '\\' && i+1 < len(rs):
			// An escape inside a pattern consumes the NEXT rune whatever it is,
			// which is what gives backslash parity for free: `\/` is a literal
			// slash, and `\\` is a literal backslash whose following slash is a
			// real delimiter. Testing only for `\/` fired on the SECOND
			// backslash of `/\\/` and swallowed the closing slash, so the rest
			// of the header — the op included — was absorbed into the address.
			// Third Codex review of PR #125.
			cur.WriteByte(r)
			cur.WriteByte(rs[i+1])
			i++
		case inPat && r == '/':
			cur.WriteByte(r)
			// `/a/,/b/` is one address: swallow the comma and keep scanning.
			if i+2 < len(rs) && rs[i+1] == ',' && rs[i+2] == '/' {
				cur.WriteByte(',')
				cur.WriteByte('/')
				i += 2
			} else {
				inPat = false
			}
		case r == '/' && !inTok && !inQ && !inSQ:
			inPat, inTok = true, true
			cur.WriteByte(r)
		case !inPat && r == '\\' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\'):
			// A backslash escapes a quote or another backslash, so an anchor
			// can name code that itself contains a quote. Without this the
			// quote toggles the quoting state and the backslash survives into
			// the value, producing a guard that matches nothing.
			//
			// ⚠ NOT INSIDE A PATTERN. A regex is passed to the engine verbatim,
			// so unescaping here turned the address `/\\/` — one literal
			// backslash — into `/\/`, whose final slash then read as escaped
			// and the pattern as never closed. The read path accepted the same
			// address, because it does not come through this splitter. Found by
			// the third Codex review of PR #125, and it is the FOURTH scanner
			// in this repository that had its own idea of what a pattern is.
			if raw {
				cur.WriteByte('\\')
			}
			cur.WriteByte(rs[i+1])
			inTok = true
			i++
		case !inPat && !inSQ && r == '"':
			wasQuoted = true
			if raw {
				cur.WriteByte(r)
			}
			// ⚠ NOT INSIDE A PATTERN. A quote is an ordinary regexp character,
			// and toggling on it here CONSUMED it: `/^"foo"$/` reached the
			// parser as `/^foo$/`, a different expression that matched a
			// different line, and the receipt echoed the mutated address rather
			// than what the caller wrote. An odd number of quotes produced
			// "unterminated quote in header" for a legal regex instead. Every
			// pattern test called ParseAddr directly, so none of them came
			// through here. Found by the fourth Codex review of PR #125.
			inQ, inTok = !inQ, true
		case !inPat && !inQ && r == '\'':
			// ADR-040 Decision 4: single quotes quote a key=value, so
			// anchor='func openTestStore' parses. A path written with
			// quotes stays literal — contract §55 and the hook port
			// both treat 'docs/adr/x.md' as that name, not docs/adr/x.md.
			if inSQ || strings.Contains(cur.String(), "=") {
				wasQuoted = true
				if raw {
					cur.WriteByte(r)
				}
				inSQ, inTok = !inSQ, true
			} else {
				cur.WriteByte(r)
				inTok = true
			}
		case (r == ' ' || r == '\t') && !inQ && !inSQ && !inPat:
			if inTok {
				out = append(out, cur.String())
				quoted = append(quoted, wasQuoted)
				cur.Reset()
				inTok, wasQuoted = false, false
			}
		default:
			cur.WriteByte(r)
			inTok = true
		}
	}
	if inPat {
		// ADR-215 Decision 4: a path token that begins with "/" and has no
		// second "/" reads as a pattern that never closes. The reading stays;
		// the sentence says what the caller did.
		if len(out) == 0 {
			return nil, nil, fmt.Errorf("unterminated pattern in header: expected a second /: a plan path is relative to the root and never begins with /")
		}
		return nil, nil, fmt.Errorf("unterminated pattern in header: expected a second /")
	}
	if inQ || inSQ {
		return nil, nil, fmt.Errorf("unterminated quote in header")
	}
	if inTok {
		out = append(out, cur.String())
		quoted = append(quoted, wasQuoted)
	}
	return out, quoted, nil
}

// parsePattern reads the `/re/` and `/re/,/re/` forms. The syntax is the one
// internal/read already accepts, so a caller learns one address language
// rather than two — but the RULE differs, and deliberately: read serving two
// matches is useful, apply editing two matches is a bug. ADR-013's exactly-once
// rule lives in the resolver, not here.
func parsePattern(s string) (Addr, error) {
	// Scan to the closing slash with internal/addr's scanner, which counts
	// backslash PARITY: in `/\\/` the pattern is one literal backslash and the
	// final slash closes it. Shared so this package, internal/read and
	// internal/addr cannot disagree about where a pattern ends.
	end := addr.ClosingDelim(s, 0)
	if end < 0 {
		return Addr{}, fmt.Errorf("pattern %q is never closed: expected a second /", s)
	}
	body := s[1:end]
	rest := s[end+1:]
	start, err := regexp.Compile(body)
	if err != nil {
		return Addr{}, fmt.Errorf("bad pattern %q: %w", body, err)
	}
	if body == "" {
		return Addr{}, fmt.Errorf("empty pattern // matches every line, so it can never resolve to exactly one")
	}
	a := Addr{StartPat: start}
	switch {
	case rest == "":
		return a, nil
	case strings.HasPrefix(rest, ",/"):
		tail, err := parsePattern(rest[1:])
		if err != nil {
			return Addr{}, err
		}
		if tail.EndPat != nil {
			return Addr{}, fmt.Errorf("address %q has more than two endpoints", s)
		}
		a.EndPat = tail.StartPat
		return a, nil
	default:
		return Addr{}, fmt.Errorf("unexpected %q after the pattern in %q", rest, s)
	}
}

// jsonPathRefusal is the refusal of a JSON-path address in a plan, naming s.
func jsonPathRefusal(s string) error {
	return fmt.Errorf("%q: a JSON path is a read address: read it, then address the lines it served", s)
}

// ParseAddr reads an address: "N", "N-M", "N-" (to end of file), "$" (last
// line), "0" (before the first line) or "-" (no address, for create).
func ParseAddr(s string) (Addr, error) {
	// `A,+N` is the N lines after A (ADR-026), cut by internal/addr so this
	// path and the read path recognise and refuse exactly the same strings.
	base, rel, err := addr.CutRelative(s)
	if err != nil {
		return Addr{}, err
	}
	s = base
	switch s {
	case "":
		return Addr{}, fmt.Errorf("empty address")
	case "-":
		return Addr{Start: 0, End: 0}, nil
	case "$":
		return Addr{Start: EOF, End: EOF, RelEnd: rel}, nil
	}
	// A JSON path is a read address (ADR-155): a value's span moves with every
	// hunk above it, and a write resolves against the original file.
	if strings.HasPrefix(s, "$.") || strings.HasPrefix(s, "$[") {
		return Addr{}, jsonPathRefusal(s)
	}
	// A pattern is scanned before anything splits on "-" or ",": those are
	// ordinary characters inside a regex, and cutting first is how `/a-b/`
	// becomes a bad line number.
	if strings.HasPrefix(s, "/") {
		a, err := parsePattern(s)
		if err != nil {
			return Addr{}, err
		}
		// The two-endpoint case is refused in internal/addr, before the pattern
		// is compiled, so both paths refuse `/a/,/b/,+2` in the same words.
		a.RelEnd = rel
		return a, nil
	}
	one := func(t string) (int, error) {
		if t == "$" {
			return EOF, nil
		}
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("bad line number %q", t)
		}
		return n, nil
	}
	// -M is a read's "from the start" (ADR-063); a write address names its
	// first line. Refused by name here rather than as the empty start the cut
	// below would report (blind reading 03, ADR-084).
	if rest, ok := strings.CutPrefix(s, "-"); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
		if n, err := strconv.Atoi(rest); err == nil && n > 0 {
			return Addr{}, fmt.Errorf("%q is a read range; a write address names its first line: 1-%d", s, n)
		}
		return Addr{}, fmt.Errorf("%q is a read range, and a write address names its first line, counting from 1", s)
	}
	lo, hi, ranged := strings.Cut(s, "-")
	start, err := one(lo)
	if err != nil {
		return Addr{}, err
	}
	if !ranged {
		return Addr{Start: start, End: start, RelEnd: rel}, nil
	}
	if hi == "" { // "N-" means N to end of file
		return Addr{Start: start, End: EOF, RelEnd: rel}, nil
	}
	end, err := one(hi)
	if err != nil {
		return Addr{}, err
	}
	return Addr{Start: start, End: end, RelEnd: rel}, nil
}

// emptyBodyAtParse is the empty-body refuse at Parse. body=@ arrives as an
// empty Body plus BodyFile, and from= (ADR-167) as an empty Body plus
// BodyFrom; LoadBodyFiles fills the first after parse and apply the second.
// Refusing here means replace/insert body=@ never load (ADR-060 T7). replace
// body=0 has no BodyFile, so it still refuses (ADR-006). After load, Apply
// still refuses a still-empty replace or insert.
func emptyBodyAtParse(h *Hunk) bool {
	return len(h.Body) == 0 && h.BodyFile == "" && h.BodyFrom == ""
}

// validate checks the parts of a hunk that need no file on disk: op/address
// agreement and whether a body is meaningful for the op.
func validate(h *Hunk) error {
	// A pattern address has no line bounds yet — internal/apply resolves it
	// against the file, which is the only place the file's length is known. So
	// the checks below that reason about Start and End cannot speak about it,
	// and `patterned` is how they say so rather than reading a zero as an
	// address. Everything that does NOT depend on the resolved lines — an empty
	// body, a create with a guard — still applies.
	// ADR-118: occurrence= picks among a pattern's matches, so on any other
	// address it means nothing — refused first, whatever the op, so a create
	// or an unlink carrying it is refused for this and not for something else.
	if h.Occurrence > 0 && h.Addr.StartPat == nil {
		return refusal.New(refusal.OccurrenceAddress, "occurrence= picks among a start pattern's matches, so it needs a /pattern/ address")
	}
	patterned := h.Addr.StartPat != nil
	if h.BodyFrom != "" && len(h.Body) > 0 {
		return fmt.Errorf("from=%s:%s is the hunk's body, and %d line(s) sit under the header: remove them, or drop from= to write them", h.BodyFrom, h.BodyFromAddr, len(h.Body))
	}
	switch h.Op {
	case OpDelete:
		// A body on a delete used to be a hard parse error. It now means "these
		// are the lines I expect to remove" — the caller's own picture of the
		// range, which is the one assertion mrw cannot derive for them. Whether
		// it HOLDS needs the file, so it is checked in internal/apply; there is
		// nothing to check here (ADR-008).
	case OpCreate:
		// A create with no body makes an empty file and used to report `ok`.
		// ADR-006 refuses the same shape for `replace` and the reasoning is
		// not about deletion: a body lost in transit — a truncated emission, a
		// pipe that closed early — is indistinguishable from a body never
		// written, and the receipt cannot tell the caller which happened. A
		// create is very often the LAST hunk of a plan, which is where a
		// truncation loses one. `body=0` is the caller saying they meant it,
		// and it was already legal (ADR-027).
		//
		// The message is its own, not shared with the replace refusal below:
		// each names the remedy for ITS op, and a common string would have to
		// name neither.
		if len(h.Body) == 0 && !h.CountedBody && h.BodyFrom == "" {
			return refusal.New(refusal.CreateEmptyBody, "create with an empty body: say body=0 if you mean an empty file, "+
				"and check the body did not go missing if you do not")
		}
		// A pattern IS an address, so `create` refuses it exactly as it refuses
		// a line number. Gating this on !patterned let `@@ new.go /x/ create`
		// through with `ok` while `@@ new.go 1 create` was refused — two
		// address forms in one grammar have to be refused on the same inputs.
		// Caught in review of PR #74.
		// a line number. Gating this on !patterned let `@@ new.go /x/ create`
		// through with `ok` while `@@ new.go 1 create` was refused — two
		// address forms in one grammar have to be refused on the same inputs.
		// Caught in review of PR #74.
		if h.Addr.StartPat != nil {
			return refusal.New(refusal.CreateAddress, "create takes no address, use %q or %q", "-", "0")
		}
		if !patterned && (h.Addr.Start != 0 || h.Addr.End != 0) {
			return refusal.New(refusal.CreateAddress, "create takes no address, use %q or %q", "-", "0")
		}
		if h.Addr.RelEnd > 0 {
			return refusal.New(refusal.CreateRelEnd, "create takes no address, so it takes no relative end either: use %q or %q", "-", "0")
		}
		if h.Anchor != "" || h.Lines >= 0 {
			return refusal.New(refusal.CreateGuard, "create takes no anchor= or lines= (the file must not exist yet)")
		}
	case OpUnlink, OpRename:
		if h.Op == OpUnlink && len(h.Body) != 0 {
			return fmt.Errorf("unlink takes no body")
		}
		if h.Op == OpRename && (len(h.Body) != 1 || strings.TrimSpace(h.Body[0]) == "") {
			return fmt.Errorf("rename body is the dest path: one line")
		}
		if h.Addr.StartPat != nil {
			return fmt.Errorf("%s takes no address, use %q", h.Op, "-")
		}
		if !patterned && (h.Addr.Start != 0 || h.Addr.End != 0) {
			return fmt.Errorf("%s takes no address, use %q", h.Op, "-")
		}
		if h.Addr.RelEnd > 0 {
			return fmt.Errorf("%s takes no address, so it takes no relative end either: use %q", h.Op, "-")
		}
		if h.Anchor != "" || h.Lines >= 0 {
			return fmt.Errorf("%s takes no anchor= or lines=", h.Op)
		}
	case OpInsertAfter, OpInsertBefore:
		// A RANGE is a range whether it is written 3-6 or /a/,/b/, and an
		// insertion addresses one line. Whether the two patterns happen to
		// resolve to the same line is not knowable here and does not matter:
		// the caller wrote a range.
		if h.Addr.EndPat != nil {
			return refusal.New(refusal.InsertRange, "%s takes a single line, not a range", h.Op)
		}
		if h.Addr.RelEnd > 0 {
			return refusal.New(refusal.InsertRange, "%s takes a single line, not the range %s", h.Op, h.Addr)
		}
		if !patterned && h.Addr.Start != h.Addr.End {
			return refusal.New(refusal.InsertRange, "%s takes a single line, not the range %s", h.Op, h.Addr)
		}
		if emptyBodyAtParse(h) {
			return refusal.New(refusal.InsertEmptyBody, "%s with an empty body would change nothing", h.Op)
		}
	case OpReplace:
		if !patterned && h.Addr.Start == 0 {
			return fmt.Errorf("replace needs a real line range, got %s", h.Addr)
		}
		// A replace with no body DELETES the addressed lines while reporting
		// "ok". A plan whose body was lost in transit — a truncated emission,
		// an editor eating the last line — would remove code and hand back a
		// receipt saying it succeeded, which is the failure this whole format
		// exists to refuse. The mirror image was already policed: `delete` with
		// a body is an error. Nothing is lost by refusing this one, because
		// deleting lines is what `delete` is for.
		if emptyBodyAtParse(h) {
			return refusal.New(refusal.ReplaceEmptyBody, "replace with an empty body would delete %s — say delete if that is "+
				"what you mean, and check the body did not go missing if it is not", h.Addr)
		}
	}
	if h.Op != OpInsertBefore && h.Addr.Start != EOF && h.Addr.End != EOF &&
		h.Addr.End < h.Addr.Start {
		return fmt.Errorf("address %s ends before it starts", h.Addr)
	}
	return nil
}

// ParseError is a plan that did not parse. Its text is every error found, as
// it always was; Kinds[i] is the kind of the i-th error the text reports, ""
// for one nothing classifies, so a caller compares kinds rather than words
// (ADR-087).
type ParseError struct {
	msg   string
	Kinds []refusal.Kind
}

func (e *ParseError) Error() string { return e.msg }

// LoadBodyFiles fills each hunk's Body from BodyFile, under root. A hunk
// with no BodyFile is left alone. Call after Parse and before Apply.
func LoadBodyFiles(root string, hunks []Hunk) error {
	for i := range hunks {
		p := hunks[i].BodyFile
		if p == "" {
			continue
		}
		if rooted.IsRooted(p) {
			return fmt.Errorf("line %d: body=@%s is a rooted path; body=@ takes a path relative to the root", hunks[i].SrcLine, p)
		}
		full, err := rooted.Resolve(root, p)
		if err != nil {
			return fmt.Errorf("line %d: body=@%s: %w", hunks[i].SrcLine, p, err)
		}
		afterBodyResolveFn()
		// ADR-109: the descriptor readBounded opens decides that the file is
		// regular and how big it is, so a FIFO swapped in, or a path swapped for
		// another file, after the boundary decision is judged as it is (#727: a
		// path Stat taken first could name another file than the open).
		b, err := readBounded(root, full)
		var big errBodyTooBig
		if errors.As(err, &big) {
			return fmt.Errorf("line %d: body=@%s is %d bytes, over the %d-byte limit mrw reads", hunks[i].SrcLine, p, big.size, maxBodyBytes)
		}
		if errors.Is(err, errBodyIsDir) {
			return notRegularBody{line: hunks[i].SrcLine, path: p}
		}
		if errors.Is(err, regular.ErrNotRegular) {
			return notRegularBody{line: hunks[i].SrcLine, path: p}
		}
		if err != nil {
			// A missing file keeps the words its by-name Stat gave: the receipt
			// names the path as it always did.
			var pe *fs.PathError
			if errors.As(err, &pe) && errors.Is(err, fs.ErrNotExist) {
				err = &fs.PathError{Op: "stat", Path: full, Err: pe.Err}
			}
			return fmt.Errorf("line %d: body=@%s: %w", hunks[i].SrcLine, p, err)
		}
		if len(b) == 0 {
			// ADR-207: a delete's body is the lines it expects to remove, and a file
			// of zero bytes is the producer failing, which would switch the check off.
			if hunks[i].Op == OpDelete {
				return fmt.Errorf("line %d: body=@%s is empty (0 bytes), and a delete's body=@ is the lines it expects to remove, so nothing was deleted: give the file the lines you expect, or drop body=@ to delete without an expectation", hunks[i].SrcLine, p)
			}
			hunks[i].Body = nil
			continue
		}
		// ADR-108: split like every other text mrw reads (ADR-065); a split on
		// \n alone kept each \r, and a CRLF body landed as \r\r\n.
		hunks[i].Body, _, _ = lines.Split(string(b))
	}
	return nil
}

// afterBodyResolveFn runs between the boundary decision on a body=@ file and its
// open. It is a seam for a test to swap a directory for a link there (#727).
var afterBodyResolveFn = func() {}

// maxBodyBytes is the largest body file body=@ reads (ADR-108), read's limit;
// a variable so a test can set a small one.
var maxBodyBytes int64 = 1 << 30

// notRegularBody refuses a body file that is not a regular file, in the words
// LoadBodyFiles always used; it wraps regular.ErrNotRegular (ADR-109).
type notRegularBody struct {
	line int
	path string
}

func (e notRegularBody) Error() string {
	return fmt.Sprintf("line %d: body=@%s is not a regular file", e.line, e.path)
}

func (e notRegularBody) Unwrap() error { return regular.ErrNotRegular }

// errBodyIsDir is readBounded's refusal of a directory; errBodyTooBig of a file
// whose descriptor says it is over the limit (ADR-108).
var errBodyIsDir = errors.New("is a directory")

type errBodyTooBig struct{ size int64 }

func (e errBodyTooBig) Error() string { return fmt.Sprintf("is %d bytes", e.size) }

// readBounded reads full, a file under root, through a bound of maxBodyBytes
// plus one byte, for a file that grows after its size was taken. It opens
// through the root held open (rooted.OpenRead, ADR-109, #727): the descriptor
// decides that the file is regular, and what its size is.
func readBounded(root, full string) ([]byte, error) {
	f, fi, err := rooted.OpenRead(root, full)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if fi.IsDir() {
		return nil, errBodyIsDir
	}
	if fi.Mode().IsRegular() && fi.Size() > maxBodyBytes {
		return nil, errBodyTooBig{size: fi.Size()}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBodyBytes {
		return nil, fmt.Errorf("it grew past the %d-byte limit mrw reads while it was read", maxBodyBytes)
	}
	return b, nil
}

// refuseUnquotedAnchorQuote is ADR-060 T3: splitHeader treats " as a quote
// toggle, so an unquoted anchor= with embedded quotes silently matches the
// wrong line. Refuse and name the quoted form.
func refuseUnquotedAnchorQuote(header string) error {
	rest := strings.TrimPrefix(header, "@@ ")
	const key = "anchor="
	for {
		i := strings.Index(rest, key)
		if i < 0 {
			return nil
		}
		if i > 0 {
			c := rest[i-1]
			if c != ' ' && c != '\t' {
				rest = rest[i+len(key):]
				continue
			}
		}
		v := rest[i+len(key):]
		if strings.HasPrefix(v, `"`) || strings.HasPrefix(v, "'") {
			return nil
		}
		if strings.Contains(spanUntilNextKey(v), `"`) {
			return fmt.Errorf("unquoted anchor= contains a double quote: write it as anchor=\"…\"")
		}
		return nil
	}
}

func spanUntilNextKey(v string) string {
	lowest := len(v)
	for _, k := range []string{"sha", "lines", "anchor", "body", "raw"} {
		for _, sp := range []string{" ", "\t"} {
			pat := sp + k + "="
			if i := strings.Index(v, pat); i >= 0 && i < lowest {
				lowest = i
			}
		}
	}
	return v[:lowest]
}
