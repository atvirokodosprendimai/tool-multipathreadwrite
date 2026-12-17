package read

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/lines"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/rooted"
)

// Problem is one path the walk could not serve, and why. A walk reports every
// one and keeps going: this is read.Run's existing batch behaviour — "a missing
// file is reported in the output rather than aborting the batch" — applied to
// discovery, because the other N-1 answers are still worth having.
type Problem struct {
	Path   string
	Reason string
	// Unreadable says the path could not be listed or opened, an I/O failure
	// the walk met, as against a refusal by the walk's own rules: its line says
	// UNREADABLE, as a directory named to read does (#752).
	Unreadable bool
}

// Word is the kind a surface prints before the reason: UNREADABLE for an I/O
// failure, REFUSED for a refusal by the walk's rules.
func (p Problem) Word() string {
	if p.Unreadable {
		return "UNREADABLE"
	}
	return "REFUSED"
}

// WalkOptions is what the caller asked for.
type WalkOptions struct {
	// Pattern selects files. A file with no match is not served and not
	// observed: mrw showed the caller nothing of it.
	Pattern *regexp.Regexp
	// Exclude prunes. Each glob is matched with path.Match against BOTH the
	// cleaned root-relative path AND the basename, and a match on either
	// excludes. The basename half is not a convenience: path.Match's * does not
	// cross a separator and ** is not a token, so "*_test.go" against the full
	// path alone matches no test file anywhere below the root.
	Exclude []string
	// NoIgnore walks every regular file, as ADR-007 did. Without it, a walk
	// inside a checkout skips what its .gitignore files and .git/info/exclude
	// ignore, and every walk skips a discovered binary (ADR-116).
	NoIgnore bool
	// Skipped, when set, receives the counts of what the walk skipped, so a
	// caller can say it: nothing is skipped silently (ADR-116).
	Skipped *WalkSkipped
}

// WalkSkipped counts what a walk skipped under ADR-116's rules. A path the
// caller named is never skipped.
type WalkSkipped struct {
	// Ignored is the files the ignore rules named.
	Ignored int `json:"ignored"`
	// IgnoredDirs is the directories the ignore rules named, pruned unread.
	IgnoredDirs int `json:"ignored_dirs"`
	// Binary is the discovered files that would have matched and are binary
	// (lines.Unsplittable: a UTF-16/32 byte-order mark or a NUL in the first
	// 8 KiB).
	Binary int `json:"binary"`
	// Nested is the directories below a checkout that hold their own .git —
	// another repository, a submodule or a worktree — not entered, as git
	// does not descend into one (ADR-130).
	Nested int `json:"nested"`
	// Unkeepable is the discovered files whose names Windows will not keep — a
	// reserved device name, or a trailing dot or space; only a Windows build
	// refuses either — which Resolve refuses by their own spelling and the walk
	// does not serve (ADR-135). It counts names the listing showed, never what
	// a file held and never where a link leads.
	Unkeepable int `json:"unkeepable"`
	// DeviceNames is the discovered files named for a reserved Windows device
	// (aux.txt, nul), which Resolve refuses by their spelling (ADR-081) and the
	// walk does not serve; counted apart from Unkeepable, since Windows keeps such
	// a name and the reason differs (#752).
	DeviceNames int `json:"device_names"`
	// LinkedDirs is the links — symlinks, and on Windows junctions — to a
	// directory that resolve inside the root and that the walk does not follow
	// (ADR-096), counted rather than dropped in silence (ADR-138). It says a link
	// exists at a name the listing showed, never what its directory holds; a link
	// that leaves the root is refused by Resolve first and is not counted.
	LinkedDirs int `json:"linked_dirs"`
}

// SkipNote is the sentence a surface prints for what a walk skipped
// (ADR-116), naming the flag that walks it; "" when nothing was skipped.
func SkipNote(sk WalkSkipped, flag string) string {
	if sk == (WalkSkipped{}) {
		return ""
	}
	var parts []string
	if sk.Ignored > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) the ignore rules skip", sk.Ignored))
	}
	if sk.IgnoredDirs > 0 {
		parts = append(parts, fmt.Sprintf("%d director(ies) the ignore rules skip, not entered", sk.IgnoredDirs))
	}
	if sk.Binary > 0 {
		parts = append(parts, fmt.Sprintf("%d binary file(s) that matched", sk.Binary))
	}
	if sk.Nested > 0 {
		parts = append(parts, fmt.Sprintf("%d nested repositor(ies), not entered", sk.Nested))
	}
	tail := "; " + flag + " walks them"
	if sk.LinkedDirs > 0 {
		parts = append(parts, fmt.Sprintf("%d link(s) to a directory, not followed", sk.LinkedDirs))
	}
	if sk.DeviceNames > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) named for a Windows device (aux, nul), not served", sk.DeviceNames))
	}
	// Unkeepable counts both kinds (ADR-111: a key keeps its meaning), the device
	// names among them; the note names the others apart from those.
	if other := sk.Unkeepable - sk.DeviceNames; other > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) with a name Windows will not keep", other))
	}
	if sk.Unkeepable > 0 || sk.DeviceNames > 0 || sk.LinkedDirs > 0 {
		// No flag walks any of these; naming one says why.
		tail = "; " + flag + " walks the others, and naming one tells why"
		if sk == (WalkSkipped{Unkeepable: sk.Unkeepable, DeviceNames: sk.DeviceNames, LinkedDirs: sk.LinkedDirs}) {
			tail = "; name one to be told why"
		}
	}
	return "-- skipped: " + strings.Join(parts, ", ") + tail
}

// Walk turns the caller's paths into the Specs read.Run already knows how to
// serve: one per file that matches, addressed by the pattern.
//
// It records NOTHING. Its reads are for matching only — Run's read is the
// authoritative one and the only one that observes (ADR-005), so a file that
// stops matching between the walk and the serve prints nothing and observes
// nothing, which is the honest answer.
//
// The error return is for a root that cannot be resolved, and nothing else.
// Every other failure is a Problem, so one bad path never costs the caller the
// answers about the good ones.
func Walk(root string, paths []string, opt WalkOptions) ([]Spec, []Problem, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	// rooted.Real, not filepath.EvalSymlinks: since Go 1.23 EvalSymlinks
	// leaves a Windows junction as written, so a root reached through one was
	// walked from the junction, which WalkDir Lstats as no directory, and a
	// walk from the root served nothing (ADR-071; review of ADR-096).
	absRoot = rooted.Real(absRoot)
	if len(paths) == 0 {
		paths = []string{"."}
	}

	// One root held open for every file the walk reads (#727): opening one per
	// file cost a syscall and a close each, over a large tree.
	// A root that cannot be held (it is not there) is not an error of the walk:
	// every path judged under it is refused on its own row, as it always was, and
	// nothing is read. The reader is then nil.
	rd, _ := rooted.NewWalkReader(root)
	if rd != nil {
		defer rd.Close()
	}
	w := walker{root: root, absRoot: absRoot, opt: opt, seen: map[string]bool{}, nested: map[string]*ignorer{},
		skipFiles: map[string]bool{}, skipDirs: map[string]bool{}, skipBin: map[string]bool{}, skipNested: map[string]bool{}, skipNames: map[string]bool{}, skipDevices: map[string]bool{}, skipLinks: map[string]bool{},
		sem: make(chan []byte, min(runtime.NumCPU(), maxScanners)), rd: rd, res: rooted.NewResolver(root)}
	prefix, _ := opt.Pattern.LiteralPrefix()
	w.prefix = []byte(prefix)
	for range cap(w.sem) {
		w.sem <- nil
	}
	if !opt.NoIgnore {
		w.ign = newIgnorer(absRoot)
	}
	for _, p := range paths {
		w.consider(p)
	}
	w.flush()
	if opt.Skipped != nil {
		*opt.Skipped = w.skipCounts()
	}
	sort.Slice(w.specs, func(i, j int) bool { return w.specs[i].Path < w.specs[j].Path })
	return w.specs, w.problems, nil
}

type walker struct {
	root     string
	absRoot  string
	opt      WalkOptions
	prefix   []byte
	seen     map[string]bool // cleaned root-relative paths already turned into specs
	specs    []Spec
	problems []Problem
	ign      *ignorer         // nil outside a checkout or under NoIgnore
	res      *rooted.Resolver // resolves what this walk discovers, and dies with it (ADR-131)
	rd       *rooted.Reader   // the root held open for the scans (#727); nil in a hit judge
	// jobs are the candidates offer queued, in the order it was called; sem bounds
	// how many are read at once, and wg waits for them (flush).
	jobs []*scanJob
	// pending is the queued job for each path, so a path offered twice is read once.
	// settled is how many of problems are final: every queued job's `at` is at or
	// past it, so flush rebuilds only what follows and never copies a batch twice.
	settled int
	pending map[string]*scanJob
	sem     chan []byte // each available slot owns one scratch buffer
	wg      sync.WaitGroup
	big     sync.Mutex
	// nested holds each checkout found below the root, by its root-relative
	// "/"-joined directory: its own rules apply beneath it and the outer
	// rules do not, as git keeps a nested repository's files its own.
	nested map[string]*ignorer
	// What the ignore rules and the binary test skipped, by root-relative
	// path, so a path two walks meet counts once, and one served after all
	// counts not at all (skipCounts). starts are the named directories walked.
	skipFiles, skipDirs, skipBin map[string]bool
	// skipNested is the nested repositories the walk did not enter (ADR-130).
	skipNested map[string]bool
	// skipNames is the discovered files Resolve refused for their names (ADR-135).
	skipNames map[string]bool
	// skipDevices is the discovered files Resolve refused for a reserved device
	// name, counted apart from skipNames (#752).
	skipDevices map[string]bool
	// skipLinks is the in-root links to a directory the walk met (ADR-138).
	skipLinks map[string]bool
	starts    []string
}

// consider handles one path the caller named: judgeNamed decides what it is,
// and consider serves a file or walks a directory. Something found by walking
// was not asked for and is skipped in silence; something named is reported.
func (w *walker) consider(p string) {
	n, prob := judgeNamed(w.root, w.absRoot, p)
	if prob != nil {
		w.problems = append(w.problems, *prob)
		return
	}
	if n.dir {
		w.walkDir(n.rel, n.full)
		return
	}
	w.offer(n.rel, n.full, false, n.size)
}

// namedPath is a path the caller named that judgeNamed accepted: rel is the
// root-relative spelling it is served and reported under, full the path to
// read or the directory to walk from, and dir says which.
type namedPath struct {
	rel  string
	full string
	dir  bool
	size int64 // of a file, so offer can keep a large one from being read beside others
}

// judgeNamed judges one path the caller named, before anything is read: it is
// refused (the Problem says why), a regular file to serve, or a directory to
// walk. It is a function of the root and the path alone, so every finder asks
// it the same question (ADR-096 decision 1). absRoot is the root with its links
// resolved, as Walk computes it.
func judgeNamed(root, absRoot, p string) (namedPath, *Problem) {
	asWritten := p
	// An ABSOLUTE path is honoured, not joined — the same command-line
	// convention read.Run already applies (see its argPath block). Without
	// this, `mrw read --grep P /repo/sub` refused a directory that plain
	// `mrw read /repo/sub/f.go` serves, because Resolve joined it onto the
	// root and looked for /repo/repo/sub. One surface honoured the convention
	// and its sibling did not, which is the asymmetry nobody expects.
	//
	// Found by an independent review, 2026-09-03.
	if rooted.IsRooted(p) {
		abs, absErr := rooted.Abs(root)
		if absErr != nil {
			return namedPath{}, &Problem{Path: p, Reason: absErr.Error()}
		}
		cleaned := rooted.Real(p)
		if !rooted.Contains(abs, cleaned) {
			// Named, so it is reported rather than skipped: rule 5.
			return namedPath{}, &Problem{
				Path:   p,
				Reason: "is outside the root " + abs + ": walk it with --root pointed where you mean",
			}
		}
		if rel, relErr := filepath.Rel(abs, cleaned); relErr == nil {
			// ADR-076: Real cleaned the separator away; it is kept, so the
			// spelling is judged below as the caller wrote it (Codex review
			// of #237).
			if rooted.SpelledAsDirectory(p) {
				rel += string(filepath.Separator)
			}
			p = rel
		}
	}
	full, err := rooted.Resolve(root, p)
	if err != nil {
		// A file spelled as a directory (a.txt/, a.txt/.) is UNREADABLE, as a
		// direct read says of it (read.go, ADR-076 Decision 1): the OS refuses
		// that open with ENOTDIR. Every other refusal here (outside the root, mrw's
		// own state, an ADR-134 hard link to it, a device name) is mrw's own rule,
		// and REFUSED (#765) — except that the resolver judges the spelling first,
		// so a state file or such a hard link spelled with a trailing separator
		// gets the spelling's UNREADABLE, as a direct read gives it.
		return namedPath{}, &Problem{Path: p, Reason: err.Error(), Unreadable: errors.Is(err, rooted.ErrNotADirectory)}
	}
	fi, err := os.Stat(full)
	if err != nil {
		// The OS could not stat what the caller named: it is not there (a dangling
		// link included) or it may not be looked at. That is an I/O failure, and
		// UNREADABLE, as a direct read of the same name says (#752, #764); REFUSED
		// is kept for mrw's own rules, such as a path outside the root, above.
		return namedPath{}, &Problem{Path: p, Reason: err.Error(), Unreadable: ioFailure(err)}
	}
	if fi.IsDir() {
		// ADR-096 decision 3: a path that resolves to the root IS the root,
		// walked from its resolved path. Walked from a link's own path,
		// WalkDir would Lstat its start, see no directory, and drop it.
		realRoot := rooted.Real(absRoot)
		target := rooted.Real(full)
		if target == realRoot {
			return namedPath{rel: p, full: absRoot, dir: true}, nil
		}
		// ADR-096 decision 2: the walk follows no link to a directory, so
		// one the caller names is refused with the directory to name. full
		// is joined and cleaned, so `dlink/` and `dlink/.` are asked about
		// the link itself. IsDir rather than ModeSymlink, so a Windows
		// junction (ModeIrregular since Go 1.23, ADR-071) meets the same
		// test. An absolute spelling was resolved by Real above and names
		// the directory itself here, so it is walked, as v1.31.0 walks it.
		if lfi, err := os.Lstat(full); err == nil && !lfi.IsDir() {
			t := target
			if rel, relErr := filepath.Rel(realRoot, target); relErr == nil {
				t = filepath.ToSlash(rel)
			}
			return namedPath{}, &Problem{
				Path:   asWritten,
				Reason: "is a link to the directory " + t + ", and a walk does not follow a link: name " + t,
			}
		}
		return namedPath{rel: p, full: full, dir: true}, nil
	}
	if !fi.Mode().IsRegular() {
		return namedPath{}, &Problem{Path: p, Reason: lines.NotRegular}
	}
	return namedPath{rel: p, full: full, size: fi.Size()}, nil
}

// walkDir descends. A symlinked directory is never entered, and the walk does
// not have to check: filepath.WalkDir does not follow symlinks, so one arrives
// as a non-directory entry and is refused by the regular-file test below —
// ADR-007 rule 3, enforced by the walk itself rather than by a guard.
func (w *walker) walkDir(named string, full string) {
	// How many components of the path a caller named: those directories do not
	// prune what is below them (ADR-116, Ignored).
	from := 0
	if r := filepath.ToSlash(w.rel(full)); r != "" && r != "." {
		from = strings.Count(r, "/") + 1
	}
	// A named start inside a nested checkout takes that checkout's rules.
	if r := filepath.ToSlash(w.rel(full)); r != "" && r != "." {
		parts := strings.Split(r, "/")
		for i := 1; i <= len(parts); i++ {
			d := strings.Join(parts[:i], "/")
			w.noteNested(d, filepath.Join(w.absRoot, filepath.FromSlash(d)))
		}
		w.starts = append(w.starts, r)
	}
	// The ENUMERATION is by name, on purpose (#727): a listing is names and
	// types, not content, filepath.WalkDir does not follow a link, and moving it
	// to the held root would be a different walker. What a directory swapped for
	// a link out of the root during the walk can show is the NAMES of the entries
	// below it; every one is then read through the held root (scanRead), which
	// refuses the outside path, so no byte of outside content is served.
	err := filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == full {
				return err
			}
			w.problems = append(w.problems, Problem{Path: w.rel(p), Reason: err.Error(), Unreadable: true})
			return fs.SkipDir
		}
		rel := w.rel(p)
		if d.IsDir() {
			if p == full {
				return nil
			}
			if d.Name() == ".git" || w.excluded(rel) {
				return fs.SkipDir
			}
			// ADR-116: an ignored directory is pruned, not entered.
			r := filepath.ToSlash(rel)
			if w.ignored(r, true, from) {
				w.skipDirs[r] = true
				return fs.SkipDir
			}
			// ADR-130: a repository below a checkout is another project's,
			// and git does not descend into it.
			abs := filepath.Join(w.absRoot, rel)
			if w.nestedBelowCheckout(r, abs) {
				w.skipNested[r] = true
				return fs.SkipDir
			}
			w.noteNested(r, abs)
			return nil
		}
		// THE BOUNDARY, on the discovered path. `consider` resolves a NAMED
		// path, so an explicit `../outside` was always refused — but an entry
		// found by WALKING reached os.Stat and os.ReadFile with the path the
		// walk built, never through rooted.Resolve. A symlink inside the root
		// pointing at a file outside it was therefore READ to match against,
		// and although read.Run refused to SERVE it afterwards, the two
		// outcomes differ: a pattern that matched printed a REFUSED line
		// naming the resolved out-of-root path, one that did not printed "no
		// file matched". That is a pattern oracle over files outside the root,
		// paid for with a real read of their bytes.
		//
		// ADR-007 rule 3 already said every candidate passes rooted.Resolve;
		// this is that sentence being true on both paths. Found by an
		// independent review, 2026-09-03 — the existing boundary tests covered
		// an explicit ../ and an IN-root symlink, so nothing failed.
		full, err := w.res.Resolve(rel)
		if err != nil {
			// Discovered, not named: not served, per rule 2, and not reported by
			// path — that would re-create the oracle in the problem list. A name
			// Windows will not keep is refused by its spelling alone, so it is
			// COUNTED (ADR-135): a count says a name exists, never what it held.
			if rooted.UnkeepableName(err) {
				// The caller's own rules come first, as for a link below: an
				// excluded name is not reported, and one the ignore rules name is
				// the ignored file it is. A reserved device name is counted apart
				// from the other names (#752).
				r := filepath.ToSlash(rel)
				switch {
				case w.excluded(rel):
				case w.ignored(r, false, from):
					w.skipFiles[r] = true
				case rooted.DeviceName(err):
					w.skipDevices[r] = true
				default:
					w.skipNames[r] = true
				}
			}
			return nil // discovered, not named: skipped in silence (rule 2, above)
		}
		// Resolve, THEN ask what it is: a symlink to an in-root regular file
		// is a candidate, a FIFO or device is not.
		st, err := os.Stat(full)
		if err != nil || !st.Mode().IsRegular() {
			// ADR-138: a link to a directory is counted. IsDir on the Lstat, not
			// ModeSymlink, so a Windows junction is a link too (ADR-096).
			if err == nil && st.IsDir() {
				if lfi, lerr := os.Lstat(full); lerr == nil && !lfi.IsDir() {
					// The caller's own rules come first, as for a file: an excluded
					// name is not reported, and a name the ignore rules name is the
					// ignored directory it is, pruned (the Codex review of #369).
					r := filepath.ToSlash(rel)
					switch {
					case w.excluded(rel):
					case w.ignored(r, true, from):
						w.skipDirs[r] = true
					default:
						w.skipLinks[r] = true
					}
				}
			}
			return nil // any other discovered non-file is skipped in silence
		}
		if w.excluded(rel) {
			return nil
		}
		if r := filepath.ToSlash(rel); w.ignored(r, false, from) {
			w.skipFiles[r] = true
			return nil
		}
		w.offer(rel, full, true, st.Size())
		return nil
	})
	if err != nil {
		w.problems = append(w.problems, Problem{Path: named, Reason: err.Error(), Unreadable: true})
	}
}

// maxScanners bounds the files read at once. A walk of a large tree is syscall
// bound (open, fstat, read, close per file), so reading several together is
// what a walk waits on; more than this only queues in the kernel.
const maxScanners = 8

// scanRead reads one candidate under the walk's root: whole, up to ADR-104's cap,
// when budget is 0, else up to budget bytes, or errBudget. It opens through the
// root the walk holds open (rooted.Reader), so a directory swapped for a link
// after the walk found the file cannot lead outside it (#727). It is a variable
// so a test can swap it for a counter of the reads in flight.
var scanRead = func(rd *rooted.Reader, path string, budget int64, scratch []byte) ([]byte, error) {
	if rd == nil {
		return nil, fs.ErrNotExist
	}
	if budget == 0 || budget >= maxFileBytes { // the cap is the tighter bound, and its refusal is worded by readCapped
		return readCappedWith(rd, path)
	}
	return readBudgetWith(rd, path, budget, scratch)
}

// errBudget is readBudget's answer to a file longer than its budget.
var errBudget = errors.New("longer than the scan budget")

// readBudgetWith reads path, under the root rd holds, whole if it is at most
// budget bytes, else errBudget (#727). A job takes one scan
// slot on the strength of a stat made earlier; a file that has grown since, or
// a regular file whose stat underreports, must not be held whole beside seven
// others (the Codex review of #525), so such a job is read again alone.
func readBudgetWith(rd *rooted.Reader, path string, budget int64, scratch []byte) ([]byte, error) {
	f, fi, err := rd.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if fi.Mode().IsRegular() && fi.Size() > budget {
		return nil, errBudget
	}
	b, err := readSized(f, fi.Size(), budget, scratch)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > budget {
		return nil, errBudget
	}
	return b, nil
}

// flushEvery is how many offers are queued before they are applied. Without
// it every job, a non-match too, stays in memory until the walk ends.
const flushEvery = 256

// bigFile is the size from which a file is read alone. Even a search
// that stops matching early holds the whole file (up to ADR-104's cap),
// so large reads must not multiply by the number of scan slots.
const bigFile = 8 << 20

// scanSlots is how many of the n scan slots a file of size bytes takes: one,
// or all of them for a big file, which therefore waits for the others to
// finish and is read with nothing beside it.
func scanSlots(size int64, n int) int {
	if size >= bigFile {
		return n
	}
	return 1
}

// scanJob is one queued candidate and, once its goroutine is done, what reading
// it found. The answer is a function of the file alone; whether it is served
// is decided in order by flush, so reading in parallel changes nothing a caller
// sees. A job whose path was already queued has dup set and reads nothing: it
// takes its twin's result.
type scanJob struct {
	p, full, key string
	discovered   bool
	at           int // len(problems) when queued: where a Problem of this job goes
	dup          *scanJob
	err          error
	matched      bool
	sniff        bool // the file would be skipped as a binary, if discovered
}

// offer queues one candidate to be read and matched. A discovered binary that
// would have matched is skipped and counted; a named one is served, as a path
// the caller names always is (ADR-116). Nothing is decided here: flush applies
// the results in the order offer was called, so specs, problems and counts are
// those of a serial walk. size is the file's, from the stat the caller made.
func (w *walker) offer(p, full string, discovered bool, size int64) {
	if len(w.jobs) >= flushEvery {
		w.flush()
	}
	j := &scanJob{p: p, full: full, key: filepath.ToSlash(filepath.Clean(p)), discovered: discovered, at: len(w.problems)}
	w.jobs = append(w.jobs, j)
	if twin, ok := w.pending[j.key]; ok {
		j.dup = twin
		return
	}
	if w.pending == nil {
		w.pending = map[string]*scanJob{}
	}
	w.pending[j.key] = j
	var scratch []byte
	exclusive := size >= bigFile
	held := scanSlots(size, cap(w.sem))
	if exclusive {
		w.takeAll()
	} else {
		scratch = <-w.sem
	}
	w.wg.Add(1)
	go func() {
		defer func() {
			for range held {
				w.sem <- scratch
				scratch = nil
			}
			w.wg.Done()
		}()
		budget := int64(bigFile)
		if exclusive {
			budget = 0
		}
		b, err := scanRead(w.rd, j.full, budget, scratch)
		if errors.Is(err, errBudget) {
			// Larger than the stat said: give the slot back and read it alone.
			w.sem <- nil
			scratch = nil
			held = 0
			w.takeAll()
			held = cap(w.sem)
			budget = 0
			b, err = scanRead(w.rd, j.full, 0, nil)
		}
		if err != nil {
			j.err = err
			return
		}
		if budget != 0 {
			scratch = reuseBuffer(scratch, b)
		}
		// A required literal can rule out a file in one pass. Its presence
		// cannot prove a match: even a literal may cross a line boundary.
		if len(w.prefix) != 0 && !bytes.Contains(b, w.prefix) {
			return
		}
		j.sniff = !w.opt.NoIgnore && lines.Unsplittable(b) != ""
		for l := range lines.SplitSeq(b) {
			if w.opt.Pattern.Match(l) {
				j.matched = true
				break
			}
		}
	}()
}

// takeAll takes every scan slot, so what follows is read with nothing beside
// it. big serialises the takers: two taking a few slots each would wait on one
// another for ever, while a taker of one slot waits only for a read to end.
func (w *walker) takeAll() {
	w.big.Lock()
	defer w.big.Unlock()
	for range cap(w.sem) {
		<-w.sem // drop the small buffers before the exclusive read
	}
}

// ioFailure says whether err is the operating system failing to open or read a
// path (a permission, an I/O error), as against a refusal by the boundary's own
// rules (a path that escapes the root, a name Windows will not keep, a file over
// the cap), whose errors are not an errno: such a failure is UNREADABLE, as a
// named path is (#752).
func ioFailure(err error) bool {
	var pe *fs.PathError
	if !errors.As(err, &pe) {
		return false
	}
	var errno syscall.Errno
	return errors.As(pe.Err, &errno)
}

// flush waits for every queued read, then applies the results in queue order:
// a key already served is skipped as before, and a read's Problem is put back
// at the place in w.problems it was queued at. Only the problems from settled
// on are rebuilt (a job is queued with at >= settled), so a walk of many
// failures copies each once, not once per batch.
func (w *walker) flush() {
	w.wg.Wait()
	var problems []Problem
	done := w.settled
	for _, j := range w.jobs {
		if w.seen[j.key] {
			continue
		}
		if t := j.dup; t != nil {
			j.err, j.matched, j.sniff = t.err, t.matched, t.sniff
		}
		problems = append(problems, w.problems[done:j.at]...)
		done = j.at
		switch {
		case j.err != nil:
			problems = append(problems, Problem{Path: j.p, Reason: j.err.Error(), Unreadable: ioFailure(j.err)})
		case !j.matched:
		case j.discovered && j.sniff:
			w.skipBin[j.key] = true
		default:
			w.seen[j.key] = true
			w.specs = append(w.specs, Spec{
				Path:   j.key,
				Raw:    j.key,
				Ranges: []Range{{Re: w.opt.Pattern, Text: "/" + w.opt.Pattern.String() + "/"}},
			})
		}
	}
	problems = append(problems, w.problems[done:]...)
	w.problems = append(w.problems[:w.settled], problems...)
	w.settled = len(w.problems)
	w.jobs, w.pending = nil, nil
}

// ignored judges rel, root-relative and "/"-joined, by the rules of the
// checkout it is in: the deepest nested one above it, else the root's.
func (w *walker) ignored(rel string, isDir bool, from int) bool {
	ig, sub, best := w.ign, rel, ""
	for k := range w.nested {
		if strings.HasPrefix(rel, k+"/") && len(k) > len(best) {
			best = k
		}
	}
	if best != "" {
		ig, sub = w.nested[best], rel[len(best)+1:]
		from = max(0, from-(strings.Count(best, "/")+1))
	}
	return ig != nil && ig.Ignored(sub, isDir, from)
}

// DISPOSITION (#738 final pass): noteNested's Lstat of dir/.git, like the
// WalkDir enumeration (see walkDir), is by name, and a directory swapped for a
// link during the walk can make it look at an outside directory's .git for
// METADATA only (whether it holds one, and the ignore rules read from it, which
// go through readIgnoreFileIn). Main did exactly this (internal/read/walk.go:318
// and :351 call noteNested; :322 filepath.WalkDir), so it is not a regression.
// No content leaves the root through it.
//
// noteNested records dir (root-relative, "/"-joined; abs its path) as a
// nested checkout when it holds a .git, so its own rules apply beneath it.
func (w *walker) noteNested(dir, abs string) {
	if w.opt.NoIgnore || w.nested[dir] != nil {
		return
	}
	if _, err := os.Lstat(filepath.Join(abs, ".git")); err != nil {
		return
	}
	if ig := newIgnorer(abs); ig != nil {
		w.nested[dir] = ig
	}
}

// nestedBelowCheckout reports whether dir (root-relative, "/"-joined; abs its
// path), met by a walk, is a repository of its own below a checkout: the root
// is inside one, or dir lies inside a repository found below a root that is
// none (ADR-130). Such a directory is not entered. Under NoIgnore no checkout
// is known — no rules are read and noteNested records none — so nothing is.
func (w *walker) nestedBelowCheckout(dir, abs string) bool {
	if _, err := os.Lstat(filepath.Join(abs, ".git")); err != nil {
		return false
	}
	if w.ign != nil {
		return true
	}
	for k := range w.nested {
		if strings.HasPrefix(dir, k+"/") {
			return true
		}
	}
	return false
}

// hitJudge applies the walk's own rules to files another finder discovered
// (ADR-122): the ignore rules of the checkout each is in, nested ones
// included, and a .git directory the walk would not enter. It counts what it
// drops as the walk counts what it skips.
type hitJudge struct{ w *walker }

// newHitJudge returns a judge whose walker has no scan pool (sem is nil): it
// judges paths and must never offer one.
func newHitJudge(root, absRoot string) *hitJudge {
	w := &walker{root: root, absRoot: absRoot, seen: map[string]bool{}, nested: map[string]*ignorer{},
		skipFiles: map[string]bool{}, skipDirs: map[string]bool{}, skipBin: map[string]bool{}, skipNested: map[string]bool{}, skipNames: map[string]bool{}, skipDevices: map[string]bool{}, skipLinks: map[string]bool{}}
	w.ign = newIgnorer(absRoot)
	return &hitJudge{w: w}
}

// skip reports whether the walk would have skipped rel (root-relative,
// "/"-joined), found under a named directory of from components.
func (j *hitJudge) skip(rel string, from int) bool {
	if underGit(rel, from) {
		return true
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		abs := filepath.Join(j.w.absRoot, filepath.FromSlash(dir))
		// The walk's order (walkDir): an ignored directory first, then a
		// nested repository, so a directory that is both counts the same on
		// either finder (the in-process review of #348).
		if i > from && j.w.ignored(dir, true, from) {
			j.w.skipDirs[dir] = true
			return true
		}
		// ADR-130: a hit inside a nested repository the walk would not enter.
		if i > from && j.w.nestedBelowCheckout(dir, abs) {
			j.w.skipNested[dir] = true
			return true
		}
		j.w.noteNested(dir, abs)
	}
	if j.w.ignored(rel, false, from) {
		j.w.skipFiles[rel] = true
		return true
	}
	return false
}

// underGit reports whether rel (root-relative, "/"-joined) lies inside a .git
// directory below the from components a named start already entered — the
// directory every walk prunes, --no-ignore or not.
func underGit(rel string, from int) bool {
	parts := strings.Split(rel, "/")
	for i := from + 1; i < len(parts); i++ {
		if parts[i-1] == ".git" {
			return true
		}
	}
	return false
}

// binary counts rel as a binary file the walk would not serve.
func (j *hitJudge) binary(rel string) { j.w.skipBin[rel] = true }

// served notes rel as served, so it is not counted as skipped.
func (j *hitJudge) served(rel string) { j.w.seen[rel] = true }

// counts is what was dropped and not served after all.
func (j *hitJudge) counts() WalkSkipped { return j.w.skipCounts() }

// skipCounts is what the walk skipped and did not serve after all: a file
// another path served is not counted, nor a directory a named path entered.
func (w *walker) skipCounts() WalkSkipped {
	var sk WalkSkipped
	for p := range w.skipFiles {
		if !w.seen[p] {
			sk.Ignored++
		}
	}
	for p := range w.skipBin {
		if !w.seen[p] {
			sk.Binary++
		}
	}
	// A directory counts when nothing entered it after all: no named start at
	// or below it, and no served path below it. One set of every start and
	// every served path's directories keeps this linear in what was served.
	entered := map[string]bool{}
	for _, s := range w.starts {
		entered[s] = true
	}
	for p := range w.seen {
		for d := path.Dir(p); d != "." && d != "/" && !entered[d]; d = path.Dir(d) {
			entered[d] = true
		}
	}
	// Indexed by folded spelling, so a skipped directory is compared by
	// identity only with the entered ones spelled alike but for case: a scan
	// of every entered directory per skipped one was quadratic in the tree
	// (the Codex re-review of #348).
	folded := map[string][]string{}
	for k := range entered {
		f := foldKey(k)
		folded[f] = append(folded[f], k)
	}
	for d := range w.skipDirs {
		if !w.reached(d, entered, folded) {
			sk.IgnoredDirs++
		}
	}
	for d := range w.skipNested {
		if !w.reached(d, entered, folded) {
			sk.Nested++
		}
	}
	for p := range w.skipNames {
		if !w.seen[p] {
			sk.Unkeepable++
		}
	}
	for p := range w.skipDevices {
		if !w.seen[p] {
			sk.DeviceNames++
			sk.Unkeepable++ // a device name is one of the names Windows will not keep, as it was before #752
		}
	}
	sk.LinkedDirs = len(w.skipLinks)
	return sk
}

// startBelow says whether a named start lies below dir.
func startBelow(starts []string, dir string) bool {
	for _, s := range starts {
		if strings.HasPrefix(s, dir+"/") {
			return true
		}
	}
	return false
}

// reached says whether a named start or a served path entered dir after all:
// dir itself, or a directory below it. A name is compared as spelled first and
// then by identity, since on a filesystem that folds case a start spelled
// NESTED enters nested — compared as strings, the count kept a directory a
// named start had walked (the Codex review of #348).
func (w *walker) reached(dir string, entered map[string]bool, folded map[string][]string) bool {
	if entered[dir] || startBelow(w.starts, dir) {
		return true
	}
	for _, k := range folded[foldKey(dir)] {
		if w.sameDir(k, dir) {
			return true
		}
	}
	for _, s := range w.starts {
		if len(s) > len(dir) && s[len(dir)] == '/' && w.sameDir(s[:len(dir)], dir) {
			return true
		}
	}
	return false
}

// foldKey maps each rune of s to the smallest member of its simple case-fold
// orbit, so two names strings.EqualFold calls equal share a key: lowercasing
// does not (σ and ς fold together and lowercase apart; the Codex re-review of
// #348).
func foldKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		low := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			low = min(low, f)
		}
		b.WriteRune(low)
	}
	return b.String()
}

// sameDir reports whether a and b, root-relative and "/"-joined, name one
// directory: spelled alike, or alike but for case and the same directory on
// disk. The case test only spares a stat for names that cannot match.
func (w *walker) sameDir(a, b string) bool {
	if a == b {
		return true
	}
	if !strings.EqualFold(a, b) {
		return false
	}
	ai, err := os.Stat(filepath.Join(w.absRoot, filepath.FromSlash(a)))
	if err != nil {
		return false
	}
	bi, err := os.Stat(filepath.Join(w.absRoot, filepath.FromSlash(b)))
	return err == nil && os.SameFile(ai, bi)
}

// excluded matches a glob against the cleaned root-relative path AND the
// basename, with the one matcher every finder shares (pathExcluded). A glob that can
// never match is refused before a walk starts (CheckExclude), not here.
func (w *walker) excluded(rel string) bool {
	return pathExcluded(rel, w.opt.Exclude)
}

// CheckExclude refuses an --exclude glob that can never match: one path.Match
// rejects as malformed, and one spelled so no root-relative path or base name
// (ADR-007) can match it — rooted (a leading /, or on Windows a drive, which is
// what MSYS makes of /vendor), `./`-prefixed, or ending in /, since the walk
// compares cleaned paths. The CLI and MCP both call it; over MCP
// `exclude: ["["]` was ignored while the CLI refused `--exclude '['` (ADR-078).
func CheckExclude(globs []string) error {
	const why = "a glob matches root-relative paths and base names, so one "
	for _, g := range globs {
		if _, err := path.Match(g, "x"); err != nil {
			return fmt.Errorf("%q: %w", g, err)
		}
		switch {
		case rooted.IsRooted(g):
			return fmt.Errorf("%q: %sthat is rooted never matches; name it relative to --root", g, why)
		case strings.HasPrefix(g, "./"):
			return fmt.Errorf("%q: %sthat starts with ./ never matches; drop the ./", g, why)
		case strings.HasSuffix(g, "/"):
			return fmt.Errorf("%q: %sthat ends in / never matches; drop the trailing / to exclude the directory", g, why)
		}
	}
	return nil
}

func (w *walker) rel(full string) string {
	r, err := filepath.Rel(w.absRoot, full)
	if err != nil {
		return full
	}
	return filepath.ToSlash(r)
}
