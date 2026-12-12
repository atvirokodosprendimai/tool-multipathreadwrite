#!/usr/bin/env bash
# Measure what mrw actually saves, on this repository, right now.
#
# The README quotes this script's output. Re-run it rather than trusting the
# number: a measurement nobody can reproduce is a claim.
#
#   ./scripts/measure.sh
#
# METHOD, and its biases stated up front.
#
# The task shape is "touch N sites across M files", which is where the two
# harness primitives cost the most: Edit applies one replacement per call and
# needs the file read first, so N sites in M files is M Reads plus N Edits.
#
# "bytes in" is what lands in the agent's context.
#   * Edit/Write path: the RAW size of each whole file. This UNDERSTATES it —
#     the real Read tool prefixes every line with a number, so the true figure
#     is larger. Understating the side being argued against is deliberate.
#   * mrw path: the ACTUAL bytes mrw prints, headers and line numbers included.
#     Nothing is excluded to flatter it.
#
# What is NOT measured, and must not be claimed: output tokens. The agent emits
# an edit plan for mrw, and old_string/new_string pairs for Edit. Those are the
# same order of magnitude, so this is an INPUT-side and round-trip result, not
# a total-cost one.
#
# SEVEN shapes are measured, and the ones where mrw LOSES are in on purpose:
# a benchmark that shows only the favourable shape is marketing. Shapes A, B and
# D each carry a losing byte comparison against a windowed read, C loses against
# both baselines, E shows what the loss actually is once the payload is not
# a single line, F charges the search for BYTES (A–D's windowed +1 call
# carries none), and G's receipt is longer than the verify output it replaces.
set -euo pipefail

cd "$(dirname "$0")/.."
# Build a FRESH binary unless the caller named one. Reusing ./bin/mrw meant the
# stamp printed below could name a commit while the NUMBERS came from whatever
# binary happened to be lying there: a ./bin/mrw a day old measured as though it
# were HEAD, and nothing said so. contract.sh builds its own for the same reason
# — a shared mutable artifact is the bug, not the sharing.
# ⚠ ONE DISPOSABLE AREA, ONE TRAP. Everything this script creates lives under
# $SCRATCH — the binary it builds, shape E's fixture, and mrw's own per-root
# STATE. That last one is why XDG_STATE_HOME is pinned: mrw keeps a directory
# per root it has ever seen, outside the tree by ADR-004, and shape E hands it a
# fresh root on every run. Unpinned, each run left an orphan behind for ever.
# Measured 2026-09-07 on this machine: 22,613 such directories, 240 MB, all from
# one day of running the scripts. Found by the Codex review of #136.
SCRATCH=$(mktemp -d)
cleanup() { rm -rf "$SCRATCH"; }
# ⚠ A CAUGHT SIGNAL DOES NOT STOP BASH. `trap cleanup EXIT INT TERM` runs the
# handler and then RESUMES the script — with its binary, its fixture and its
# state directory already deleted. With an externally supplied $MRW it can even
# run to completion and exit 0, publishing a measurement that was interrupted.
# So the signal handlers EXIT, and the EXIT trap is the single owner of the
# removal. Codex, third review of #136.
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export XDG_STATE_HOME="$SCRATCH/state"
# ADR-218: pinned so every run measures under one read environment, whatever the caller has set.
export MRW_SHOWN=on MRW_MAX_COLS=0
mkdir -p "$XDG_STATE_HOME"
if [ -n "${MRW:-}" ]; then
  MRW=$(cd "$(dirname "$MRW")" && pwd)/$(basename "$MRW")
  MRW_EXTERNAL=1
else
  MRW="$SCRATCH/mrw"
  go build -o "$MRW" ./cmd/mrw
fi

rule() { printf '%s\n' "------------------------------------------------------------"; }

# round1 divides and rounds to one decimal.
#
# ⚠ ROUND, NEVER TRUNCATE, and the distinction is not cosmetic. This was
# `bc scale=1`, which truncates: 1.29 printed as 1.2 and 1.53 as 1.5. On a LOSS
# ratio that understates mrw's OWN weakness, which is the one direction this
# repository may not err in — and it is how the numbers on a page came to
# disagree with the same numbers recomputed by hand, with the script looking
# like the authority. Found 2026-09-07 by a reader who recomputed a published
# ratio and got 1.29 where the script said 1.2. awk's printf rounds.
#
# It also removes `bc`, which was this script's only user of it and is absent
# from Alpine and most slim images. awk is already what contract.sh uses.
# ⚠ AND LC_ALL=C, WHICH IS NOT A TIDINESS FLAG. awk's printf honours the
# locale's decimal separator, so a correctly ROUNDING awk prints "1,3" under
# lt_LT, de_DE or fr_FR. That broke the self-check below into a false failure
# blaming truncation that was not happening — the gate added to catch a silent
# defect became a loud wrong one, on the maintainer's own locale. It also
# matters for the output itself: these figures are quoted verbatim in README.md
# and copied onto a web page, so the separator must not depend on who ran the
# script. Found by the Codex review of #136.
round1() { LC_ALL=C awk -v a="$1" -v b="$2" 'BEGIN { printf "%.1f", a / b }'; }

# fewer() renders a CALL comparison. Equal counts are "the same", not
# "1.0x fewer" — a ratio of one is not a reduction, and shape C prints exactly
# that for its whole-file row. Codex, #136.
fewer() {
  if [ "$1" = "$2" ]; then echo "the same"
  else echo "$(round1 "$1" "$2")x fewer"; fi
}


# ratio and ratio2 report a comparison, and report a LOSS as a loss: "0.8x less
# input" is a sentence that hides which way it went.
#
# ⚠ THEY LIVE AT FILE SCOPE, not inside measure(). `ratio` used to be defined in
# measure()'s body, which in bash leaks it globally once measure has run — so
# shape E called it successfully only because shape A ran first. A function that
# works because of the order its callers happen to appear in is a defect waiting
# for someone to reorder the file.
ratio() {
  if [ "$2" -le "$1" ]; then echo "$(round1 "$1" "$2")x LESS"
  else echo "$(round1 "$2" "$1")x MORE"; fi
}

# Two decimals, for the one place a THIRD digit is the finding: shape E exists to
# show that the overhead does not move across two orders of magnitude, and
# "1.1x, 1.1x, 1.1x" cannot distinguish flat from slowly drifting.
round2() { LC_ALL=C awk -v a="$1" -v b="$2" 'BEGIN { printf "%.2f", a / b }'; }
ratio2() {
  if [ "$2" -le "$1" ]; then echo "$(round2 "$1" "$2")x LESS"
  else echo "$(round2 "$2" "$1")x MORE"; fi
}
# A SELF-CHECK, because the defect it replaces was invisible: a truncated ratio
# is a plausible number, and nobody recomputes a plausible number. 1.29 must
# print as 1.3. Put back `bc scale=1` and this exits 2 before a single figure
# is published, which is the only way a silent arithmetic regression announces
# itself in a script whose whole output is numbers.
[ "$(round1 1290 1000)" = "1.3" ] || {
  echo "measure.sh: round1 did not print 1.3 for 1290/1000 — it printed '$(round1 1290 1000)'." >&2
  echo "  a '1.2' means it is TRUNCATING and every ratio below would understate;" >&2
  echo "  a '1,3' means the decimal separator is not pinned and LC_ALL=C was lost." >&2
  exit 2
}

# measure <label> <sites-as-mrw-specs...>
# Files are derived from the specs, so both paths always cover the same set.
measure() {
  local label=$1; shift
  local specs=("$@")
  local files=() f whole=0

  for s in "${specs[@]}"; do
    f=${s%%:*}
    # ${files[*]-} , not ${files[*]} : under `set -u` bash 3.2 — still the
    # default /bin/bash on macOS — treats an EMPTY array's expansion as unbound
    # and aborts. files IS empty on the first spec, every time, so this script
    # could not run at all on the platform it is developed on. bash 4.4+ allows
    # the bare form, which is why CI never saw it.
    case " ${files[*]-} " in *" $f "*) ;; *) files+=("$f") ;; esac
  done
  for f in "${files[@]}"; do
    whole=$(( whole + $(wc -c < "$f") ))
  done

  local ranged
  "$MRW" read "${specs[@]}" > "$SCRATCH/ranged"
  ranged=$(wc -c < "$SCRATCH/ranged" | tr -d ' ')

  # ONE SPAN PER SITE, or the arithmetic below is about something else. A start
  # pattern serves every line it matches, so a spec written for one function
  # quietly became two when a second one took the same prefix (`^func Record`
  # also matched RecordWithin; `^const \(` matched both blocks in main.go), and
  # the script went on counting 2 sites for 3 spans. Found by the Codex review
  # of #657. A spec that drifts now stops the run instead of bending a ratio.
  local spans
  spans=$(awk '/^@@ / { n++ } END { print n+0 }' "$SCRATCH/ranged")
  [ "$spans" = "${#specs[@]}" ] || {
    echo "measure.sh: $label: ${#specs[@]} spec(s) served $spans span(s); a start pattern matches more than one line, or none." >&2
    exit 2
  }

  # The SECOND baseline, and the one that decides whether the byte claim means
  # anything: Read takes offset/limit, so an agent that already knows the line
  # ranges reads only those lines. That is not hypothetical, it is the
  # documented interface. Sum the raw bytes of exactly the spans mrw served —
  # parsed from mrw's own `==>` and `@@` lines so the two sides cover the same
  # content by construction rather than by assertion.
  local windowed=0 cur="" ln a b
  while IFS= read -r ln; do
    case $ln in
      # The header is `==> <path>  <N>L  <B>B  sha <hex>`; the path may hold
      # spaces, so it is taken off the anchored suffix, never cut at the first
      # space (which made `x y.txt` read as `x`; Codex on #214).
      '==> '*) cur=${ln#'==> '}
               if [[ $cur =~ ^(.*)\ \ [0-9]+L\ \ [0-9]+B\ \ sha\ [0-9a-f]+$ ]]; then cur=${BASH_REMATCH[1]}; else cur=""; fi ;;
      '@@ '*)  a=${ln#'@@ '}; b=${a#*-}; a=${a%%-*}
               [ -n "$cur" ] && windowed=$(( windowed + $(sed -n "${a},${b}p" "$cur" | wc -c) )) ;;
    esac
  done < "$SCRATCH/ranged"

  local nsites=${#specs[@]} nfiles=${#files[@]}
  # Two Read strategies, two call counts. Reading files WHOLE needs no search —
  # the file reveals the site. Reading WINDOWS presupposes knowing where the
  # window is, which costs a search first. mrw needs neither: the specs here are
  # regexes, so the finding happens inside the read.
  local wholecalls=$(( nfiles + nsites ))       # M Reads + one Edit per site
  local windowcalls=$(( 1 + nfiles + nsites ))  # + the search that windowing needs
  local mrwcalls=2                              # one read, one write

  rule
  printf '%s\n' "$label"
  printf '  %d site(s) across %d file(s)\n\n' "$nsites" "$nfiles"
  printf '  %-38s %10s %10s   %s\n' ""                          "baseline" "mrw" ""
  printf '  %-38s %10s %10s   %s\n' "bytes, vs reading files WHOLE" \
    "$whole" "$ranged" "$(ratio "$whole" "$ranged") input"
  printf '  %-38s %10s %10s   %s\n' "bytes, vs a WINDOWED read" \
    "$windowed" "$ranged" "$(ratio "$windowed" "$ranged") input"
  printf '  %-38s %10s %10s   %s\n' "calls, whole-file (reads+edits)" \
    "$wholecalls" "$mrwcalls" "$(fewer "$wholecalls" "$mrwcalls")"
  printf '  %-38s %10s %10s   %s\n' "calls, windowed (search+reads+edits)" \
    "$windowcalls" "$mrwcalls" "$(fewer "$windowcalls" "$mrwcalls")"
  # CALLS ARE NOT REQUESTS. A host may send several tool calls in one request,
  # and each request re-reads the session's whole context. The rows above are
  # the end where every call is its own request. These two are the other end,
  # the fewest requests the baseline can need: every Read in one request and
  # every Edit in the next, which ties mrw's 2. A windowed read needs one more
  # request first, for the search that finds the window, unless every spec is a
  # whole file (shape C), where there is nothing to search for. A real host sits
  # between the two ends; the script does not guess where (docs/measure.md has
  # one dated reading).
  local wholereq=2 windowreq=2 mrwreq=2
  for s in "${specs[@]}"; do
    case $s in *:*) windowreq=3 ;; esac
  done
  printf '  %-38s %10s %10s   %s\n' "requests if batched, whole-file" \
    "$wholereq" "$mrwreq" "$(fewer "$wholereq" "$mrwreq")"
  printf '  %-38s %10s %10s   %s\n' "requests if batched, windowed" \
    "$windowreq" "$mrwreq" "$(fewer "$windowreq" "$mrwreq")"
}

# measure_find: shape F. A–D count a windowed search as +1 CALL and 0 bytes.
# Here the search is real: rg (or grep -nH) output PLUS the matching lines,
# against `mrw read --grep` on the same git-tracked Go files. Same pattern as D
# (`^package `), so the call arithmetic should match D's windowed row; the
# finding is whether charging the search for bytes flips the byte comparison.
# Do not quote a byte win against the windowed-only row — that row is still
# the documented Read interface.
#
# ast-grep is a second arm when the binary is on PATH. Missing is skipped, not
# a failed measurement. A hang is killed at 2s (ADR-058); this arm does not
# wait it out.
check_sites() {
  LC_ALL=C awk -v pattern="$2" '
    /^==> / { path = substr($0, 5); sub(/  [0-9]+L  [0-9]+B  sha [0-9a-f]+$/, "", path) }
    /^ *[0-9]+[|] / {
      line = $0 + 0
      sub(/^ *[0-9]+[|] /, "")
      if ($0 ~ pattern) print path ":" line ":" $0
    }' "$1" | LC_ALL=C sort > "$SCRATCH/actual"
  if ! cmp -s "$SCRATCH/expected" "$SCRATCH/actual"; then
    echo "measure.sh: search and mrw returned different matching sites" >&2
    exit 2
  fi
}

measure_find() {
  local pattern=$1
  local search_cmd search_bytes status=0
  if command -v rg >/dev/null 2>&1; then
    search_cmd="rg"
    rg --no-config -nH --color never --no-heading -- "$pattern" "${GOFILES[@]}" > "$SCRATCH/search" || status=$?
  else
    search_cmd="grep"
    grep -nH -- "$pattern" "${GOFILES[@]}" > "$SCRATCH/search" || status=$?
  fi
  if [ "$status" -gt 1 ]; then
    echo "measure.sh: $search_cmd failed (exit $status), no comparison" >&2
    exit "$status"
  fi
  search_bytes=$(wc -c < "$SCRATCH/search" | tr -d ' ')
  local read_status=0
  "$MRW" read --grep "$pattern" -- "${GOFILES[@]}" > "$SCRATCH/found" 2> "$SCRATCH/errors" || read_status=$?
  cat "$SCRATCH/errors" >&2
  if [ "$status" -eq 1 ] && [ "$search_bytes" -eq 0 ] && [ "$read_status" -eq 1 ] &&
      grep -q '^mrw: no match:' "$SCRATCH/errors"; then
    echo "F skipped: neither arm found any site" >&2
    return
  fi
  if [ "$status" -ne 0 ] || [ "$read_status" -ne 0 ] || [ "$search_bytes" -eq 0 ]; then
    echo "measure.sh: no comparable search results ($search_cmd $status, mrw $read_status)" >&2
    exit 2
  fi

  # Compare file, line number and content. Ignore the extra line mrw serves
  # after a hit. Equal counts alone would miss a different set of sites.
  LC_ALL=C sort "$SCRATCH/search" > "$SCRATCH/expected"
  check_sites "$SCRATCH/found" "$pattern"

  local windowed=0 nsites=0 files=() ln file rest line
  while IFS= read -r ln; do
    [ -z "$ln" ] && continue
    file=${ln%%:*}
    rest=${ln#*:}
    line=${rest%%:*}
    nsites=$((nsites + 1))
    case " ${files[*]-} " in *" $file "*) ;; *) files+=("$file") ;; esac
    windowed=$(( windowed + $(sed -n "${line}p" "$file" | wc -c) ))
  done < "$SCRATCH/search"

  local whole=0 f
  if [ ${#files[@]} -gt 0 ]; then
    for f in "${files[@]}"; do
      whole=$(( whole + $(wc -c < "$f") ))
    done
  fi

  local ranged
  ranged=$(wc -c < "$SCRATCH/found" | tr -d ' ')

  local nfiles=${#files[@]}
  local wholecalls=$(( nfiles + nsites ))
  local windowcalls=$(( 1 + nfiles + nsites ))
  local mrwcalls=2
  local search_plus=$(( search_bytes + windowed ))

  rule
  printf '%s\n' "F. --grep on every Go file — the search is charged"
  printf '  %d site(s) across %d file(s); search tool: %s\n\n' "$nsites" "$nfiles" "$search_cmd"
  printf '  %-38s %10s %10s   %s\n' ""                          "baseline" "mrw" ""
  printf '  %-38s %10s %10s   %s\n' "bytes, vs reading files WHOLE" \
    "$whole" "$ranged" "$(ratio "$whole" "$ranged") input"
  printf '  %-38s %10s %10s   %s\n' "bytes, vs a WINDOWED read" \
    "$windowed" "$ranged" "$(ratio "$windowed" "$ranged") input"
  printf '  %-38s %10s %10s   %s\n' "bytes, vs ${search_cmd}+windowed" \
    "$search_plus" "$ranged" "$(ratio "$search_plus" "$ranged") input"
  printf '  %-38s %10s %10s   %s\n' "calls, whole-file (reads+edits)" \
    "$wholecalls" "$mrwcalls" "$(fewer "$wholecalls" "$mrwcalls")"
  printf '  %-38s %10s %10s   %s\n' "calls, windowed (search+reads+edits)" \
    "$windowcalls" "$mrwcalls" "$(fewer "$windowcalls" "$mrwcalls")"

  if command -v ast-grep >/dev/null 2>&1; then
    local ast_ranged
    "$MRW" read --ast-grep "package \$P" -- "${GOFILES[@]}" > "$SCRATCH/ast"
    check_sites "$SCRATCH/ast" "$pattern"
    ast_ranged=$(wc -c < "$SCRATCH/ast" | tr -d ' ')
    printf '  %-38s %10s %10s   %s\n' "bytes, --ast-grep package \$P" \
      "$search_plus" "$ast_ranged" "$(ratio "$search_plus" "$ast_ranged") input"
  else
    printf '  ast-grep arm skipped: binary not on PATH\n'
  fi
}

# ⚠ PORCELAIN, NOT `git diff --quiet`. That misses STAGED and UNTRACKED changes,
# so a tree with an untracked .go file — which `go build` sees and shape D's
# `git ls-files` does not — was stamped with a bare commit and could not be
# reproduced from it. Codex, second review of #136.
# ⚠ AND THE STAMP SAYS WHOSE BINARY IT IS. $MRW may name a binary built from
# another tree — a release, a colleague's build — and then the commit below
# describes the FIXTURES and the file list, not the code that produced the
# bytes. Codex, third review of #136.
echo "mrw measurement — $(git rev-parse --short HEAD)$([ -n "$(git status --porcelain)" ] && echo ' (DIRTY TREE — these numbers are not reproducible from that commit)')$([ -n "${MRW_EXTERNAL:-}" ] && echo " (binary supplied via \$MRW: $MRW — NOT built from this tree)")"

# Shape A: scattered sites in large files. The case mrw is built for.
measure "A. Scattered sites, large files" \
  'cmd/mrw/main.go:/^	exitNotApplied  = 1/,/^\)/' \
  'internal/apply/apply.go:/READ BEFORE MODIFY/,/^	}$/' \
  'internal/read/read.go:/^func merge/,/^}/' \
  'internal/check/check.go:/^func scope\(/,/^}/'

# Shape B: the same shape as A with half the sites — which is what isolates the
# two axes, since the round-trip saving halves with N while the byte saving does
# not. It was chosen in 2026-08-31 as "most of each small file wanted"; seen.go
# and iter.go outgrew that description as features landed, and the label follows
# what the script now measures rather than what it was picked for.
measure "B. Two sites, mid-sized files" \
  'internal/seen/seen.go:/^func Record\(/,/^}/' \
  'internal/iter/iter.go:/^func Load/,/^}/'

# Shape C: the case where mrw LOSES, and it belongs in the same output as the
# case where it wins. One site, one file, the whole file needed: the round trips
# are identical, and mrw prints MORE bytes than the file holds because it adds a
# header and a line number per line. Use Read + Edit here. The tool is for
# scattered sites, not for every edit.
measure "C. One site, whole small file needed (mrw loses)" \
  'internal/seen/seen.go'

# Shape D: the shape the tool is actually FOR, at the scale it is actually met.
# One site in every Go file in the repository — the codebase-wide rename, the
# added build tag, the changed import. The file list comes from git rather than
# being written out here, so this row grows with the repository instead of
# quietly measuring a subset somebody typed once.
#
# READ THIS ROW FOR THE CALLS, NOT THE BYTES. mrw loses the byte comparison
# against a windowed read here, badly and by construction: each site is one
# line, and mrw adds a header per file and a number per line, so it is paying
# overhead on the smallest possible payload. The calls column is the whole
# point — M reads plus N edits, versus 2, for any N.
# A process substitution would hide a failed git behind a successful read.
git ls-files -z '*.go' > "$SCRATCH/go-files"
GOFILES=()
while IFS= read -r -d '' f; do GOFILES+=("$f"); done < "$SCRATCH/go-files"
if [ ${#GOFILES[@]} -eq 0 ]; then
  echo "measure.sh: no git-tracked Go files to measure" >&2
  exit 2
fi
DSPECS=()
for f in "${GOFILES[@]}"; do DSPECS+=("$f:/^package /"); done
measure "D. One site in every Go file — the shape mrw is for" "${DSPECS[@]}"

measure_find '^package '

# Shape E: ONE file, three spans. The other shapes vary the task; this one
# holds the task still and varies how much of a file it needs, which is the only
# way to see what the overhead actually IS.
#
# It answers two questions the ratio columns cannot. First, mrw's cost against a
# windowed read is the line-number gutter, which is what makes a served line
# addressable by a later write: about 13% of these 53-byte lines, a little more
# once the numbers reach five digits (15% on the 20,000-line span), and it does
# not otherwise grow with the span.
# Second, the SAVING is not a property of file size at all: it is the part of the
# file you were never going to look at, so it collapses as the span approaches
# the whole file.
#
# ⚠ THIS EXISTS BECAUSE README.md QUOTED THESE NUMBERS WITH NO WAY TO REPRODUCE
# THEM, in the section whose own opening line is "a number nobody can reproduce
# is a claim, not a measurement". Measuring it by hand and pasting the result was
# the same defect one level up. Found by the Codex review of #136.
#
# The fixture is synthetic and uniform on purpose — 20,000 lines of IDENTICAL
# LENGTH (52 characters plus the newline, so 53 bytes each, 1,060,000 total) but
# DISTINCT content (`item%05d`, all 20,000 different). BOTH are load-bearing:
# uniform length isolates the gutter from variation in line length, and distinct
# content keeps this reading like real source. Do not "simplify" it to genuinely
# identical lines — that destroys the second property and makes a controlled
# fixture a degenerate one.
# ⚠ This comment said "20,000 identical 53-byte lines" until 2026-09-08, which is
# not what the awk below generates and is the kind of wrong that propagates: the
# phrase was repeated verbatim into a peer project's copy and into README.md by
# two readers who trusted it rather than reading the generator one line down.
# awk generates it rather than python3, which this script does not otherwise need.
spans() {
  local dir big whole n w m
  dir=$(mktemp -d "$SCRATCH/span-XXXXXX")
  big="$dir/big.go"
  awk 'BEGIN { for (i = 1; i <= 20000; i++) printf "\tif err := doSomething(ctx, item%05d); err != nil {\n", i }' > "$big"
  whole=$(wc -c < "$big" | tr -d ' ')

  rule
  printf '%s\n' "E. One 1.06 MB file, three spans — the overhead, and where the saving comes from"
  printf '  1 file, %d lines, %d bytes\n\n' 20000 "$whole"
  printf '  %-16s %12s %12s %12s   %s\n' "span" "whole file" "windowed" "mrw" ""
  for n in 100 2000 20000; do
    w=$(sed -n "1,${n}p" "$big" | wc -c | tr -d ' ')
    m=$("$MRW" -C "$dir" read "big.go:1-$n" | wc -c | tr -d ' ')
    printf '  %-16s %12s %12s %12s   %s vs whole, %s vs windowed\n' \
      "$n lines" "$whole" "$w" "$m" "$(ratio2 "$whole" "$m")" "$(ratio2 "$w" "$m")"
  done
  rm -rf "$dir"   # and the EXIT trap covers an abnormal exit before this line
}
spans

# Shape G (ADR-092): edit, then VERIFY — the check and two steps, in one call.
# A–F stop at the edit. The agent's next turns are the verification: the
# project's check, then whatever it chains after it (vet, a build, a grep). Here
# that is `--then`: the write, its check and the steps are one call, with a
# verdict per step.
#
# THREE baselines, and the second is the one that keeps the call claim honest:
#   * separate calls — M reads, N edits, the check, then one call per step;
#   * one `&&` chain  — the same edits, then ONE shell call for the whole
#     verification. It ties mrw on verify calls. What it gives up is the
#     verdict per step: the chain reports one exit status and names no step,
#     and a step after a failure is indistinguishable from one that passed.
#   * mrw — one read, one `write --then`.
# BYTES are the verification output only, and they favour the baselines: the
# commands print almost nothing on success, while mrw's receipt names every
# hunk, the check and each step. The Edit tool's own replies are not counted
# either. That loss is printed, not hidden.
#
# The fixture is a tiny Go module in $SCRATCH, so `go vet` is real but cheap,
# and nothing here touches this repository's tree.
verify() {
  local dir i plan="" specs=()
  dir=$(mktemp -d "$SCRATCH/verify-XXXXXX")
  printf 'module demo\n\ngo 1.21\n' > "$dir/go.mod"
  for i in 1 2 3 4; do
    printf 'package demo\n\n// F%d is one site.\nfunc F%d() int { return %d }\n' "$i" "$i" "$i" > "$dir/f$i.go"
    specs+=("f$i.go:/^func F$i/")
    plan+="@@ f$i.go /^func F$i/ replace\nfunc F$i() int { return $((i * 10)) }\n"
  done
  # Not `gofmt -l . | awk …`: sh has no pipefail, so a gofmt that failed and
  # printed nothing would pass. The file stays in the fixture, not the tree.
  local check='gofmt -l . > gofmt.out && test ! -s gofmt.out'
  local s1='go vet ./...' s2='grep -c ^func *.go'
  printf '{"check":"%s","steps":{"vet":"%s","funcs":"%s"}}\n' "$check" "$s1" "$s2" > "$dir/.quality-harness.json"

  "$MRW" -C "$dir" read "${specs[@]}" >"$SCRATCH/served.out"
  local receipt
  # The check runner writes its logs to the OS temp directory and prunes old
  # mrw-check-*.log files there, which would reach outside $SCRATCH: give it one
  # of its own. TMP and TEMP are what Go reads on Windows.
  local tmp; tmp=$(mktemp -d "$SCRATCH/tmp-XXXXXX")
  receipt=$(printf '%b' "$plan" | TMPDIR="$tmp" TMP="$tmp" TEMP="$tmp" "$MRW" -C "$dir" write --check --then vet --then funcs -) || {
    echo "G: mrw write --then did not exit 0 — a failed run is not a measurement" >&2; exit 2; }
  local mrwbytes named
  mrwbytes=$(printf '%s\n' "$receipt" | wc -c | tr -d ' ')
  # A verdict line, not every line that names the check: `check (declared): …`
  # says which command ran, `check PASS (…)` is the verdict.
  named=$(( $(printf '%s\n' "$receipt" | grep -cE '^check [A-Z]') + $(printf '%s\n' "$receipt" | grep -cE '^then [0-9]+/') ))

  # The baselines run on the tree mrw just left, so they verify the same edit.
  local sep=0 c chain
  for c in "$check" "$s1" "$s2"; do
    sep=$(( sep + $( (cd "$dir" && sh -c "$c") 2>&1 | wc -c) ))
  done
  chain=$( (cd "$dir" && sh -c "$check && $s1 && $s2") 2>&1 | wc -c | tr -d ' ')

  local nsites=${#specs[@]} nfiles=${#specs[@]} nverify=3
  local sepcalls=$(( nfiles + nsites + nverify ))
  local chaincalls=$(( nfiles + nsites + 1 ))
  local mrwcalls=2

  rule
  printf '%s\n' "G. Edit, then verify — the check and two steps (--then)"
  printf '  %d site(s) across %d file(s); then the check, go vet, and a grep\n\n' "$nsites" "$nfiles"
  printf '  %-38s %10s %10s   %s\n' ""                          "baseline" "mrw" ""
  printf '  %-38s %10s %10s   %s\n' "calls, separate (reads+edits+3 verify)" \
    "$sepcalls" "$mrwcalls" "$(fewer "$sepcalls" "$mrwcalls")"
  printf '  %-38s %10s %10s   %s\n' "calls, one && chain to verify" \
    "$chaincalls" "$mrwcalls" "$(fewer "$chaincalls" "$mrwcalls")"
  # The same floor as in A–D: all reads, then all edits, then the chain.
  printf '  %-38s %10s %10s   %s\n' "requests if batched (+ the chain)" \
    "3" "$mrwcalls" "$(fewer 3 "$mrwcalls")"
  printf '  %-38s %10s %10s   %s\n' "bytes of verify output, separate" \
    "$sep" "$mrwbytes" "$(ratio "$sep" "$mrwbytes") output"
  printf '  %-38s %10s %10s   %s\n' "bytes of verify output, && chain" \
    "$chain" "$mrwbytes" "$(ratio "$chain" "$mrwbytes") output"
  printf '  %-38s %10s %10s   %s\n' "verdicts named, separate / chain" \
    "$nverify / 1" "$named" "the chain names none of its steps"
  rm -rf "$dir" "$tmp"
}
verify

rule
echo "Round trips are the floor: mrw is 2 calls for any N. The calls rows count one"
echo "request per call. A host that batches every Read and every Edit needs 2 too, a"
echo "tie; 3 when a search or a verification step has to come first or last, which the"
echo "'requests if batched' rows show. Bytes depend on how much of each file the task"
echo "needs — measure YOUR shape before quoting a number."
