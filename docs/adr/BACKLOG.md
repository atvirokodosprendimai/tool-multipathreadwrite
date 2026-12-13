# Backlog — what is not yet an ADR

Deferred work and open questions, each naming the record that punted it. An
entry here is a receipt: a deferral whose pointer names this file but never
wrote anything into it passes every check and exists nowhere, so the entry is
written in the same commit as the deferral.

`adr-debt docs/adr` sweeps the deferrals in the records and expects to find them
here.

On 2026-10-21 the closed, done and obsolete entries, and the dormant leads (open, but with no
trigger and no report), moved verbatim to [BACKLOG-archive.md](BACKLOG-archive.md); a dormant lead
reopens on the trigger it names, by moving back here. What stays is what is live, and every
pre-registration.

Archived: [BACKLOG-archive.md](BACKLOG-archive.md)

## From ADR-009 (mrw counts what happens to the plans it is given)

- **A blind-agent bench: a fresh agent given only `mrw instructions` and a tree it has never seen.**
  PRE-REGISTERED 2026-09-24, before the harness exists (`.claude/rules/adr.md`). Criterion: on the
  nine read/plan tasks of the 2026-09-24 ADR-063 chaos pass, a fresh agent answers at least 8 of 9
  correctly, using at most 20 mrw calls in the whole run, on Haiku and on Sonnet, 3 runs each. A run
  that used a banned tool (grep, rg, find, ls, cat, sed, awk, head, tail, the Read/Grep/Glob/Edit/Write
  tools, or any `--help`) is VOID, not a miss, and is replaced by a fresh trial, at most 3 replacements
  per model. The verdict per model, first rule that applies: FAIL if any non-void run misses the
  criterion; otherwise INCONCLUSIVE if it has fewer than 3 non-void runs after its replacements;
  otherwise PASS. The bench passes only if both models PASS. The 2026-09-24 one-off (Haiku, 9 of 9) predates this
  criterion and is not a reading. Harness `scripts/blind-agent.sh` (scoring
  `scripts/blind-score.py`); plan and results under `docs/blind/`, first as blind reading 01.
  **Reading 03 (2026-09-24): PASS**, both models (`docs/blind/blind-03-result.md`). Readings 01 and
  02 are void on scorer defects. Haiku needed all three replacements, each VOID for `cat`.
  **Reading 04 (2026-09-24): FAIL**, both models, on the call budget: h3 and s2 took 21 calls with
  9 of 9 correct (`docs/blind/blind-04-result.md`). It removes reading 03's confound: headless
  `claude -p --safe-mode` under `/tmp`, so no repository documentation in context. Sonnet's calls
  roughly doubled (non-void runs, 23 → 49); Haiku's rose 45 → 55; correctness did not move.
  **Criterion amendment, pre-registered 2026-09-25 before reading 05's first trial** (ADR-070 T3):
  a non-void run must also make at least one mrw call to meet the criterion; 8 of 9 correct with
  zero calls did not use the tool the bench measures. `--help` stays banned as an argument word of
  any command; text that only contains it (`echo "see --help"`) is no longer a use. Re-scoring
  readings 03 and 04 under both changes moved no verdict.
  Reading 05 re-runs `blind-04-plan.md` on the build that ships ADR-070's worked `body=` header: deferred, on M's go
  (six or more headless `claude -p` runs).

## From ADR-008 (a delete says what it removed)

- ~~**An ALIAS spelling of a partially-read file bypasses the per-line ledger
  ENTIRELY, so a write to lines the caller was never served APPLIES.**~~
  **CLOSED 2026-09-09 by ADR-029 T1+T2** —
  `internal/adversarial/ledger_test.go::TestAnAliasSpellingIsTheSameFileToThePerLineLedger`,
  contract §67. Ranked as open until 2026-09-12 because this receipt was never
  struck (M: *"I NAME THEM ALL"*). The write-back two-key SHA refusal further
  down this file is a different defect and stays open. Found by
  the Codex review of PR #128, reproduced 2026-09-07 against that branch at
  `1efd1a6`. `internal/apply/apply.go:510` recovers an aliased observation with
  `sameFileEntry` — that is issue #47's fix and it must keep working — but `:553`
  looks the ledger up again by exact key and `covered()` treats the miss as
  COVERED (`:555`), so every per-line check passes:

      $ mrw --root . read 'real.txt:1'                             # line 1 only
      $ printf '@@ link.txt 4 replace\nPWNED\n' | mrw --root . write -
      ok   link.txt 4 replace  -1 +1

  with `link.txt -> real.txt`; a case-only `REAL.txt` does the same on APFS and
  on NTFS. The exact spelling is refused, as it should be. **This is larger than
  the anchor entry above, which is one visible symptom of it**: for an alias,
  ADR-002's per-line guard is not weakened, it is absent.

  **Pre-registered before the harness exists**, because the obvious fixture
  passes for the wrong reason in two different ways.

  1. A test asserting only that the alias write is REFUSED is green against a fix
     that refuses every alias — which undoes #47. It must also assert that a
     WHOLE read of `real.txt` still licenses a write spelled `link.txt`.
  2. Neither alias is portable, and each is covered on exactly one of this
     repository's two CI operating systems. The symlink half runs on Linux and
     may fail to create on Windows; the case-only half needs a case-INsensitive
     filesystem, so it runs on Windows and cannot run on Linux. Probe at runtime
     and skip — never assert the platform — and say in the record that
     `scripts/contract.sh` can carry the symlink half only, being Linux-only.

  `--root` still refuses first: checked the same day on an in-root symlink
  pointing outside the root, where read and write were both refused by name. So
  this is a contract violation against ADR-002 and ADR-005, not a privilege
  boundary — exactly as for the entry above.

## From the `$` divergence (2026-09-02, no ADR)

- **Measuring whether served size degrades edit accuracy — DEFERRED, and it is **Closed 2026-10-21: note rewritten from docs/curve/: the curve was run and it bent for one client only. Readings 2 and 3 (Sonnet, read arm) were flat, 42/45 and 45/45, the three misses at target+2. Reading 4 (Haiku, read arm) fell 15/15, 12/15, 8/15 across 2, 20 and 200 KB. Reading 5 traced every miss to the served text's row index (target-117 with the window from line 120), not to size. With the bare tool-result delivery Haiku scored 15/15 at all three sizes (readings 8, 9); an outer row number equal to the index brought the miss back (readings 11, 13); gpt-5.6-sol scored 45/45 (reading 16) and Sonnet 45/45 on a thirteen-service fixture (reading 17); readings 6 and 7 are void and reading 14 is evidence-limited. So no size effect is shown, and the bend is a row-index misreading, not a context-size effect. Not answered: the MCP delivery arm at 200 KB (reading 18 void because the host truncates the page, readings 12 and 19 void, reading 20 covers 2 and 20 KB only, 30/30); that is the open measurement under 'A host-truncation measurement of an under-ceiling result'.**
  the most valuable unanswered question this project has.** Named in ADR-014.

  `MaxResultChars` is 200,000 because that fits under Claude Code's per-tool
  ceiling. It bounds a RESOURCE and says nothing about quality. What nobody has
  measured is whether a model's next edit gets WORSE as more context is served:
  the reported degradation with long context is about retrieval and QA, and edit
  authoring is a narrower, more mechanical task it has not been measured on.

  ⚠ The obvious instrument is the wrong one. ADR-014 records peak RSS against
  served bytes (about 12x the served size over MCP, flat on the CLI). That is
  what the SERVER spends. The question is what the CALLER's accuracy does, and
  using a memory curve to justify a context budget is the same category error
  ADR-012 rejected one level up — a measurement pointed at the wrong population.

  Answering it needs the benchmark harness: served bytes as the independent
  variable, edit outcome as the dependent one, across models. If the curve turns
  over, the cap becomes a measured number instead of an inherited one; if it is
  flat, "arbitrary" is a defensible answer and we will be able to say so.

  **PRE-REGISTRATION, written 2026-09-04 BEFORE any harness exists or any datum
  was collected.** It is here rather than in a record because a criterion
  authored after the first look is not a criterion.

  ⚠ THE DEPENDENT VARIABLE IS THE WHOLE PROBLEM, and the obvious ones are
  traps. ADR-009 already counts `applied`, `refused_parse` and `refused_apply`,
  so they are free — and they will be FLAT, because they measure whether the
  caller could author the FORMAT, which has nothing to do with how much was
  served. A flat curve on those would read as "the cap does not matter" when it
  actually means "the easy thing was measured". They are recorded as secondary
  and are not the claim.


  ⚠ AND "FREE FROM THE TALLY" NEEDED CHECKING, because ADR-012's Context
  records that tally as per-checkout and unable to ATTRIBUTE. Verified
  2026-09-04 before the design was allowed to depend on it: with a fresh
  `XDG_STATE_HOME` per trial, `mrw stats` reports that trial alone —
  `applied 1 of 1 plan(s)`, one plan recorded. So the secondary DVs are
  per-cell readable, and the isolation is the state dir rather than the
  checkout. If that ever stops holding, the fallback is parsing each
  `mrw_write` result directly, which is a different code path and should be
  named as such rather than quietly substituted.
  **PRIMARY DV: did the plan address the line it was supposed to address?**
  This is the failure mode that matters and the one every other gate is blind
  to — an edit that parses, applies cleanly, reports `ok`, and changed the
  wrong line. `refused_parse` and `refused_apply` both stay green through it.
  It is also the failure mrw exists to prevent, so it is the honest thing to
  put on the y-axis.

  GROUND TRUTH IS PLANTED, NOT JUDGED. The generator places the target line and
  therefore knows the correct address by construction; scoring is
  `plan addressed line N` against a known N, mechanically. Nothing here needs a
  human to rate an edit, which is what keeps the measurement affordable and
  repeatable — and it is the reason this DV was chosen over "is the edit
  semantically right", which cannot be scored without authoring a rubric and a
  rater.

  ⚠ THE THREAT TO VALIDITY, named up front: a planted target is easy to find if
  it is a unique string, and then the task measures string matching rather than
  reading. The distractors must be NEAR-IDENTICAL to the target — same shape,
  differing in the detail the instruction names — or the curve will be flat for
  a reason that has nothing to do with context size.

  IV: served bytes, varied by padding around the target on both sides.

  ⚠ "THE TASK IS HELD FIXED" WAS FALSE AS FIRST WRITTEN, and the correction
  matters because it is the difference between a clean manipulation and two
  variables moving at once. Padding adds LINES, so the line-number space grows
  and the address the model must produce changes by construction. It cannot be
  held fixed while size varies — the honest statement is that the INSTRUCTION
  and the target CONTENT are identical across cells, the address is not, and
  target position is a stratum rather than a nuisance.

  ⚠ DISTRACTOR COUNT IS A SECOND IV HIDING INSIDE THE FIRST, and this is the
  one that would make a real curve uninterpretable rather than merely absent.
  If the padding IS near-identical distractors, then larger cells have more
  near-misses and "more context" cannot be separated from "more candidates".
  So: the number of near-identical distractors is HELD CONSTANT across size
  cells, and the remaining padding is inert content that is obviously not a
  candidate. Distractor density is a legitimate second experiment; it is not
  this one, and one curve answers one question.

  STRATIFY BY TARGET POSITION rather than randomising it away. Position within
  the served window is the best-documented effect in the long-context
  literature, and if it is folded into the noise the headline curve will
  average a real effect into nothing. Early / middle / late are separate cells.

  REPEATS: the model is nondeterministic, so N trials per cell with the count
  fixed in advance. A cell is a proportion, and proportions need their interval
  reported, not a point.

  **DIRECTION AND THE FLAT ANSWER, committed now.** The prediction is that
  correct-address rate DEGRADES as served bytes grow, most sharply for
  mid-window targets. **If the curve is flat, that is a publishable answer and
  the cap stays arbitrary with evidence** — it does not become a reason to
  search for a different metric until something bends. ADR-009 and ADR-012 both

  **RECEIPT, 2026-09-04 — the instrument exists, the reading does not.** ADR-020 (PR #85) built
  the harness this pre-registration describes: `curve generate` / `score` / `tally`, no model
  client, scored by applying. **The FIRST READING is deferred to ADR-020's Follow-ups**, with the
  criterion above unchanged and not to be re-derived. This paragraph is the entry `adr-debt` looks
  for when the record's Out of Scope names this file.
  refused criteria that could not go red; this one commits to accepting a null.
- **MCP coverage for the Desktop population — the largest open product
  question in this repository.** M, 2026-09-04: *"we need wider MCP coverage,
  which basically calls local mrw under the hood … the potential here IS HUGE,
  for analysts reading and writing mega documents into csv files … humans aren't
  structured in their daily work … this is the single biggest feature that we
  ship only for coders but not desktop users."*

  WHY IT IS NOT JUST "ADD THE FLAGS". The capability gap and the reach gap are
  different problems with different answers, and only some of the CLI surface
  is even meaningful to this population:
  - `--grep` and `--files-from` are the ones that matter — finding the sites is
    exactly what an analyst cannot do by hand across many documents.
  - `--check` is a Go-test runner scoped to changed files; it means nothing for
    a folder of CSVs, and shipping it would be cargo.
  - `iter`, `seen`, `stats` are introspection a Desktop user has no use for.
  - The ROOT is the hard part, not the flags. See the correction above.

  WHAT TO DECIDE FIRST, before any of it: whether an analyst's answer is a wider
  MCP tool set, or one tool whose spec language already covers finding (mrw's
  read specs take a regexp) plus a root model that fits scattered documents.
  Those are different records. Needs its own ADR, with M's scope decision, and
  it should NOT be inferred from ADR-016 — that record deliberately covers only
  what the surface SAYS, and its refusal of parity is scoped to itself.

  **M ANSWERED THE SCOPE QUESTION on 2026-09-04: both, as two records.** The
  CAPABILITY half is done — ADR-017 shipped `grep` and `exclude` on `mrw_read`,
  with a match INDEX when the results will not fit and `after` to page it. It
  also settled `--files-from` permanently on the flag's own documented
  rationale: it exists to undo shell word-splitting, and MCP has no shell.

  **THE REACH HALF IS STILL OPEN AND IS FILED HERE.** ADR-017, its T1 and its
  T2 each defer "any root or multi-root change" to this entry, and this
  paragraph is their receipt — they pointed here first at a filename
  (`ADR-018`) that did not exist, which `adr-debt` correctly refused as a
  pointer to nowhere.

  What the reach record has to decide, carried forward so it is not re-argued:
  repeatable `--root`, ALLOW-ONLY (a deny list needs symlink resolution and
  reintroduces every path-handling bug already fixed), resolved once at
  startup, the boundary set by the launcher rather than by a file mrw can read
  and therefore widen, and one state namespace per root. `state.Dir(root)`
  already hashes the resolved absolute root so N namespaces come free, but
  `apply.Apply(root, …)` takes ONE root and `seen.Load(root)` loads ONE ledger
  per run — a cross-repo plan needs the ledger resolved PER HUNK, which changes
  what a run is.

  ⚠ **#81 IS DONE AND REACH IS NOT — THEY SEPARATED.** When #81 was filed this
  entry said it "belongs to that record too". It does not any more. ADR-018 took
  it, because the axis turned out to be EXPLICIT VERSUS ACCIDENTAL rather than
  which directory is unpleasant: `ResolveRoot` already returns a `Source`, so
  "did anyone say this?" is a value that exists. A fallback onto a filesystem
  root or the home directory is refused; anything explicit is honoured, `/`
  included. That rule says nothing about how MANY roots there may be, which is
  why it could ship without waiting for this entry.

  ⚠ **AND THE NUMBER MOVED.** ADR-017's Out of Scope, its T1 and its T2 all say
  reach is `ADR-018`. That was true when they were written and is now wrong:
  **018 is the root guard, and REACH IS ADR-019**. The deferrals point at this
  entry rather than at a number precisely so a renumbering cannot break them —
  which is the reason `adr-debt` refused the original `ADR-018` pointer as a
  pointer to nowhere.

  **RECEIPT, 2026-09-10 — ADR-019 drafted as Proposed.**
  `docs/adr/ADR-019-desktop-reach-is-one-named-root-per-run.md` exists.

  **RECEIPT, 2026-09-10 — Naming pick: A — launch --root only.**
  M: *"A"*. Status Accepted. Fork 3: `mrw mcp` stays single-root. Do not
  measure Desktop `roots/list`. Do not implement B or C. T1 encoded the pick;
  T2 pins two-root isolation; T3 teaches launch `--root`. The historical
  analysis above is what the record carried forward; it is not deleted.

  **RECEIPT, 2026-12-13 — ADR-219 amends Fork 3: the launcher allows more roots.**
  `docs/adr/ADR-219-mrw-mcp-serves-the-roots-its-launcher-allows.md`. Allow-only, resolved once at
  startup, set by the launcher (`mrw mcp --allow DIR`, `MRW_MCP_ALLOW`, `$VAR` expanded per machine),
  never by a file or a call; a call names one served root with `root` and runs wholly in it, one
  ledger per root. A plan still never spans two roots, so the per-hunk ledger question stays closed.
  The trigger was not Desktop: the directories an agent needs beside its project (the host's config
  directory, a scratch directory) sit at a different path on each machine.

  **From ADR-019 Follow-ups, kept here so the record's deferrals have a receipt:**
  - A Desktop-population measurement of how many trees one session actually
    needs. The coder count is not that measurement.
  - Whether Claude Desktop sends `roots/list` — filed for pick C only. Pick A
    (ADR-019:108-110) wires no client request, so this is measured only if a
    reading ever argues for C. ADR-011 deferred the same client request here;
    this is that receipt too — the follow-up trigger (second host;
    `CLAUDE_PROJECT_DIR` host-specific) is met.
    Not run 2026-09-16 — this session is Cursor, not a Claude Desktop MCP session. Still not the coder count. Pick A stands.

  **Desktop reading 0 — 2026-09-24, this Mac. NOT the analyst measure.** Claude
  Desktop has `mrw` registered as `--root /path/to/tool-multipathreadwrite
  mcp` (path anonymized). `~/Library/Logs/Claude/mcp-server-mrw.log`, 2026-09-04 → 2026-09-24:
  84 launches (`mrw mcp: serving` lines, all this one root), 34 `initialize`,
  1 `tools/call`, 0 `roots/list`, 0 `outside the root`. Population: one coder's
  machine, where the CLI is the tool of choice. It says Desktop reach is idle
  here; it says nothing about what an analyst session needs. Trees-per-session
  stays unmeasured. Reading 1 is one analyst task M runs in Desktop.

  **Desktop reading 1 — 2026-09-24, a Windows 11 Pro 10.0.26200 machine, Claude
  Desktop Store build, mrw v1.22.3 (`63729bd`, checksum matched SHA256SUMS). A
  CODER task, NOT the analyst measure** — the folder M picked was the
  quality-harness repository. Task: compare two ADR task folders in different
  branches of the tree and write a summary into a third place. From the
  Desktop log (`%LOCALAPPDATA%\Claude\Logs\mcp-server-mrw-docs.log`; the Store
  build's config lives under `%LOCALAPPDATA%\Packages\Claude_<id>\LocalCache\Roaming\Claude\`,
  not `%APPDATA%\Claude`): 3 `serving` lines, all one root; Desktop launched
  the server twice within 0.4 s and shut the first down before `initialize`;
  5 `tools/call` over ~66 s; 0 `roots/list`; 0 `outside the root`. Per-tool
  counts are NOT observable — this log format omits the tool name; the 4 reads
  + 1 write split is inferred from the output file's mtime. Trees this session
  needed: 1. Taken by a peer session on M's machine; reading 2 (an analyst task
  over documents) is still the open measure.

  **Reading 2 protocol — refreshed 2026-10-03 for v1.47.0 (plan item 5). M runs it; nothing ships for it.**
  - Setup: Claude Desktop with `mrw --root <the analyst folder> mcp` (launch `--root`, ADR-019 pick A), mrw
    v1.47.0 or later checked against `SHA256SUMS.txt`. The folder holds documents, not a repository: no
    `.git`, no `go.mod`, no `.quality-harness.json`.
  - Task: one analyst task — read several large text, markdown or CSV files across subfolders, pull named
    fields out of them, write one CSV and a short summary. Phrase it as a person would, without naming mrw.
  - Record from `mcp-server-mrw*.log` and the transcript: the version and build; the `serving` lines and
    their roots; counts of `initialize`, `tools/call` (per tool where the log names it), `roots/list` and
    `outside the root`; how many trees the session needed — the open measure; which of `grep` (and its
    INDEX and `after` paging), `files_from`, `max_lines` and `stat` were used; whether any write ran a check
    (none is due in such a folder, ADR-054/113 — one that ran is a finding) or asked for `then` (ADR-115);
    every refusal and whether the session recovered; any `-- PARTIAL:` page and any checkpoint not acked;
    wall time.
  - Write here: trees needed, whether one launch root sufficed, and each argument the analyst never touched.

## From ADR-020-T2 (a target the instruction does not name)

- ~~**Run a reading against the relational fixture.**~~ **CLOSED 2026-09-05 by reading 3** (#96, `docs/curve/reading-03-result.md`): 45 of 45 under the pre-registered criterion, flat, and the prediction that the relational fixture is harder refuted (ADR-020 Follow-ups). T2 builds the selector; it does not spend the
  trials. The criterion is the one already pre-registered above and must not be re-derived — correct
  address rate against served bytes, stratified by position, refusals reported separately, a flat
  curve accepted as an answer. What the first reading adds is that the NAMED fixture is at ceiling
  (42/45, `docs/curve/reading-02-result.md`), so a relational reading is the first one whose curve
  has room to bend. It is a budget decision, which is why ADR-020 keeps readings out of its tasks.
## From ADR-027 (an empty file is created on purpose, or not at all)

- **A successful alias-spelled write leaves ONE file recorded under TWO ledger
  keys, and the recorded spelling then gets a refusal that is not true.**
  Measured 2026-09-07 while writing ADR-029, against the v1.4.0 binary. With
  `link.txt -> real.txt`, reading `real.txt:1-3` and writing `@@ link.txt 2`
  succeeds and `mrw seen` shows both:

      4c650896  the whole file            link.txt
      880553fc  lines 1-3                 real.txt

  A later plan naming `real.txt` is then refused with

      real.txt changed since mrw last saw it (recorded 880553fc, now 4c650896):
      re-read it before editing, or pass --force to overwrite blind

  which says something false — mrw made that change itself, one call earlier.
  `sameFileEntry` does not help here: the exact key IS present, so no alias
  recovery runs, and the SHA comparison is against the stale entry.

  **Not fixed by ADR-029, and deliberately.** That record resolves identity for
  the per-line gate on the READ side; this is the WRITE-back side, where two
  keys are created rather than one consulted. It fails SAFE — it refuses, it
  never applies — so it costs a caller a re-read and a confusing sentence rather
  than a wrong edit. Fixing it means either reconciling SHAs across aliases in
  the file-level check, or keying the ledger on resolved identity, which
  ADR-029's Alternatives rejects because `mrw seen` prints the keys the caller
  typed. Promote it if a caller reports the refusal in the wild; the entry
  exists so the next reader does not mistake it for part of ADR-029.

  Reproduced on v1.69.0, 2026-10-21: after a write through link.txt, a write to real.txt is refused 'changed since mrw last saw it'; fails safe, the message is false.

## From ADR-034 (state that names a checkout nobody has)

- **A prune that refuses when the marker's volume is absent.** PRE-REGISTERED, so the criterion
  predates the first report rather than being written to fit it. ADR-034's exact test — the `root`
  marker names a path that is not a directory — cannot distinguish a deleted checkout from one on
  an unmounted volume. Today the operator is the gate: the command is explicit, `--dry-run` shows
  the list, and a lost ledger costs a re-read and cannot cause a wrong edit (ADR-002) — though the
  iteration working set and the authoring tally in the same directory are lost outright.

  **What would promote this:** one report of a real `--prune` that removed state for a checkout on
  a volume that was merely unmounted. The answer is then a refusal for entries whose marker names a
  path under an absent mount point, NOT an age gate — an age gate deletes the same entries a
  fortnight later and adds a number nobody can defend. ADR-034's Alternatives rejects the age gate
  in advance for that reason.

## From ADR-054 (a write that applied can still leave a broken tree)

### From ADR-055 (v1.17.0)

- **The pricing campaign had no data source** — **closed by ADR-056 T2**
  (`mrw stats` pricing block; contract §96). The criterion above is unchanged;
  only its source sentence was corrected.

### Pre-registration: a default `--strict-balance`

Written 2026-09-13, BEFORE any campaign, so the criterion is not shaped by the
result (this file's rule). ADR-055 T3 ships the flag opt-in. It may be argued
as a default only if a campaign over three real corpora — Zeus, this
repository, playtrix — reads `mrw stats --json` `.pricing` in each checkout
(ADR-056: mrw prices the flag as writes land, because ADR-009 holds no plan
text to replay after the fact) and reports, per corpus: how many landed writes
the flag would have refused (`strict_would_refuse`); of those, how many went on
to break the tree (`_broke`: the check ran and failed) versus how many did not
(`_held`: the false positives). `_unchecked` counts neither way and is reported
so an MCP-heavy corpus cannot flatter the flag. Criterion:
**false positives under 5% of refusals in every corpus, with at least 50
refusals total**, or the default stays off and the flag stays what it is. A
campaign that reports the true-positive count without the false-positive count
does not qualify — the number that argues a default is the one that costs the
caller, not the one that flatters the tool. Arm the campaign with *"price
strict balance"*.
A named corpus with no checked refusals (`broke+held == 0`) has no defined rate and does not pass.

Ran 2026-09-13 against PATH `mrw` v1.18.0 (`a5c4f24`). `mrw stats --json`
`.pricing` in each checkout (landed writes are the older tally; pricing only
counts writes that landed on a binary that prices):

| corpus | landed | candidates | would_refuse | broke | held | unchecked |
|---|---|---|---|---|---|---|
| this repository | 307 | 0 | 0 | 0 | 0 | 0 |
| Zeus | 296 | 0 | 0 | 0 | 0 | 0 |
| Playtrix | 127 | 0 | 0 | 0 | 0 | 0 |

**Does not qualify** — 0 refusals total; the bar is ≥50. Default stays off.
v1.18.0 shipped the same day; earlier landed writes were not priced. Same
quote re-arms a later read. Do not synthesize wrap-tails to fill the
counters: the criterion is real corpora.
Ran 2026-09-16 against PATH `mrw` v1.22.0 (`6896442`). Same three checkouts as 2026-09-13. `mrw stats --json` `.pricing` (landed is the tally, not `.pricing`):

| corpus | landed | candidates | would_refuse | broke | held | unchecked |
|---|---|---|---|---|---|---|
| this repository | 320 | 0 | 0 | 0 | 0 | 0 |
| Zeus | 360 | 26 | 1 | 0 | 0 | 1 |
| Playtrix | 135 | 4 | 0 | 0 | 0 | 0 |

**Does not qualify** — 1 refusal total (Zeus, `_unchecked`); the bar is ≥50. Zeus `broke+held == 0` so the FP rate is undefined and that corpus cannot pass "under 5% in every corpus with checked refusals". Default stays off. Same quote re-arms a later read. Do not synthesize wrap-tails.

Stress of that same binary, 2026-09-13: `FuzzBalanceDelta` ~2.06e6 execs
clean; `TestRandomisedApplyBalanceFollowsTheDecision` seeds 54/1/7/13/99
(400 ops each, all five parser ops) clean; break campaign 47 = 47, no exit
diff vs `docs/break/campaign-v1.18.0.txt`; random CLI matrix 440 writes
across seeds 118/7/13/99, exits only in {0,1,2,3}, zero crashes, ADR-001
held on every exit 1, `--json` receipts carried `pattern`, constructed
wrap-tails with `--strict-balance` refused at exit 1. `*** Delete File:`
and a hunk-less `*** Move to:` compile and apply (ADR-057); Move to with
extra `@@` hunks still compile-refuse at exit 2 and leave the tree.

## Pre-registered for ADR-119 (indent and closer advisories) — the bar, written before any measurement

Zy, 2026-10-02 ("<5% and 5/5 fixtures"). Registered here, in its own commit, before the heuristics are measured,
so the result cannot move it:

- **closer** — fires on a `replace` whose last non-blank body line equals the line right after the replaced range
  (when that line exists and is not blank). **indent** — fires on a non-prose `replace` whose first or last
  non-blank body line's leading whitespace differs from the first or last replaced line's.
- **False positives:** replayed from the non-merge history of every repository under `~/GolandProjects` and
  `~/CursorProjects` (each modification hunk of `git diff -U0 k^ k` as a replace, vendored, generated, lock and
  `node_modules` files excluded, hunks capped per repository), each heuristic must fire on **under 5% of those
  replaces in every language bucket** that has at least 50 of them.
- **True positives:** each must catch **5 of 5** field fixtures (the offsets recorded under "From the field
  reports" above: Blade `@endif`, HTML `</div>`, markdown fence, YAML block scalar, Ansible `when:`) — closer the
  closer cases, indent the indentation cases, and together all five.
- A heuristic that misses its bar does not ship; the record says so with the numbers.
- **Amended after the first measurement (Zy, 2026-10-02, "K4 closer, defer indent").** The first run (seed 119,
  400 replaces a repository, 3,475 replaces from 16 repositories) missed the bar on both registered heuristics:
  closer caught 2 of its 3 fixtures — the markdown fence's survivor is the fourth line after the range, which a
  line-right-after comparison cannot reach — at 0.00% everywhere; indent caught both of its fixtures but fired on
  19.35% of `.py`, 14.29% of extensionless, 11.89% of `.js` and 8.99% of `.php` replaces. Registered now, before
  the second run, and chosen AFTER seeing the first run's numbers, which is why it is measured again on a fresh
  sample rather than shipped on those: **closer** fires on a `replace` whose last non-blank body line, trimmed,
  is a closer-shaped token (` ``` `/`~~~` fences, a run of `}` `]` `)` with trailing `;` `,` `)`, `</tag>`,
  `@end…`, `end`, `fi`, `done`, `esac`) and equals one of the next 4 non-blank lines after the range, trimmed. The
  bar is unchanged: under 5% in every bucket of 50 or more, and 3 of 3 closer fixtures. The second run uses seed
  2119, 1,200 replaces a repository and 6,000 commits sampled a repository (`stress.py --seed 2119 --cap 1200
  --max-commits 6000`), so it overlaps the first run's hunks only partly. **indent** is withdrawn (see "From
  ADR-119").
- **Amended after review (Zy, 2026-10-02, "Refine and re-measure").** The in-process review of PR #322 found
  that run 2's corpus could not contain the commonest correct shape: `git diff -U0` hunks never hold an unchanged
  closer, so a replace THROUGH its own closer (`if x {…}` replaced through its `}`, the outer `}` below) was never
  replayed, and the shipped closer fires on it. Registered now, before the third run: **closer** additionally
  requires that the replaced range's last non-blank line, trimmed, is NOT equal to the body's last non-blank line,
  trimmed — the body brought a closer the range did not end in. The corpus gains a second replay: each `-U0`
  replace whose next 4 non-blank original lines hold a closer-shaped line is ALSO replayed extended through the
  first such line, its range ending there and its body carrying the same unchanged lines — the shape callers are
  taught to write. The bar is unchanged and applies to EACH replay separately: under 5% in every bucket of 50 or
  more, and 3 of 3 closer fixtures. The third run uses seed 3119, 1,200 replaces a repository and 6,000 commits
  (`stress.py --seed 3119 --cap 1200 --max-commits 6000`).

## From ADR-119 (sibling-closer false positive)

- **A valid sibling expression triggers the closer hint.** A private field report described
  a multi-line RSpec expectation whose closing `)` matches a second expectation's closing `)`
  within four non-blank lines. Reproduced with the installed v1.79.0: the edit is correct and
  exits 0, but the receipt warns about line 10. The standalone
  [regression and duplicate-closer control](../break/shape-hints/sibling-closer.md) captures the case;
  it currently exits 1. Owner: mrw's ADR-119 follow-up. Before changing the heuristic, use both
  cases and remeasure false positives and true positives under ADR-119's bar. This entry records
  the open warning-quality defect; it does not amend that bar or the shipped contract.
  The [observable-costs and warning-evidence follow-up](../specs/2026-10-30-observable-costs-and-warnings.md)
  implements an offline evidence report and controls; it adds no shipped MRW diagnostic command or receipt field.
  The [eight-case verification](../bench/observability/RESULTS.md) also finds a valid nested closer warning
  (line 5); both false positives remain open. Two real duplicate controls still warn. No shipping bar is met.

### Pre-registered 2026-11-02 for the sibling-closer false positive — written before any variant code or run

**Variant `closer_k4_token_ne_net`.** The shipped `closer_k4_token_ne`, firing only when the body's net
count for its closer's kind differs from the replaced range's. Net is openers minus closers, counted on raw
text, strings and comments included, as ADR-055's balance row counts. The kinds:
- `}`, `)`, `]`: their bracket pair.
- `</tag>`: `<tag` against `</tag>`.
- `@endX`: `@X` against `@endX`.
- a fence: the parity of fence lines.
- any other closer token (`end`, `fi`, …): no net is computed, and it fires as now.

The hypothesis: in every true positive measured so far the replaced range opened a structure (net +1) and the body
closed its own (net 0). The Blade, HTML and markdown field fixtures all have that shape. In the false positives
both nets are 0: `sibling_spec.rb`, `nested.go`, and two replaces in this session's own work.

**It ships only if every one of these holds, else it does not ship and this entry records why:**
1. The three closer field fixtures in `docs/break/shape-hints/stress.py` (blade, html, markdown) still fire.
2. In `scripts/mrw_observe.py`'s eight warning cases:
   - `duplicate.md` and `blanks.md` still fire;
   - `sibling_spec.rb` and `nested.go` no longer fire;
   - the other four are unchanged.
3. On the history replay with run 2's parameters (seed 2119, `--cap 1200`, `--max-commits 6000`, the same
   directories), and again on a fresh seed 3119:
   - the variant fires fewer times than `closer_k4_token_ne`;
   - no fire is gained;
   - every bucket of 50 or more replaces stays under ADR-119's 5% bar.

   The variant only removes fires, so the bar cannot be newly missed. The result reports how many fires it removes,
   and of what shape, so a removed true positive is visible. The replay's `through_closer` true-positive rows,
   if any, are reported separately: losing one is a finding against the variant.
4. Any fire it removes on the replay is read by hand from a 20-fire random sample (seed 4119). If any one of them is
   a real orphaned closer, the variant does not ship.

Owner: mrw's ADR-119 follow-up. Shipping needs an ADR amending ADR-119 and Zy's acceptance; this entry decides
nothing beyond the bar.

**Result, 2026-11-02: does not ship. Bar 3 missed on seed 3119.**
- `docs/break/shape-hints/stress.py` gained the variant; no other change.
- Each seed took about 33 s over 14 repositories and one worktree.

**Corrections, from the cloud review of #593.** The registration above stands as committed.
- **Seeds.** Neither seed was fresh: 2119 is ADR-119's second run and 3119 its third. Both samples were seen when
  ADR-119 was tuned, so these figures are no held-out check.
- **Corpus.** It is not ADR-119's: 14 repositories here against 16 on 2026-10-02. One rng is shared across
  repositories in sorted order, so a changed corpus reshuffles every sample after it. "Run 2's parameters" did not
  reproduce run 2's sample.
- **Bar 3's true-positive half could not fail.** On every `through_closer` row, `ends_alike` holds by construction:
  the range and the body end on the same line. So both `ne` variants fire 0 times on those rows (3,249 rows on seed
  2119, 2,944 on 3119). And because the variant is the shipped hint ANDed with one more condition, "fewer fires, none
  gained" is a tautology. Only the 5% bucket bar and bar 4 could fail, and bar 4 was not run. A next registration
  needs a true-positive guard that can fail.
- **The code differed from the registered definition.** The tag opener needed a character after the name, so a bare
  `<div` ending the replaced range counted 0. A self-closing `<x-foo />` counted as an opener. Both were fixed to match
  "`<tag` against `</tag>`", and both seeds re-run. The numbers below are from the fixed code. The verdict did not
  change.
- **Self-closing tags, from the Codex review of #593.** The self-closing count put `\b` after the name, so `<x-foo-bar />`
  counted against `x-foo`. It now needs a space or `/` after the name, as the opener does. Both seeds were re-run.
  The replace counts moved a little because this repository gained commits between runs.

Bar 1 held: the blade, html and markdown field fixtures all still fire.

Bar 2 held: all eight `scripts/mrw_observe.py` cases match their expected hint. `sibling_spec.rb` and `nested.go` no
longer fire; `duplicate.md` and `blanks.md` still do.

Bar 3 missed. False fires on correct committed edits, from the `-U0` replay:

| seed | replaces | `closer_k4_token_ne` (shipped) | `closer_k4_token_ne_net` | removed, by closer shape | `blade` shipped / net |
|---|---:|---:|---:|---|---:|
| 2119 | 11,678 | 139 | 11 | `}` 112, tag 9, `]` 4, `)` 2, fence 1 | 5.66% / 1.89% of 53 |
| 3119 | 11,631 | 122 | 22 | `}` 83, tag 13, `]` 2, `)` 1, fence 1 | 9.28% / **6.19%** of 97 |

On seed 3119 the variant's `blade` bucket is over the 5% bar, so it does not ship. The six `blade` fires it keeps are
10 to 18-line rewrites of nested templates. Their net tag count really does differ, because the hunk changes how much
structure it encloses, so a closer-token rule cannot tell them from an orphan. No further variant is proposed.

**About the shipped hint.** On this corpus the shipped `closer_k4_token_ne` is over ADR-119's bar in `blade`: 5.66% and
9.28%. ADR-119's runs never had a `blade` bucket of 50 or more replaces, and its corpus differed, so this is a first
measurement of that bucket, not a measured regression. It is an open question for Zy whether the hint should keep
firing on `.blade.php`. Owner: as above.

## Pre-registered for ADR-156 (does mrw pay for itself on agent runs) — the bar, written before any run

Zy, 2026-10-14: both Sonnet 5.5 and Opus 5.5; our own oracle-graded tasks and a SWE-bench Verified slice; configuration B with mrw forced; the subscription only. Registered here, in the record's first commit, before `bench`, any task or any run exists, so a result cannot move it:

- **Unit and pairing.** An attempt is one `claude -p` run of one task, in one configuration, on one model, in a fresh worktree. Attempts are paired by task within one model and one task source, and never pooled across models or sources.
- **Primary outcomes.** *Solved*: the oracle exits 0 (SWE-bench: the official harness says resolved). *Silent mis-edit* (own tasks only): the run's stream-json result is a success, and the tree differs from the attempt's base outside the task's allowed regions, or a touched file fails its structural check.
- **Cost.** The `total_cost_usd` of the CLI's stream-json result; the raw input, output, cache-read and cache-write tokens are recorded beside it.
- **Verdict**, per model and task source, on the admitted attempts, with a paired bootstrap over tasks (10,000 resamples, seed 156) and 95% intervals:
  - **PAYS** — the mean per-task relative cost (B − A) / A is −10% or lower, its interval lies wholly below 0, and the interval of the solved-rate difference B − A has its lower bound at −5 percentage points or above.
  - **LOSES** — the cost interval lies wholly above 0, or the solved-rate interval lies wholly below 0.
  - **INCONCLUSIVE** — neither.
  - **Where PAYS and LOSES both hold** — the cost interval wholly below 0 and the mean at −10% or lower, while the solved-rate interval has its lower bound at −5 points or above yet lies wholly below 0 — **LOSES wins.** A clarification decided by Zy on 2026-10-14, before any stage ran; the bar's numbers are unchanged.
- **Configuration B's shell reads** (`cat`, `grep`, `head` and their kin given a path) are counted, not refused, and the count is reported beside every verdict. Decided by Zy on 2026-10-14, before any stage ran.
- **Silent mis-edits** are counted per configuration and printed beside every verdict; if B has more than A, the headline says so whatever the verdict.
- **Admission.** The only exclusions:
  - an attempt that ended before its first tool call with an authentication, rate-limit or CLI start error, re-queued at most twice;
  - an attempt `bench` could not set up or grade (worktree, oracle start), re-queued once.
  Every excluded attempt stays in the receipts. An agent that gives up, errs or runs past the budget (20 minutes, 60 turns) is unsolved, with its cost counted.
- **Sample.** Stage 1: a pilot of 5 tasks × 2 × 1, not counted, then 30 tasks × 2 configurations × 2 repeats on Sonnet 5.5. Stage 2: the same on Opus 5.5. Stage 3: 20 SWE-bench Verified instances (the lowest `sha256("adr-156:" + instance_id)`) × 2 × 1 on each model, labelled small.
- **Power, said first.** Thirty paired tasks cannot show a small difference in solved rate. The bar asks for non-inferiority within 5 points, not equality, and INCONCLUSIVE is a result.
- **Publication.** PAYS, LOSES and INCONCLUSIVE are published alike, in `docs/bench/RESULTS.md` and one README sentence each.
- **Not measured now, recorded so it is not forgotten:** other hosts (Codex, Cursor, Claude Desktop); mrw over MCP rather than the CLI; an API-key run with `--bare`, which returns only on Zy's word if the subscription canary fails.

## Pre-registered for ADR-158 (Stage 1b) — written before any Stage 1b run

Zy, 2026-10-15, after Stage 1 came out INCONCLUSIVE: fix what Stage 1 showed was the harness's or the corpus's, add tasks a global substitution gets wrong, and run Stage 1b. Registered in ADR-158's first commit, before any of its tasks or runs exist:

- **The bar is ADR-156's**, unchanged: unit and pairing, outcomes, cost, the PAYS / LOSES / INCONCLUSIVE rule with LOSES winning an overlap, admission and exclusions, the budget, B's counted shell reads and slipped writes, the silent mis-edit headline.
- **Sample.** A pilot of 5 tasks × 2 × 1 — three `varied-multi-site`, at least one agentsmemory — stage `pilot`, not counted; then every measured task not superseded — Stage 1's 28 kept tasks, `site-html-cost-faq-2`, `am-go-sha-message-2` and ten `varied-multi-site` tasks, 40 in all — × 2 configurations × 2 repeats on Sonnet 5.5, stage `stage1b`, every attempt on this Mac, Stage 1's host.
- **After the pilot**, a task is superseded only for an oracle defect shown on its base or its reference fix, never for what an attempt did; a superseded task is replaced one for one, so the stage stays at 40.
- **Never pooled.** Stage 1b's verdict is its own; it is not combined with Stage 1's, whose verdict stands as computed.
- **Descriptive rows, registered now:** the `check_red_at_base` row, as in Stage 1; and one more over the ten `varied-multi-site` tasks alone, those red at base included, printed beside the verdict in parentheses and never in its place.
- **What changed from Stage 1, all in both configurations:** the attempt's shell is bash, so no zsh startup file is read; the CLI's task directory, git's global configuration and Python's user site are not the user's; and agentsmemory's "## Gate" and "## When the tools are absent" sections are dropped from its `AGENTS.md`.

## Pre-registered for ADR-156 T4 (Stage 2 on Opus) — written before any Stage 2 run

Zy, 2026-10-15, after Stage 1b and ADR-159: Stage 2 runs the corpus as it stands, not Stage 1's thirty. ADR-156's registration said "Stage 2: the same on Opus 5.5", written before three of Stage 1's tasks were found misgraded and superseded and before ADR-158 closed Stage 1's isolation gaps; Zy chose "Current 40" over "Stage 1's 30 as is". Registered here, before any Stage 2 attempt exists:

- **The bar is ADR-156's**, unchanged: unit and pairing, outcomes, cost, the PAYS / LOSES / INCONCLUSIVE rule with LOSES winning an overlap, admission and exclusions, the budget, B's counted shell reads and slipped writes, the silent mis-edit headline.
- **Sample.** A pilot of Stage 1b's five pilot tasks (`am-vms-stamp-builds`, `qh-vms-listing-timeout`, `site-vms-social-metadata`, `am-go-sha-message-2`, `site-html-cost-faq-2`) × 2 × 1 on Opus 5.5, stage `pilot`, not counted; then every measured task not superseded — Stage 1b's forty with `cac-rename-post-send-2` in place of `cac-rename-post-send` — × 2 configurations × 2 repeats on Opus 5.5, stage `stage2`, every attempt on this Mac.
- **The attempt environment is Stage 1b's** (ADR-158 Decision 1 and 2), in both configurations.
- **After the pilot**, a task is superseded only for an oracle defect shown on its base or its reference fix, never for what an attempt did, and replaced one for one, so the stage stays at 40 (ADR-158's rule).
- **Never pooled.** Stage 2's verdict is its own, one per model as ADR-156 registered; it is not combined with Stage 1's or Stage 1b's.
- **Descriptive rows, registered now:** the `check_red_at_base` row; the ten `varied-multi-site` tasks alone; each printed beside the verdict in parentheses and never in its place.

## Pre-registered for ADR-156 T5 (Stage 3, the SWE-bench slice) — written before any Stage 3 run

Written on 2026-10-15, after T5's feasibility probe and before any Stage 3 attempt, and before Zy's word to start it (T5 S3). ADR-156's registration fixed the selection rule, the harness grading and "20 SWE-bench Verified instances × 2 × 1 on each model, labelled small"; this fixes how an attempt is built, graded and ordered:

- **The bar is ADR-156's**, unchanged, one verdict per model; silent mis-edits are not measured on this slice (ADR-156 Decision 4), and `bench analyze` prints "not measured" there, not a count.
- **The slice.** `bench/swe-bench/selection.json`: the dataset `SWE-bench/SWE-bench_Verified`, test split, revision `78f471bf655a3137b2e8a75af1501690ec009ec3` (500 instances), and its 20 lowest `sha256("adr-156:" + instance_id)`; graded by `swebench` 5.0.2.
- **An attempt** runs on this Mac as every other stage's does (ADR-156 Decision 2, Stage 1b's environment): its tree is the instance's repository at `base_commit`, built from a local clone named in `bench/repos.json`; its prompt is the instance's `problem_statement` and nothing else of the row — no hints, no test patch, no names of the tests that grade it. The attempt has no per-instance Python environment, so it cannot run the repository's tests unless it builds one itself; that holds for both configurations alike.
- **Grading.** The tree's whole change against its base, new files included, is the prediction; the official harness runs it in the instance's image (`linux/amd64`, under emulation on this Mac); `resolved` is solved. A tree with no change is unsolved and the harness is not started. A harness run that wrote no report is the registered "could not grade" exclusion, re-queued once.
- **Order.** Instances run in the selection's order, and an instance's attempts — both models, both configurations — run one after another in the seeded order among themselves, so its image is pulled once and removed after they are graded: twenty images (10.6 GB for the first) do not fit on this disk together (T5 S2). This replaces Stages 1 and 2's seeded order across tasks, for this stage only.
- **Pilot.** The first selected instance, `matplotlib__matplotlib-22719`, × A/B × 1 on Sonnet 5.5, stage `pilot`, not counted; every transcript is read before the stage runs, and a harness defect is fixed and the pilot rerun into a new directory, the old one kept.
- **Sample.** Then 20 instances × 2 configurations × 1 repeat × Sonnet 5.5 and Opus 5.5, stage `stage-3-swe-bench`, one directory, 80 attempts.

## Pre-registered for ADR-160 (Stage 4) — written before any candidate is drawn

Zy, 2026-10-15, after Stages 1b and 2 came out INCONCLUSIVE with both configurations near ceiling: a harder stage in the categories where mrw's mechanism should matter, chosen by rule. Registered in ADR-160's first commit, before `bench mine` exists or any Stage 4 task, pilot or run:

- **The bar is ADR-156's**, unchanged: unit and pairing, outcomes, cost, PAYS / LOSES / INCONCLUSIVE with LOSES winning an overlap, admission and exclusions, the budget of 20 minutes or 60 turns, B's counted shell reads and slipped writes, the silent mis-edit headline. One verdict per model and per task source (Stage 4's own tasks; the `swe-multi-hunk` slice), never pooled with Stages 1 to 3.
- **Selection, in the order of `sha256("adr-160:" + key)`:**
  - `wide-rename`, 10 tasks: a Go identifier in agentsmemory at a pinned commit of `origin/main`, declared once in the module, in no string literal and no generated file, every whole-word occurrence outside comments an identifier token, 15 or more occurrences across 8 or more files counting comments (key: the identifier). The new name has the same byte length, is absent from the repository and is fixed before any attempt; the reference renames comments too and must pass `go build ./...`, `go vet ./...` and `gofmt -l`, or the candidate is skipped for the next, the skip recorded — the build gate is part of selection.
  - `check-coupled`, 8 tasks — amended by Zy on 2026-10-15 ("Construct from the tree") before anything was drawn for it, since agentsmemory's history up to `d038def` holds no commit the first rule admits (248 commits of the right shape, none changing only literals): a string literal in a non-test `.go` file of agentsmemory at `d038def`, not an import path or a struct tag, starting with a letter, appearing exactly once in that file and in no other non-test file, whose value a `_test.go` file in the same directory also holds as a literal (key: the path and the value); the new value flips its first letter's case; the instruction comes from a template, "In <file>, change the string <old> to <new>, and keep the tests passing."; the reference changes the source and every test file of the directory holding it; the package's tests must pass at the pinned commit, fail when only the source literal is changed, and pass on the reference, or it is skipped, the skip recorded (the middle condition added before any check-coupled task was built: without it a literal no test asserts gives the task two answers).
  - `swe-multi-hunk`, 20 instances: SWE-bench Verified at revision `78f471bf655a3137b2e8a75af1501690ec009ec3` whose gold patch has 5 or more `^@@ -` hunk headers, Stage 3's twenty left out (key: the instance id).
  - The control: the six existing `single-line` tasks.
  - The 24 own-task ids are written to `bench/stage-4-tasks.txt` and run by `--task`.
  - The code at the drawing commit is the rule: the predicates are what `bench mine` and `bench swebench-select` implement at the commit T2 draws with, named in T2's sign-off; a gap between this prose and that code found after the draw is recorded beside the stage, never fixed by redrawing. A `check-coupled` commit may also touch a non-Go file holding the same literal, judged by the same token rule.
- **Calibration on configuration A only, outside the sample:** `wide-rename` candidates 11–14 and `check-coupled` 9–12 × A × 2 on Sonnet 5.5, stage `pilot`. At 7 or more solved of 8, the floor is raised once (`wide-rename` 25 occurrences across 12 files; `check-coupled` a literal held by 2 or more test files), the sample redrawn and the earlier draws deleted before any counted run; if A still solves 7 or more on the new floor's candidates outside the sample, the category runs as drawn and is reported at ceiling. No task is kept or dropped for an outcome, and no measured task is a calibration task. Harness pilots — the first 2 tasks of each own category × B × 1, and the first instance of each SWE-bench repository Stage 3 did not use × A/B × 1 — choose nothing.
- **Sample.** 24 own tasks × 2 configurations × 2 repeats, and the 20-instance slice × 2 × 1, on Sonnet 5.5 and on Opus 5.5.
- **Descriptive rows**, beside the verdict and never in its place: one per own category; for the slice, the instances whose problem statement contains none of the patched files' repository paths and none of their basenames other than `__init__.py`.
- **Power, said first.** Twenty-four paired tasks cannot show a small solved difference; INCONCLUSIVE is a result, and LOSES is published like PAYS.

## Pre-registered for ADR-162 (Stage 5) — written with the record, before any code, pilot or run

Zy, 2026-10-17: "we need conclusive resutls, go for them"; then "One run, A/B/P", "Sonnet and Opus", "Looks every 100"; after the two challenges, "Verified 2+ hunks (191)", "Prune other projects' unused images", "Amend it before Stage 5". Registered in ADR-162's first commit:

- **The bar is ADR-156's** with two changes for this stage alone. A look reads 99% intervals (1 − 0.05/5, Bonferroni over five looks) in place of 95%. The solved interval is Tango's score interval for a paired difference, which does not collapse when no instance is discordant (the percentile bootstrap read [0, 0] there and could close PAYS on a true 5-point loss with probability 12.9% at 40 instances); cost keeps the percentile bootstrap. The control is nominal and per comparison, and the four verdicts are four claims, not one family at 5%. One verdict per model and comparison: B against A (mrw), P against A (the quality-harness plugin, the same rule with P in B's place).
- **The pool:** SWE-bench Verified at revision `78f471bf655a3137b2e8a75af1501690ec009ec3`, every instance whose gold patch has 2 or more hunk headers, except the 40 that `bench/swe-bench/selection.json` and `selection-adr-160.json` selected: 191, ordered by `sha256("adr-162:" + id)` (`bench swebench-select --salt adr-162`, which appends the colon). Descriptive row: the instances with 5 or more hunks (31).
- **Blocks and looks:** blocks 1 to 4 are instances 40(K−1)+1 to 40K, block 5 is 161 to 191; a look after each. A look is eligible for a model when every scheduled attempt has a receipt, exclusions are at most 5% per configuration, and at least 95% of the instances run are paired. A comparison closes at the first eligible look where it is PAYS or LOSES, and later attempts of its second configuration are not run or read; a model whose two comparisons are closed runs no more blocks; the stage ends after the fifth look or when no model runs on. An open comparison then is INCONCLUSIVE. Three consecutive start-error exclusions stop the run, resumable.
- **Configurations and the profile:** A as in Stages 3 to 4b; B, A's sibling with the pinned mrw; P, A with the quality-harness plugin loaded with `--plugin-dir` at its latest tag. The Stage 5 profile, in every configuration and every block: skills on, `Skill` offered, one real `node` on PATH, `CODEX_CLI_PATH` at a stub that refuses (no external model), no account-synced skill or plugin; `Agent`, `Task`, `WebFetch` and `WebSearch` offered to none. The canary checks each configuration's skills, plugins, hook sources and markers.
- **Every instruction ends with** the fixed `STATUS:` sentence ADR-162 T2 records. The receipt keeps `status`, `oracle.broke_tests` and `oracle.harness_resolved` (the harness's verdict, kept over the budget); ADR-156's `solved` is unchanged. Reported beside each verdict, never in its place: false completions, under-claims, broke-tests and unreadable claims per configuration.
- **Sample:** both models, three configurations, one repeat, each instance's attempts together with its image pulled once, in bench's seeded order; stage `stage5`, one directory per block; one mrw release, one plugin tag and one pinned CLI for the whole stage.
- **Contamination:** after each block every transcript is scanned for the dataset file, `swe-probe`, `huggingface`, the selection files, and the instance's FAIL_TO_PASS test names except those its own problem statement gives; a hit stops the stage for Zy, and no attempt is replaced, dropped or kept at the executor's discretion.
- **Machine:** `docker image prune -a` before block 1 (images no container uses); a 25 GiB free-disk floor before each pull; costly-runs before each block.
- **Quality-harness ADR-106** is amended in its repository to take these rows, and its pre-registration committed, before the first counted attempt.
- **Power, said first:** PAYS for B against A needs a mean cost saving of 10% or more, which Stage 3's no-floor population (about 6%) cannot reach and the 5+ hunk slice (17% to 21%) did; this pool lies between and is unmeasured. At 191 the 99% solved half-width is about 7 points. P's effect is unmeasured. INCONCLUSIVE is a result.

## From ADR-162

- **A plugin arm with `Agent` or external models allowed** (2026-10-17): ADR-162 keeps `Agent` out of every configuration (ADR-156) and stubs Codex, so the plugin's subagent and review skills run without them. Whether to measure P with them offered to A and P alike, their cost captured, is Zy's call after Stage 5's P against A is read.
- **Other datasets** (2026-10-17): if a comparison stays INCONCLUSIVE at 191 instances, SWE-rebench or SWE-bench Pro would give a larger multi-hunk pool; Zy's call then.

## Pre-registered for ADR-163 (Stage 6, for quality-harness ADR-112) — written with the record, before any code, pilot or run

Zy, 2026-10-18, approved measuring the plugin where its mechanism can work; 2026-10-19: "Draft now, run after". Registered in ADR-163's first commit:

- **What bench provides:** every configuration runs `python`, `python3`, `pytest` and `py.test` through shims inside a per-attempt container of the instance's own image, with no network and `/testbed/.git` replaced by a one-commit repository before the agent starts; one shim command at a time; the agent's change synced in before each command without touching its index; a sync that does not apply fails the command, never the attempt. Host interpreters reached by absolute path, `env -i`, `command -p` or `xcrun` are counted; a command naming `docker`, a pool image or the container stops the stage.
- **The declared check:** one whole runner per pool repository in `bench/swe-bench/checks.json`, with no path or subset arguments, from the repository's own files with a file:line@commit source, never from the dataset; written as `.quality-harness.json` into every arm's tree before the base commit. Its SHA-256, registered 2026-10-23 by ADR-163 T2 S2 before T4's baseline pilot: `7f169124fbdcdc8e5fa118614aeb275122fc7947fdd7034570141c3c93fb71a7` (each repository read at its newest pool base commit and checked at its oldest; a runner that named its suite root is recorded bare, and a difference at the oldest base is noted in the entry — Zy, 2026-10-23); an amendment after that reruns the pilot on unused instances.
- **The arms:** A, P, and W (P plus quality-harness's pre-registered `/quality-harness:work` line). The caps come from ADR-112 D3, set from W's pilot medians, never below 1200 s and 60 turns.
- **The instances:** after ADR-112 D1 passes (read against 1200 s) and before quality-harness pre-registers, one baseline run of the declared check per pool instance on its unmodified tree; the green ones in ADR-162's pool order are the surviving pool (`bench/swe-bench/selection-adr-163.json`), whose digest and count the pre-registration carries; blocks are its 40-instance slices, the last partial; red ones are counted, never named.
- **The stop rule is ADR-112's:** after each block, quality-harness's scorer at its pre-registered blob reads the rows per model and pair; its output is the look; bench runs the open arms next.
- **Pilots first, all after Stage 5 closes:** a baseline pilot with no model on 10 instances outside the pool, listed by rule before it runs, settles ADR-112 D1; then the whole-pool baseline; then, after quality-harness's pre-registration, an agent pilot of 24 attempts at 1200 s and 60 turns, which sets D3's caps from W's medians over both models.
- **Side arms G and C (amendment of 2026-10-21, Decision 9; registered with the amendment, before any side-arm attempt):** each is read against P alone, per model, by `bench side --control P`, paired by task. Cost uses `bench analyze`'s percentile bootstrap and solved uses Tango's score interval, both at 99%, cumulated over every block in which the arm ran. Neither is ever read by ADR-112's scorer, and neither stops or prolongs the stage. Both run at the stage's one frozen plugin tag, named here before T4's agent pilot with C's setting spelling and G's asset sha.
  - **C (`turnEnd: notify`, the continuation off) against P (as shipped, the continuation on):** "the quiet Stop costs less, with solving inside a 10-point non-inferiority margin" holds when the upper bound of cost (C-P)/P is below 0 and the lower bound of solved C-P is above -0.10. Turns and wall time are reported beside it.
  - **G (hooks run by the Go binary) against P (Node):** "Go hooks stay inside a +5% cost margin and a 10-point solving margin of Node" holds when the upper bound of cost (G-P)/P is below +0.05 and the lower bound of solved G-P is above -0.10. Turns and wall time are reported beside it.
  - Neither verdict is read before the arm has at least 60 paired tasks per model, at which the 99% Tango lower bound for all-concordant outcomes is -0.0996. The agent pilot never counts. Below 60 the rows are published as descriptive only.

## From ADR-163

- **Arms P+mrw and P with a batching cue** (2026-10-19): quality-harness ADR-107 T4 asks for them with turns per attempt as the target. ADR-112's stage measures A, P and W only; these need their own pre-registration and a stage after ADR-163's.
- **Hiding the host interpreters from the attempt** (2026-10-19): ADR-163 counts calls to host interpreters by absolute path, `env -i`, `command -p` or `xcrun`. If T4's agent pilot counts any, how to hide them before block 1 is decided with Zy then, and this entry closes.
- **The side reader applies rulings to P only, untested** (2026-10-23): `bench side` applies `rule` to the control's attempts (`internal/bench/side.go`, `if src.config == control {`), since a side arm's attempts live in `side/`, which no ruling names. No T6 test sets a ruling, so a mutant that drops the call or rules the side arm survives. Add a ruled-P fixture to `TestTheSideReaderUsesPAsControlAndTheRegisteredBar` before the first side verdict is read (T5).

## From ADR-175

- **Compaction hooks for Codex and Cursor** (2026-10-24): the `mrw seen --forget` hook is documented for Claude Code only (`docs/agents.md` §8); equivalents for other hosts are deferred (ADR-175: compaction hooks for Codex and Cursor). Arm when a Codex or Cursor user reports a post-compaction unlicensed write, or when either host documents a compaction event a command can hang on.


## Pre-registered for a whole-file re-read guard (`--if-changed sha=X`) — written before the measurement

The idea (memoryd tool-multipathreadwrite/40053273): a read that names the sha it last saw is answered
"unchanged, nothing served" when the whole file still has that sha. It is the only delta-read design the
ledger can carry safely: the ledger is shared by every caller of a checkout, has no session and stores no
text (`internal/seen/seen.go`), so mrw cannot elide a line on its own judgement (rejected: eliding from
the ledger) nor serve a line delta (rejected: needs the old text stored).

**Measure.** `docs/bench/context-study/scan.py` M2, extended: the share of served chars (`ext`) that fall
in one tool call's serve of one file whose every line is a within-epoch re-serve with no write to the file
between — the most such a guard could answer, since it ignores changes made outside the session and
assumes the caller held the sha.

**Bar.** An ADR for the guard is written only if that share is **at least 1.0% of served chars on at
least one host**. Below it on every host, this entry closes with the numbers and the idea is dropped.

**Measured 2026-10-23** (`scan.py` with the per-call grouping Codex asked for on #512 — the first count,
1.35% / 0.95% / 6.14%, grouped by a run of one path and overcounted a call that interleaved files —
two runs, identical counts), share of all served chars, with this run's within-epoch share beside it:

| | Claude Code | Codex | Cursor IDE |
|---|---|---|---|
| whole-file unchanged, within an epoch (the guard's ceiling) | **1.32%** (1,687,016 chars) | 0.86% (198,239) | **6.10%** (8,558,790) |
| within-epoch re-serves, any | 4.03% | 2.41% | 9.87% |

**The bar is met** on Claude Code and Cursor. Next: ADR-169, the guard, for Zy's acceptance. The ceiling
counts every host read, not only reads through mrw, and assumes the caller held the sha; both are the
ADR's to price. ADR-169 was accepted 2026-10-23; its adoption bar is the next entry.

## Pre-registered for ADR-169 (adoption) — written before the release that ships `--if-changed`

Measured once, 14 days after that release's tag, by `docs/bench/context-study/scan.py` at the commit
that wrote this entry (its `M2.ext.guard_*` counts), over the transcripts on this Mac whose sessions
start on or after the tag's date and within 14 days of it — Claude Code, Codex and Cursor IDE.

- **Numerator:** the sum of `B` over `unchanged since sha … — N lines, B bytes not served` lines in that
  cohort: what the guard withheld, read from mrw's own line.
- **Denominator:** the chars mrw served in the cohort — mrw output and `mrw_read` answers only, not the
  hosts' own reads — plus the numerator.
- **Cost, reported beside it and not netted:** the chars of the `--if-changed` / `if_changed` arguments
  typed.
- **Keep** the guard if the share is at least 1.0% on Claude Code or Cursor IDE.
- **Deprecate** it (ADR-169 Rollback: the taught lines go, the flag keeps working, removal waits for a
  major version) if the share is below 1.0% on both, each with at least 1,000,000 mrw-served chars.
- **Inconclusive** on a host with fewer: the window is extended once by 14 days; still inconclusive,
  the numbers go to Zy, who decides.

**Measured 2026-11-17**, eleven days after the reading was due (the cohort is fixed by when a session starts, so
the delay does not change it), with `scan.py` as it was at `e61e2d4b`, the commit that registered the bar. The
scanner has no date filter, so the cohort was handed to it as a directory of links: the sessions whose first
timestamp falls on 2026-10-23 through 2026-11-06 (UTC), v1.74.0's tag date and the 14 days after it.

| Host | Sessions | mrw-served chars | Guard calls | `unchanged` answers | Bytes withheld | Share | Argument chars typed |
|------|----------|------------------|-------------|---------------------|----------------|-------|----------------------|
| Claude Code | 46, with 187 subagent transcripts | 19,918,021 | 27 | 6 | 95 | 0.0005% | 745 |
| Codex | 48 | 859,974 | 0 | 0 | 0 | 0% | 0 |
| Cursor IDE | not measured | | | | | | |

Claude Code is below 1.0% with more than 1,000,000 served chars. Cursor IDE could not be cut to the cohort: its
sessions come from one database, and the registered scanner cannot select them by date. The bar deprecates only
when both hosts are below it, so the numbers go to Zy: measure Cursor IDE with a date filter added to the scanner,
or decide on Claude Code's number alone.

## Findings filed from memoryd (2026-10-21)

- **quality-harness cannot see writes made through mrw (filed 2026-10-02 by quality-harness, open).**
  Its PostToolUse hook appends a `file.written` event, with path and blob, only for its own Write/Edit
  tools. A `mrw write` run from Bash leaves no line, so quality-harness cannot reuse a passing check
  after docs-only edits made with mrw. Measured there 2026-10-02: 14 full checks, 54.5 min; 7 of 13
  re-runs followed mrw docs edits. Their BACKLOG §331 defers that reuse on this. Options they named:
  1. mrw appends one line per applied file to a caller-named JSONL (an env var such as `MRW_EVENT_LOG`);
  2. their hook reads mrw's stable `--json` receipt (ADR-111, docs/receipts.txt), which already exists.

  Open question: whether mrw should know any caller's log. Trigger: quality-harness picks up §331, or
  Zy asks.

## Closed, kept here because a done task's Acceptance fence reads this file

These entries are closed, but the Acceptance fences of done tasks (ADR-037, ADR-052, ADR-058, ADR-075, ADR-099, ADR-100, ADR-101, ADR-102, ADR-105, ADR-106) grep this file for them, and changing a fence would invalidate its recorded verification.

## From ADR-037 (the binary teaches the format it demands)

Classified 2026-09-09 from the review; this heading is the receipt so `adr-debt`
does not report UNRECEIPTED. Nothing here is newly invented — each line names
the older entry or record that still owns it.

## From ADR-051 (foreign plan grammars compile to plan hunks)

- **ast-grep-shaped `--grep`.** Shipped 2026-09-15 as ADR-058. Structural
  find only, and only if it does not become a write-time parser (ADR-048).
  READ path only. Flag `--ast-grep` (MCP `ast_grep`) beside `--grep` shells
  out to the `ast-grep` CLI if present, maps hits to line ranges, and serves
  through existing `read`. Missing binary: exit 2, names `ast-grep`. Apply
  does not change. License is still served lines, not AST nodes. `--grep`
  stays regex; the two may disagree on the same token — that is the feature.
  Rejected: tree-sitter inside apply; replacing regex `--grep`; bundling a
  per-language parser.

## From ADR-052 (echo pad is opt-in; a multi-line replace needs a served line after End)

Filed 2026-09-13 from a Zeus field report that read `internal/apply/apply.go:960`
before proposing, and that dropped two ideas after that read. ADR-052 already
refuses the wrap-tail miss (`end > start` and ledger does not cover `End+1`).
`--check`, `--echo-pad`, `sha=` and the ledger already exist. Nothing below is
new capability.

## From ADR-066 (a plan that cannot commit whole says what it wrote)

- **The ledger after a partial commit** — **Closed** by ADR-102 (`writer.Apply` records a partial commit's written files, 2026-09-30). Only an applied plan records what it
  wrote, so a file a partial commit DID write is refused as "changed since mrw
  last saw it" on the next edit. Loud, not silent; arm if a caller hits it.
- **A probe left behind** — **Closed** by ADR-105 (`left_behind` names it, 2026-09-30) (ADR-086, not observed): when a staging probe's removal fails, the empty
  file stays in the tree while the receipt says NOTHING WRITTEN; the refusal names it, but the
  receipt's written list does not. Say so on the receipt if it is ever observed.
- **A `.mrw-aside-*` left behind.** — **Closed** by ADR-105 (`left_behind` names it, 2026-09-30). When the final aside removal fails after a
  plan that applied, the placeholder stays in the tree (ADR-004 hygiene, not a
  false receipt). Say so on the receipt if it is ever observed. The same holds
  for a staged `.mrw-*` temp file whose removal fails after a staging abort
  (`discard` in `apply.go`). Since ADR-088 both discards are written `_ =` at
  their sites; the Codex review of #259 traced them, and reporting the survivor
  is this entry's work.
## From the v1.25.1 adversarial round (2026-09-25, peer sessions told to break it on purpose)

- **Two writers off one read can both exit 0 with one edit lost.** `scripts/chaos.py` already
  counts this as a known, accepted risk (race suite, "concurrent writes"); the Windows chaos runs
  measured it at 45–53% of racing writers over five full-scale corpora, and it reproduces on
  macOS. The acceptance was recorded before the rate was known: a decision for M.
  **Fixed by ADR-075**, contract §150: a per-checkout write lock is held from apply through the
  ledger update, with the ledger loaded before it under its own lock (`seen.Snapshot`, so never half-saved), so a writer whose file changed while it waited is
  refused, exit 1, "changed since mrw last saw it"; none exits 0 without its edit. `chaos.py`'s race
  suite fails on a lost edit by default. A writer that starts after another finished still writes on
  that writer's whole-file licence (ADR-002, kept by M the same day).
## From ADR-097 (a flag named for a subcommand names the subcommand)

- **`mrw read help` and `mrw read h` print `read`'s help** — **Closed** by ADR-099 T2 (`HideHelpCommand` on read, write and check). (ADR-097 Follow-up, observed 2026-09-29 against
  v1.31.0). urfave appends its `help` command (alias `h`) to every command, and it wins over a
  positional of that name, even after `--`: a file named `help` or `h` is reached only as `./help`. Arm
  on the first caller who names such a file, or with the next record that touches argument dispatch.
## From ADR-100 (every `mrw check --json` refusal is a document)

- **`exit_code` 0 beside `"ran": false` in `check --json`'s receipt** — **Closed** by ADR-101 (a check with no exit status reports -1 in both receipts, 2026-09-30). (ADR-100 Out of Scope). When no
  check could run (no harness, no `go.mod`) the receipt is `{"ran": false, "skipped": …, "exit_code": 0}`
  and mrw exits 2 (probed 2026-09-30). A consumer that reads `exit_code` alone reads a pass. Omitting the
  field when nothing ran changes the receipt shape ADR-054 and ADR-092 pin; arm on the first consumer that
  branches on `exit_code`.

## From ADR-102 (a write that landed is reported and counted as landed)

- **The cleanup errors mrw ignores, and what a failed run leaves behind** — **Closed** by ADR-105 (`left_behind`, atomic state writes, the README failure matrix, 2026-09-30) (ADR-102 Out of Scope; the 2026-09-30
  Codex design review, finding 5). `apply.go` `discard`, `stageFile`'s error paths and `pathop.go`'s aside removal
  drop a failed `os.Remove`, so a `.mrw-*` temp file or aside can remain unreported; state files are written in
  place. Planned as ADR-105 (`~/.claude/plans/ok-create-a-plan-whimsical-newell.md`): a `left_behind` receipt field,
  atomic state writes, a failure matrix.

## From ADR-103 (one checkout, one identity; and the filesystem root is a root)

- **Anchoring file operations to a handle** — **Closed** by ADR-106 (the write path through `os.Root`, and an identity recheck before each commit rename, 2026-09-30) (ADR-103 Out of Scope; the 2026-09-30 Codex design review, finding
  3). `rooted.Resolve` validates a path and returns it; read, stage, commit and path ops reopen it by name, so a
  link swapped in between can redirect them. Planned as ADR-106 (`~/.claude/plans/ok-create-a-plan-whimsical-newell.md`):
  the write path through an `os.Root` handed the resolved path, and a pre-commit identity recheck.

## From ADR-171

- **A one-line answer to a repeated `mrw instructions`** (2026-10-24): when the same state directory sees `mrw instructions` again, print one line instead of 12.9K characters. Deferred: it makes a read-only command depend on state, and ADR-171 Decision 2 removes the reason for the repeat (the header and the trigger say to read the rules once a session). Reopen if a re-measure after ADR-171 still shows repeated full reads.
- **The one-line answer is reconsidered beside ADR-179** (2026-10-27): ADR-179 (d) answers a repeated READ by reference (`--if-served`) and lists this entry in its Out of Scope; `mrw instructions` reads no ledger, so (d) does not reach it. Same trigger as above.

## From ADR-176

- **Exclusive-create collision coverage — closed (2026-10-28):** the release handoff named a deferral that had
  not been entered here. `cmd/mrw/review177179_test.go::TestAKeptPlanCollisionNeverReplacesTheOriginal` now freezes
  time and random bytes, forces the second save onto the first path, and asserts an existing-path refusal and
  byte-identical original. Removing `O_EXCL` must fail this test. No production naming hook or pending deferral remains.

- **Keeping `--create`'s refused standard input** (2026-10-24): ADR-176 keeps a refused standard-input PLAN so the caller reruns it by path. `mrw write --create PATH` reads a file's CONTENT from standard input (ADR-139), not a plan, and a refused one (the path exists, the content is over the limit) drops it the same way. Left out because the rerun there is a new `--create` of the same content, which the caller can pipe again at the cost of one file, not a plan with a line to fix; revisit if a field run shows `--create` content re-sent after a refusal.

## Pre-registered for ADR-177, ADR-178 and ADR-179 — written with the records, before any code

Zy, 2026-10-27: *"yes, go, address these, measure, plan, implement verify, udupate the instrucitons, no counter-arguing, all follow same direction."*

**The baseline** is `docs/bench/output-study/baseline-2026-10-27.json` and `repeat-baseline-2026-10-27.json`: `measure_output.py` and `measure_repeat.py`, as added in the change that wrote this entry, with `--since 2026-09-27T10:11:00Z --until 2026-10-27T10:11:00Z` — every tool result whose transcript line is stamped in that window (129 main-session transcripts, 107 with an mrw call; 100,931,328 characters of tool output).

**The run.** With the same two scripts, unchanged, and `--since T --until T+30d`, T the UTC time of the tag of the release that ships the last of the three records. If the window is extended (below), `--until` moves to T+60d and `--since` stays T: one window, never a rolling one. Counters a later task adds (ADR-179 T2 S2, T8 S2) are reported beside these, never in place of them, and measure over the baseline's window.

**Exposure first.** A bucket is judged only when its window's denominator is at least half the baseline's (e.g. at least 9,538 `mrw read` calls for a `mrw read` share). A bucket below that is inconclusive. The run as a whole is inconclusive if fewer than 50 transcripts in the window hold an mrw call.

**The expected change, per bucket** (a share of all tool output unless it says otherwise; baseline → bar):

| record | bucket (script keys) | baseline | bar |
|---|---|---|---|
| ADR-177 `mrw run` | Bash outputs over 4 KB that are not mrw and not reads (`bash_big_nonread_chars` / ALL) | 1.53% | ≤ 1.0% |
| ADR-177 `mrw run` | commands piped into head/tail per non-mrw Bash call (`bash_piped_head_tail_calls` / `bash_nonmrw_calls`) | 48.1% (11,478 of 23,850) | ≤ 38% |
| ADR-177 `mrw run` | reads of `mrw-runs/` logs (`mrw_runs_log_read_chars` beside `mrw_run_chars`) | 0 | reported, no bar |
| ADR-178 `--json-path` | JSON documents of 1 KB or more (`json_docs_chars` / ALL) | 6.13% | ≤ 5.2% |
| ADR-178 `--json-path` | `--json-path` calls (`mrw_json_path_calls`) | 0 | reported, no bar |
| ADR-179 (a) | long-line excess in `mrw read` (`longlines_saved_mrw read` / `mrw read` chars) | 7.94% | ≤ 4.0% |
| ADR-179 (b) | whole-file reads over 150 lines, completely served blocks, Read + `mrw read` / ALL | 2.70% | ≤ 2.15% (the same 20% cut; the first figures, 4.15% → 3.3%, counted partial reads and batches) |
| ADR-179 (d) | repeated identical mrw content blocks (`repeat_block_chars` / `all`, measure_repeat) | 0.22% | ≤ 0.15% |
| ADR-179 (c) | foldable near-identical runs (`fold_near_saved` / ALL) | 1.13% | ≤ 0.85% |
| ADR-179 (e) | notice lines repeated inside one tool result (`notice_repeat_chars`) | 0.028% | reported, no bar |
| ADR-179 (f) | characters per `mrw write` call (`mrw write` chars / calls), and `--terse` calls (`mrw_write_terse_calls`) | 606 / 0 | ≤ 450 / reported |
| ADR-179 (g) | characters per `mrw read --grep` call (`mrw_read_grep_chars` / `mrw_read_grep_calls`) | 2,176 | reported, no bar |
| ADR-179 (h) | not measured by these scripts; T8 S2's counter | — | reported, no bar |

**The measurement bars, before code, over the baseline's window.** ADR-179 T2 proceeds only if `.go` and `.md` files carry at least 25% of the characters of whole-file reads over 150 lines; ADR-179 T8 proceeds only if whole-line comment runs (`//` and `/* */`) of two or more lines in `.go` blocks of `mrw read` output are at least 1.0% of `mrw read` characters. Below either bar the task stops and the numbers go to Zy.

**What each outcome does.**
- A bucket at or past its bar: the part is kept and its taught lines stay.
- A bucket that moved less than half the way from baseline to bar: the part is reported to Zy as not adopted, with its taught lines put to Zy for removal from `mrw instructions` and `mrw skill`. Nothing is removed on this alone.
- **Inconclusive** (exposure, above): the window is extended once to 60 days; still inconclusive, the numbers go to Zy.
- **ADR-179 (d) is also judged on cost:** `reference_chars` (and `same_as_served_chars`) against `reference_stands_for_chars`, the characters of the blocks the references stood for (measure_repeat ties each reference to the block its session last served for that path and sha; `reference_unmatched_count` counts those with none); a reference that costs more than a third of what it replaced is reported. (f)'s default question is answered here too: if `--terse` appears in at least 20% of `mrw write` calls and no failure-report complaint is filed, the terse receipt as the default goes to Zy as a record.
  **Counter correction, 2026-10-28:** the whole-last-block attribution above overcredits a subset reference.
  Use the union of full numbered lines previously served at that path and SHA, and count only the reference's
  spans (number prefix and newline included). A reference with any unknown or column-cut line is unmatched,
  credited with zero replaced characters. The one-third bar, exposure and fixed window are unchanged;
  the reference-free registered baseline artifacts remain the original observations.

**What would make this impossible to fail:** a window in which nobody uses mrw, or a bucket with no exposure. The exposure rule makes both inconclusive rather than a pass; a workload shift (more test runs, fewer reads) moves the shares for reasons unrelated to these records, which is why each part is judged against its own bucket and none against the total.

## From ADR-177

- **A `run` tool in the opencode plugin** (2026-10-27): the plugin offers one tool per subcommand (`cmd/opencode/mrw-plugin/src/index.ts:242-271`); `mrw run` is not added there with ADR-177. Arm when an opencode user asks, or when the plugin is next extended (ADR-177: a `run` tool in the opencode plugin).
- **A size cap on one `mrw run` log** (2026-10-27): no cap is decided; a command can fill the state home's disk. Arm when a user reports a run log over 1 GiB, or a full disk traced to `mrw-runs/` (ADR-177: a size cap on one run's log).

## From ADR-178

- **`*` and `..` in a projection** (2026-10-27): `--json-path` takes ADR-155's grammar, one value per expression. Arm when a caller asks for `$.tasks[*].status`-shaped reads, the quality-harness `task-state --json` loop first (ADR-178: `*` and `..` in a projection).
- **JSON Lines, one projection per line** (2026-10-27): a file of several JSON values is `NOT JSON` today. Arm when the re-measure shows JSONL reads through mrw (ADR-178: JSON Lines).
- **`json_path` on `mrw_read`** (2026-10-27): CLI only, since the MCP tools are off by default (ADR-170). Arm when a shell-less host asks (ADR-178: `json_path` on `mrw_read`).

## From ADR-179

- **`--outline` and `--no-comments` beyond Go (and Markdown for outline)** (2026-10-27): other languages would go through ast-grep rules, a configuration surface. Arm when ADR-179 T2's or T8's measurement shows another language over the bar its task names (ADR-179: other languages).
- **The new read flags and `--terse` on `mrw_read` and `mrw_write`** (2026-10-27): CLI only. Arm when a shell-less host asks (ADR-179: these flags on the MCP tools).
- **`TestAnExponentIsReducedExactlyAndInLinearTime` fails under a loaded full suite** (2026-10-28): at the v1.77.0 release, `go test ./...` on `a508f6a2` failed twice locally at load 15-21 on 10 cores, only this test (`internal/mcp/surface128_test.go:257`), with 1M-to-4M ratios 6.4/7.1/7.2 and 3.7/9.5/9.9 in one run; it passed alone three times at load 21, a third full run passed, and CI passed. The noise guard (skip when ratios disagree threefold) did not fire on the first run. Arm when it fails again in a full run on a tree that does not touch `internal/mcp` (no ADR; found at the v1.77.0 release).
- **Two more timing bounds failed once under load and passed alone** (2026-11-15, the v1.87.0 release):
  `TestTheRulesHookHangInMatchingStillExitsZero` (`cmd/mrw/leftovers_stress_test.go`) took 2.87 s against its 2.5 s
  bound in a local `go test ./...` at load 14-16 on 10 cores, then passed alone three times and in the next full run;
  `TestShimCallsTakeTurnsAndNeverTouchTheIndex` (`internal/bench/container_test.go`) failed CI's `race` job once on
  #645 and passed when the job ran again. Neither change touched the hook or the bench shim. Arm, for either one, when
  it fails again in a full run (no ADR; found at the v1.87.0 release).

## From ADR-184

- **Whether the core arm now costs less (deferred from ADR-184) — done 2026-10-31.** Runs 3, 4 and 5
  of `docs/bench/observability/CORE-RESULTS.md`, each registered before its first call: with
  ADR-184's core no core cell fetched the full guide, and over four rounds against v1.80.0 the cost
  difference was "no cost result" (#579). A difference under about $0.03 per five jobs is not ruled out.
- **`docs/agents.md`'s core-first advice (deferred from ADR-184) — done 2026-10-31.** Kept, as
  Amendment 3 decided before the data, and it now says it was measured cost-neutral (#579).

## From ADR-189

- **The measurement against native (deferred from ADR-189)** (2026-11-01): a grouped run, native against
  MRW, on the release that carries ADR-189 T1, its predictions registered first as runs 6-8 were. It
  answers the record's "what would make this wrong": whether a narrower gutter costs refused or
  misaddressed writes. Running it is Zy's call (a paid run).

## From ADR-190 and ADR-191

- **apply_patch's `-` lines as a quote (deferred from ADR-190)** (2026-11-02): an apply_patch hunk interleaves the
  lines it replaces with context lines, so "every line it replaces is quoted" needs its own rule before it can
  license. Pick it up if SEARCH/REPLACE proves out.
- **The measurement against native (deferred from ADR-190 and ADR-191)** (2026-11-02): a grouped run, native
  against MRW, on the release that carries both records' T1, with predictions registered first. It must include
  a compacting arm, since the 90 post-compaction re-reads that motivate ADR-190 come from small-context runs. Zy's
  call: it is a paid run.
  The grouped run was run 9 (docs/bench/observability/HOOK-RESULTS.md): the agent never used the host Read, so the
  hook went unexercised. ADR-192 takes ADR-191's half to SWE-bench; ADR-190's compacting half stays here.

## From ADR-192

- **Rule 1 of mrw's guide (deferred from ADR-192)** (2026-11-03): `internal/guide/guide.go` tells agents to read with
  mrw, which kept the host Read and its hook unused in run 9. Change it only if ADR-192's H against B PAYS on a
  model, through its own record.
- **Configuration N, B plus the Read with no hook (deferred from ADR-192)** (2026-11-03): separates the hook from the
  Read that H bundles. Run it only if H against B PAYS; about 13 more hours at Stage 5's pace.

## From ADR-193

ADR-193's pre-registration is its Decisions 4 and 5 (the counting rule, the 18 instances, the thresholds and the
verdict), written with the record on 2026-11-03, before any code or run.

- **Codex steering toward `--format=apply_patch` (deferred from ADR-193)** (2026-11-03): the Codex analogue of S. Bench
  drives Claude Code only, so nothing here can measure it, and nothing in this repository records what environment
  Codex sets. Pick it up when a Codex harness exists, with its own pre-registration.
- **A native JSON `str_replace` front end (deferred from ADR-193)** (2026-11-03): `{path, old_str, new_str}`, the
  syntax Claude was trained on, over ADR-190's quote licence. Consider it if ADR-193's pilot says SHIP.
- **Hashline-style per-line hashes in reads and edits (deferred from ADR-193)** (2026-11-03): an edit addressed by a
  short hash of the line it replaces. Not measured; needs its own record.
- **A safety and long-session benchmark (deferred from ADR-193)** (2026-11-03): what the guarantee layer prevents
  (silent mis-edits, partial writes, edits after compaction) over long sessions, which SWE-bench's short attempts do
  not exercise. Its own record.
- **`mrw instructions --core --host claude` (deferred from ADR-193)** (2026-11-03): Zy's surface decision ships only
  the measured full form on SHIP. The core form needs its own measurement, against B on `--core`, and must settle its
  clash with the core's rule 2 ("writing a line mrw never served you is refused") first.
- **Wiring the paragraph into the triggers and the skill (deferred from ADR-193)** (2026-11-03): after a SHIP, whether
  the standing trigger (`docs/agents.md` §1), `mrw skill` and `.claude/skills/mrw/SKILL.md`, BESTPRACTICES.md and the
  owner's global instructions point Claude hosts at `mrw instructions --host claude`. Zy's decision; ADR-193 T5 does
  not touch them.
- **A larger confirmation run (deferred from ADR-193)** (2026-11-03): after a mixed pilot, or before any README claim
  from a SHIP, run S against B on more instances (the 20 of `selection-adr-160.json`, or a pool), with its own bar.
- **A reworded paragraph, measured again (from ADR-193 T4)** (2026-11-04): the pilot said NO SHIP
  (`docs/bench/stage-8/RESULTS.md`). 15 of Sonnet S's 17 refused calls were `search_replace: no hunks`, in 8 of 18
  attempts: the agent passed the file it edited as `FILE` and the document on standard input, which "apply it with mrw
  write --format=search_replace FILE" allows. A paragraph naming FILE as the document is a new paragraph, so a new
  pilot with its own pre-registration (about $9 at Stage 8's prices); the route to SHIP is (b)(i) alone, since a block
  carries the old lines and output per attempt rose 25–26% on both models. Zy's call.
- **A SEARCH/REPLACE refusal that says the input has no marker (from ADR-193 T4)** (2026-11-04): `mrw write
  --format=search_replace F` on a file with no `<<<<<<< SEARCH` line refuses with `search_replace: no hunks`, which
  does not say that F holds no marker, nor that F looks like the file to edit rather than the document. A bounded change
  to the refusal text, with a contract row; it does not depend on a SHIP. Done: #616, shipped in v1.84.0.

## From ADR-194 (a write licenses the lines the caller saw and the lines it wrote)

- **The replay that prices the narrow licence (ADR-194 T1). PRE-REGISTERED 2026-11-04, before
  `scripts/licence194_replay.py` exists** (`.claude/rules/adr.md`; amended the same day, before any run, from two
  challenges).
  - *Corpus.* Every `*.transcript.jsonl` of the Stage 8 pilot, in the directory `docs/bench/stage-8/RESULTS.md`'s
    `transcripts:` line names (both cells B and S, both models; Claude Code 2.1.317, mrw v1.83.0; their only tools
    were Bash and Glob, so every licence went through `mrw`). Pinned by a manifest of each file's name and sha256 of
    its content, committed with the result.
  - *Replay.* Per attempt, in transcript order, from each `mrw` Bash call and its result. Historical: every write
    that landed is applied as it landed, so line numbers follow what happened on disk; each hunk is judged on its own,
    and none is replayed as if an earlier one had been refused.
  - *Licence sources.* A read licenses the `@@ A-B` spans it printed under a file's `==>` header; a read that printed
    the whole file licenses it whole. A read under `--quiet`, `--max-cols` (or `MRW_MAX_COLS`), `--fold`,
    `--no-comments`, `--if-changed` or `--if-served`, a read piped into another command (`mrw read … | sed`, `| head`), and a read whose printed lines end before the last `@@` span it headed, make its files UNCERTAIN, since the transcript cannot show what mrw recorded. A write's own body lines are licensed
    as ADR-194 Decisions 1-3 say; a `create` hunk makes the file whole.
  - *Counts.* W = hunks of writes that printed `applied`, path ops (unlink, rename) included, each placed by the
    address its `ok` row prints. U = hunks of W the replay cannot place (an address it cannot resolve, a receipt it
    cannot parse) or that fall on an UNCERTAIN file; a file stays UNCERTAIN from that hunk or read until a whole read
    or a `create` of it. R = hunks of W not in U that ADR-194 would refuse: a line hunk with a line it addresses (for a
    multi-line replace, also the line after, ADR-052) outside the file's replayed licence, in a file that no `create`
    made and no read served whole since its last write; a path op on a file not wholly licensed. Not counted in R,
    because they license themselves: a SEARCH/REPLACE hunk's quoted lines (ADR-190; only its line after can count), a
    `--sub` or `--rewrite` hunk (ADR-161), the addressed lines of a hunk of a `--force` write (its line after, for a multi-line replace, still counts: ADR-052 holds under `--force`, `internal/apply/apply.go:1880-1889`).
  - *Verdict*, the first rule that applies: INCONCLUSIVE if W < 50 or U > W/5; STOP if R > W/20 (T2 does not start
    until Zy reads the numbers); GO if R + U <= W/20; otherwise INCONCLUSIVE. GO says: on this corpus, the rule would
    refuse at most 1 landed hunk in 20 even if every hunk the replay could not place were refused. It says nothing about
    hosts with their own Read tool (ADR-191), which this corpus has none of.
  - *Reported beside the verdict*, not part of it: W, R and U by model and cell, and each R and U hunk's attempt,
    file, line and reason.
  - The script, its synthetic tests, the manifest and the output (`docs/bench/licence194/`) are committed with the
    verdict; this criterion is not edited after the first run.
- **The narrow licence on a paid run (deferred from ADR-194)** (2026-11-04): the first paid benchmark on a release that
  carries ADR-194 T2 counts, per model and cell, the refusals whose reason carries its clause (a write does not license
  the whole file), beside the run's own refusal rate. Pre-registered with that run, not here.

## From ADR-195 (`--create` refuses empty standard input)

- **`body=@path` naming an empty file (deferred from ADR-195)** (2026-11-04): AGENTS.md §2 said an empty body file
  is `body=0`, so a producer that failed before writing the body file made an empty create under a clean receipt,
  the failure ADR-195 refuses for `--create`. The caller names the file and can inspect it, which is why ADR-195
  left it out. Since ADR-207 (2026-11-20) a delete refuses an empty `body=@` file; the create half stays open and
  continues under "An empty create from a `body=@` file" in the ADR-207 section below, which is the one to act on.

## From ADR-197 (an anchor miss names the lines that hold the anchor)

- **The 30-day reading (pre-registered 2026-11-15, before any code):** 30 days after the release that ships ADR-197
  (v1.87.0, tagged 2026-11-15, so the reading is due 2026-12-15), run
  `python3 -I docs/bench/anchor-miss-study/scan.py --since 2026-11-15`. The clause is kept if fewer than half
  of the anchor misses are followed by a read (104 of 140 on 2026-11-15, all transcripts to that date); at half or more
  it goes back to Zy. The share is an upper bound: some of those reads the guard requires anyway (ADR-002, ADR-052).
- **A failed check says whether its output names a line the write changed (withdrawn from ADR-197's first draft)**
  (2026-11-15): 49 failed-check results in 116 transcripts, 26 followed by a read; the count cannot tell
  `write --check` from `mrw check`. What a record needs first, from the two challenges: the lines a write produced
  are `newSpan`, unexported, and `FileResult.Spans` is filled only for a quote-licensed file (`apply.go:69, 724-730`),
  the carry ADR-194 T2 (blocked) owns; `go test` prints bare file names for `t.Errorf`, root-relative paths for
  compile errors and absolute ones for panics (measured, go 1.27.4), and 212 of this repository's 576 `_test.go` files
  share a name with another, so a rule for bare names has to be chosen and its yield measured on real logs
  (`-fullpath` exists); a file the check changed (ADR-112 drift) gets no attribution; where the points fall in
  `mrw_write`'s elision order; a renamed file and a delete-only hunk; `write --then` steps, which do run on written
  lines.
- **`expected removal differs` names where the expected text is (deferred from ADR-197)** (2026-11-15): the anchor
  miss's twin for a delete's expected body (`apply.go:1942`). Not counted in any scan yet; count it first.
- **A SEARCH or old side that matched nothing, or several times (deferred from ADR-197)** (2026-11-15): seven
  matched-nothing results in 116 transcripts, each followed by a read; the matched-N-times refusals name no lines
  (`searchreplace.go:134`, `applypatch.go:259`) while the native pattern refusal does. Its own record if the count
  grows; ADR-193 leads Claude with search_replace.
- **Undo a write whose check failed (deferred from ADR-197). CLOSED 2026-11-19 by E6 below: STOP** (2026-11-15): before any record, count how often a caller
  reverts by hand after exit 3. ADR-080 and ADR-187 keep the write; turnpack undoes it by default. Counted for any landed write, not only exit 3: 9 near reverts found in 9,686 landed writes outside this repository, where the bar needed 49.

## Post-v1.77.1 cleanup and decisions (2026-10-28)

Zy asked to fix and clean up the reproducible issues, re-examine the open work,
then decide what to complete. This is the current disposition; it does not
change an exit code, a trust boundary, or any registered measurement window.

- **Forwarding fixture isolation (fixed):** `internal/bench/container_test.go`
  now establishes `LC_ALL=C` and an empty `DJANGO_SETTINGS_MODULE` before its
  baseline snapshot. The existing focused test failed with both inherited
  target values and passes after the fix. No forwarding implementation changed.
- **Held-pipe fixture startup (fixed):** PR #543's race job failed because its
  300 ms cancellation preceded the Perl child's PID file. The fixture now waits
  for the escaped child to be ready before cancellation. A one-second startup
  delay reproduces the old failure and passes after the fix; setting
  `Cmd.WaitDelay=0` still fails the bound assertion. ADR-072 T4 and ADR-095 T2
  acceptance fences and test locks were refreshed, preserving their assertions.
- **Kept-plan lock through a Windows junction (test added):**
  `cmd/mrw/refused176_windows_test.go::TestStateHomesSharingAKeptDirectoryThroughAJunctionUseOneLock`
  exercises two state homes sharing the kept directory with `mklink /J`,
  reusing the existing process/lock rig. Junction creation fails the test rather
  than skipping it. A Windows cross-compile is not execution evidence; Windows
  CI must run it. The existing privilege-dependent symlink case remains.
- **Published Windows executable (still needs Windows access):** run the pending
  randomized/session checks against the published v1.77.1 asset. Source CI and
  a matching asset checksum do not close this item.
- **Issue #537 (closed):** PR #539 (`b3cc604c`) shipped the repeated-BOM fix in
  v1.77.0. Replayed the two-leading-BOM byte stream against installed v1.77.1:
  exit 0, changed bytes correct, count notice present. The GitHub issue is now
  closed; this is not a claim that an offline PowerShell session was run.
- **ADR-164 T3 dependency marker (cleared):** PR #460 merged at
  `7f433438bc7f579baccd6295d4311876bf3c9990`, an ancestor of main. Its
  obsolete `Blocked-on` field is removed.
- **ADR-173 (decision before implementation):** the draft and task are preserved
  in `4f2e05af^3:docs/adr/ADR-173-a-callers-own-line-cap-is-not-an-incomplete-read.md`
  and `docs/adr/ADR-173/tasks/`. It proposes exit 0 when only the caller's
  `--max-lines` withheld content, retaining licensing and receipt meanings.
  Rebase the design against ADR-179's `--max-matches` and existing
  `--max-chars` before deciding the next release's budget/exit-code policy.
  Recover only these files; the stash also contains already-shipped work.
- **ADR-174 (draft needs revision):** the same stash holds
  `docs/adr/ADR-174-then-sh-runs-only-when-enabled.md` and its task.
  Gating `--then-sh` alone no longer supports its claim that blanket permission
  for mrw excludes arbitrary shell: released `mrw run` also runs shell.
  Decide a coherent host-permission boundary before implementing the opt-in.
- **`mrw seen --changed-outside` (measure before a record):** the proposal is
  advisory reporting of git-visible changes whose current SHA is not a
  ledger-written SHA, not blocking shell commands. The motivating peer counted
  two accidental `sed -i` writes, about five deliberate restores, and three
  removals in one session. That is a lead, not an adoption measurement.
  Existing copy/context scanners classify known write bodies; they do not prove
  all shell writes or distinguish legitimate tool outputs from violations.
  Define the observable cohort and audit ambiguous/tool-generated writes before
  choosing whether to build this report.
- **`go install` version stamp (decision before implementation):** local
  `versionString` reads VCS settings but ignores module-version metadata.
  Decide whether a module-installed build should use that metadata while an
  explicit linker stamp remains authoritative; preserve local `dev` builds
  and the honest no-revision fallback.
- **Existing PR completion (2026-10-28):** #543 merged at `32addb78` after
  refresh onto the held-pipe test fix; plugin, static, Go, race, contract and CI
  checks passed. #523's knip 6.43.0 fence fix and analyser self-test are prepared,
  but Zy retained ADR-147's two-week waiting period: do not merge before
  2026-11-07 08:32:43 UTC (npm publication: 2026-10-24). #528 merged at
  `3508dcb8`; Actions run 40718218358 published v1.77.1 to tap commit
  `1ec84f0ac89658644b9f2e72059c7be75a82bca3`. Exact served bytes and all four
  OS/CPU manifest pairs were verified; ADR-172 T1's integration sign-off is complete.
- **Historical receipt routing (reader finding, not recertified):**
  `work-next` 3.8.59 reports historical done tasks as needing verification.
  For ADR-026 T4, current green receipt rows exist and `adr-lint` passes,
  while `adr-next` reads the word `refuse` inside a positive human sign-off as
  a stop. Keep that reproducer for the harness owner; do not manufacture new
  red/green history or mass-relock old records to silence the route.

The exponent timing-test entry above retains its recurrence trigger. ADR-169's
14-day adoption reading was due 2026-11-06 and was measured on 2026-11-17: the numbers
are under "Pre-registered for ADR-169 (adoption)" above, and the verdict is with Zy.
ADR-177–179's first 30-day window ends 2026-11-27, anchored to v1.77.0, and v1.77.1
does not reset either window. ADR-197's 30-day reading is due 2026-12-15, anchored to v1.87.0.

## From ADR-198 (a refusal reason spells a plan's path as its row does)

- **`rooted`'s identity error keeps the platform's spelling — closed as a boundary** (Zy, 2026-11-15, accepted with the
  ADR-198 amendment): `mrw cannot read the file identity of P` (`internal/rooted/hardlink.go:38`) reaches a write's
  reason through `apply.go:591` with `P` as Windows spells it. The path stands inside the sentence, which Decision 6's
  start-of-text rule does not reach, and `rooted` serves the read side too, whose refusals no record has converted.
  Read from the code, not measured on Windows. Nothing to build.
- **`mrw skill --dir`'s refusal keeps the platform's spelling — closed as a boundary** (Zy, 2026-11-15: *"agree"*):
  measured 2026-11-15 on Windows 11 at d6526b90, `mrw skill --dir skills` over a hand-written file prints
  `skills\mrw\SKILL.md was not written by …`. The path is relative to the working directory and starts with the
  directory as typed; ADR-198's Out of Scope now lists it as permanent. Nothing to build.
- **A stopped commit's raw error mixes spellings on Windows — taken by ADR-198 T2** (read from the code by the
  go-reviewer pass on #643, not measured): the error begins with the file as the platform spells it (`apply.go:1021,
  1177`, `pathop.go:439`) and after ADR-198 holds `/` paths behind it. `mrw_write`'s `error:` line
  (`internal/mcp/tools.go:1191`) and a CLI `--json` refusal (`cmd/mrw/main.go:1974`) printed it raw; the plain exit-2
  line converts its start. Converting the start in the engine would make `exitTwoLine` print the path twice, so T2
  converts it on those two surfaces (Decision 7).

## From ADR-199 (a path below something that is not a directory is refused on its hunk)

- **A prefix the same plan writes as a file** (measured 2026-11-15, macOS, `dev (0d49d6e)`): `create d/n.txt` beside
  `create d/n.txt/x` exits 2, `d/n.txt appeared before commit`, nothing written. ADR-199 judges the tree as it is
  when the plan is judged, where that prefix does not exist; `nestedPath` (`internal/apply/pathop.go:181-192`) refuses
  nesting only between rename destinations and written files. The fix is the same nesting rule for every file a plan
  makes. ADR-198 T2's test uses this plan to reach a stopped write, so the two are changed together.
- **A path below a link that does not lead to a directory** (measured 2026-11-15, macOS, `dev (0d49d6e)`): `create d/dl/x`,
  `d/dl` a link to nothing, exits 2 at staging, `mkdirat d/dl: file exists`; below a link to a file or a link loop,
  exit 2 with one line and no receipt; a rename to a destination under a link to nothing is refused at staging, exit 1,
  in ADR-106's words. Two levels below a link to nothing (`e/dl/a/b/c.txt`) the write applies and makes the link's
  target, which ADR-106 says a rename will not do. ADR-199 leaves all of these: two builds that judged a link refused a
  plan that applies today (`create newdir/y.txt` beside `create d/ln/x.txt`, `d/ln` a link to `../newdir`; on Windows
  also the two-level form, where "path not found" reads as "not a directory"), and one judged a link out of the root by
  what lay outside. A rule needs to follow the link itself, know which directories the plan makes, and stay in the root.

## From ADR-117 (mrw_read takes max_lines, stat and files_from)

- **`mrw_read` does not say that a `files_from` list began with a byte order mark (deferred from ADR-117 T2)**
  (2026-11-17): the mark is dropped on both surfaces, but only the CLI says so, on standard error. An MCP
  caller has no standard error and the server's log is not the caller's, so the note would be a line in
  the answer. Arm when an MCP caller meets a list with the mark and is misled by the silence.

## Pre-registered for four ideas from the 2026-11-18 research reading — written before any run over real transcripts

Source: memoryd craft/34fd8f89 (papers read 2026-11-18). Zy, 2026-11-18: *"Ok go, build experiments"*. Each
idea gets a measurement and a bar here before `docs/bench/effect-study/scan.py` is run on anything but its
synthetic fixtures. The scanner prints aggregates only. No bar below is met by building anything: a met bar
earns a draft record for Zy, a missed one closes its entry with the numbers.

Corpus for E1 to E4: the Claude Code transcripts on one Mac, top-level and subagent, counted by each entry's
own timestamp. Token figures called "recorded" are the transcripts' `usage` fields, once per message id;
"priced" weights them input 1, output 5, cache write 1.25 (5-minute) and 2 (1-hour), cache read 0.1, which
is an assumption about the price ratios and is printed beside the raw classes.

**E1. Is the lever turns, not bytes?** (arXiv 2607.12161: cache traffic about 80% of billed cost.)
*Measure.* The share of priced cost in each token class; and, per request, the number of file sites acted
on: specs in an `mrw read`, hunks in a plan given to `mrw write`, and `Read`/`Edit`/`Write` calls in one
assistant message. *Bar.* `scripts/measure.sh` gains a requests column, and `docs/measure.md` says bytes
are the smaller part, only if cache write plus cache read is **at least 60% of priced cost**. Below it the
entry closes. Transcripts carry no success label: cost per solved task is what the stage runs under
`docs/bench/` measure, and this entry does not replace them. Sites per request are observational.

**E2. A short content tag beside each line number, usable as a plan address** (hashline; no independent
replication found). *Measure.* (a) Over this repository's tracked text files, the share of lines whose
2-hex-digit tag equals the tag of the line above or below, split into identical lines, which no tag or
anchor can tell apart, and different lines, which is the tag's own failure. (b) In transcripts: plan hunks
typed, the share that are a single-line `replace` with no `anchor=`, the characters typed inside
`anchor="…"`, and refusals that are an anchor miss. A file that drifted is already refused by its sha, so
only mis-addressing in an unchanged file is the tag's to catch. *Bar.* A record is drafted only if the
different-line neighbour collision is **at most 1.0%** AND one of: anchor text is **at least 1.0% of
recorded output tokens** (chars/4), or anchor misses are **at least 1.0% of anchored hunks** while
unanchored single-line replaces are **at least 20% of hunks**.

**E3. Do the working rules slip after a compaction?** (arXiv 2610.31778.) *Measure.* In each session that
used `mrw write` before a compaction, the share of file-changing calls that are the host's own `Edit`,
`Write` or `MultiEdit` in the 30 file-changing calls before the compaction and the 30 after, paired per
compaction. Read-before-write refusals are not counted: the `--forget` hook causes them by design. *Bar.*
`docs/agents.md` §8 gains "print `mrw instructions --core` after a compaction" only if the after share
exceeds the before share by **at least 5 percentage points**, pooled over **at least 20** compactions with
five or more file-changing calls on each side. The instructions file is reloaded after a compaction here,
so a small effect is the expected result.

**E4. Does a file-wide licence cost re-reads when someone else writes?** Probed on v1.88.0: a change made
outside mrw to line 55 refuses a write to line 5 of the same file, read earlier, until it is read again.
*Measure.* Refusals that say `changed since mrw last saw it`, split by what the same session did to that
path since its last mrw read or write of it: its own `Edit`/`Write`; its own shell command that rewrites
files (a formatter, `git checkout`/`stash`/`pull`/`merge`/`rebase`, `sed -i`); or nothing found, which is
another writer or a cause the transcript does not show. *Bar.* A record for a licence that survives on
unchanged lines is drafted only if the "nothing found" refusals are **at least 0.5% of `mrw write` calls**.

**Measured 2026-11-18** (`docs/bench/effect-study/`, 942 transcripts with an entry before
2026-11-18T10:00:00Z, 97,605 requests, 15,422 shell calls that run `mrw write`; two runs, identical
counts; the bars above were pushed as ee6fd224 before the first run). These are the numbers of the
scanner as corrected after two Codex reviews of #656, the first of which found the first run counted `mrw read --grep
write` as a write, measured E2's collisions per pair where the bar says per line, and cut E3's windows
at a neighbouring compaction, which the bar does not. No bar moved; no verdict changed.

| | measured | bar | |
|---|---|---|---|
| E1 cache write + read, share of priced cost | 92.2% | at least 60% | **met** |
| E2 lines with the same 2-hex tag as a different neighbour | 0.65% | at most 1.0% | met |
| E2 anchor text, share of output tokens | 0.16% | at least 1.0% | missed |
| E2 anchor-miss lines per anchored hunk typed; bare single-line replaces per hunk typed | 2.23%; 22.3% | at least 1.0%; at least 20% | **met** |
| E3 host edit share before / after a compaction (167 pairs) | 5.31% / 5.90% | +5 points | **missed** |
| E4 refusals with no cause found, per `mrw write` call | 0.08% (12) | at least 0.5% | **missed** |

- **E1 is met.** Done 2026-11-18: `scripts/measure.sh` prints "requests if batched" rows beside its calls rows, and `docs/measure.md` says what the two ends are and quotes this reading with its limits.
  The share says where the cost sits, not which of requests and bytes moves it; neither was varied.
- **E2 is met on its second arm.** Drafted as ADR-200 (Proposed), which measures before it builds; its two challenges turned it from a line tag to the stale number. The
  2.23% is a ratio of result lines to hunks typed, not a refusal rate, and the 22.3% is exposure, not a
  measured rate of wrong single-line replaces; the record has to price both.
- **E3 closes.** The host's edit tools gain six tenths of a point after a compaction on this corpus.
- **E4 closes.** Even counting every such refusal that did not follow the session's own `Edit` of the
  path, 51 or 0.33% of write calls, the bar is not reached.

## Pre-registered for ADR-200 (a line number alone does not say which line a replace means) — written before the scanner is changed

ADR-200 is the draft record E2 earned above. It builds nothing until this is read.

**Amended 2026-11-18, before any run.** The first version of this entry (pushed as 7511e669) registered
one ratio, anchor misses on single-line addresses over anchored single-line replaces. Two challenges of
the draft showed that its two counts were different populations, and that it did not observe the failure
that matters: a number carried across the session's own write, which lands on the shifted line (reproduced
on v1.88.0, in the record's Context). The scanner had not been changed and nothing had been run by this
session. One challenger disclosed a raw `rg` over the transcripts, with no de-duplication or window, whose
output it did not report; the measures below were written without it.

**M1, the stale number** (ADR-200 T1). Hunks with a numeric address sent to a file after the session's
own mrw write moved that file's numbers at or above the address, with no read of the addressed line
between. Where both the line that had the number and the line that has it now were served, and the hunk
has a body: **stale** when the body's first line resembles the first by a `difflib` ratio at least 0.2
above the second, **renumbered** in the reverse case, **unclassified** otherwise.
*Bar.* M1 is met when stale hunks are **at least 10** and **at least 2.0% of the classified after-shift
hunks**, in the run without this repository's sessions. Fewer than 100 classified hunks is "insufficient",
not a miss.

**M2, the wrong number in a served range.** Single-line `replace` attempts carrying `anchor=`, typed
inline and joined to their own result row by path, address and plan line: the share refused for the
anchor, split by the refusal's ending (on another line, on no line, the quoting case).
*Bar.* M2 is met when refusals that name the anchor **on another line** are **at least 1.0% of joined
attempts**, on **at least 200** joined attempts, in the run without this repository's sessions. Fewer than
200 is "insufficient", not a miss. This is a rate among callers that chose to anchor.

**What each outcome does** is ADR-200's Decision 3: M1 met, the receipt says where the numbers moved
and a hunk at a moved number is refused once; M2 alone met, a second record chooses among a required
anchor, a tag and a receipt quote; neither met, the record is withdrawn with the numbers; either
"insufficient", the record waits and says so.

**Deferred from ADR-200**, each with what it waits for:
- A guard on `insert-after`, `insert-before` and `from=` addresses: waits for M1's count by op.
- The choice among anchor, tag and receipt quote: waits for M2's split.
- Tags over `mrw_read` and its checkpoints: wait for a record that chooses the tag.
- Any change to `internal/read`, `internal/plan`, `internal/apply` or `internal/seen` for ADR-200: waits
  for T1's reading and Zy's acceptance.

**Amended again 2026-11-18, before any run, and this replaces M1, M2 and "What each outcome does" above.**
Zy, asked to choose among three ways on for ADR-200, answered *"make improvement to ours solution. Make it
best"*; this session reads that as the guard, and says so in the record. A second Codex xhigh challenge had
shown that M1's `difflib` label is unreliable (the record's own reproduction comes out unclassified), that
M2's join key is absent on `ok` rows, and that "refused once" was not a contract. The scanner had still not
been changed and nothing had been run. M1 and M2 are withdrawn unrun. What is measured instead is the
guard's price, which needs no guess at what a caller meant.

**The rule priced (ADR-200 Decision 1), in two widths.** A hunk whose op is `replace`, `delete`,
`insert-after` or `insert-before`, whose address is a line number (`N`, `N-M`, `N,+K`; not `$`, not line 0,
not a pattern) and which carries no `anchor=`, sent to a file the session's own mrw write has changed, is
refused when a line it addresses was not shown by an mrw read since that write.
- *Width A* (no new ledger state): every line of a written file is unshown until a read serves it.
- *Width B*: a line shown before the write stays shown when the write left it where it was: it is above
  the first hunk of that write that added or removed lines, and inside no range the write replaced. A hunk
  of the earlier write addressed by pattern, or whose line count the scanner cannot read, moves every line.

**E5, the count** (`docs/bench/effect-study/scan.py`, by session, in transcript order).
- *Plans counted.* Plans typed into the shell command that runs `mrw write` (a heredoc or a quoted string).
  A plan in a file is not counted, and the number of `mrw write` calls that name a plan file is reported.
- *W* = `mrw write` shell calls with at least one typed hunk whose answer says `applied`.
- *Shown.* The line numbers an mrw read answer printed under a file's `==>` header. A read under `--quiet`
  shows nothing. A shell command that pipes or redirects an mrw read's output makes every written file it
  names UNCERTAIN until that file's next write, since the transcript cannot show what reached the caller.
- *R_A*, *R_B* = calls of W with at least one hunk the rule refuses at that width, on a file that is not
  UNCERTAIN. *U* = calls of W not in R_A with a candidate hunk on an UNCERTAIN file.
- *Reported beside them, not part of the verdict:* the calls of W with any anchorless numbered hunk on a
  written file whatever was read since (the ceiling); refused hunks by op; refused hunks on a file the
  session itself created; shell commands that run `mrw write` more than once (a second plan in one command
  is judged against the state before the command, so this count bounds what that misses).
- *Runs.* The same window as E1-E4 (entries before 2026-11-18T10:00:00Z), with and without this
  repository's sessions. The verdict is read on the run without them.

**Verdict, the first rule that applies.** INSUFFICIENT if W < 200. **BUILD A** if R_A ≤ 5% of W and
R_A + U ≤ 10% of W. Otherwise **BUILD B** if R_B ≤ 5% of W and R_B + U ≤ 10% of W. Otherwise **STOP**:
nothing is built and Zy reads the numbers. 5% is ADR-009's bar for a refusal rate the format may cost.

**How the scanner reads what the rule leaves open**, written 2026-11-18 with the scanner and its synthetic
tests, before any run over transcripts:
- `N-$` is a numbered address, judged on line N. An insert at line 0 is not one.
- A read whose output is captured (`$(mrw read …)`) is piped; `2>` alone is not a redirect.
- A hunk is a *candidate* on an UNCERTAIN file only when the lines the transcript shows would refuse it:
  what a piped read did print is shown. U is counted per width, U_A and U_B, and the verdict uses the
  width's own.
- In one shell command, reads that all come before the first write are applied before the plan is judged;
  otherwise the plan is judged on the state before the command, and the reads are applied after it.
- The host's own Edit or Write of a file ends its tracking: mrw refuses that file until it is read again,
  and a read is not a write's licence.
- A landed write with no typed plan (a plan file, `--create`, a plan maker) marks the files its receipt
  rows name as written, with nothing shown at either width.
- Not seen, each making R larger than the engine's would be: lines licensed by the host's Read through
  `mrw hook read`, a read with `-N`, and a walk (`--grep`) whose piped output names no file.

**What this does not measure.** The benefit. How often a stale number is sent and lands is still unknown
(the measure withdrawn above could not tell). The guard is built on a reproduced failure and a priced
refusal, not on a counted harm, and ADR-200 says so. After a release that carries it, the count that needs
no guess is refusals of a guarded hunk whose `anchor=` missed and was found on another line (ADR-197).

**Deferred from ADR-200**, replacing the list above: a guard on `from=` source addresses (they are already
refused unless shown, ADR-167); the last line of a multi-line range (ADR-035); a tag beside the served line
number (waits for evidence the anchor guard does not reach the failure).

**Measured 2026-11-18 for ADR-200 (E5): STOP, on three runs.** The entry above is on the branch
`adr-200-anchor-guard` as `4d1e6e38` and the scanner with its reading rules as `8b154037`; that branch is
kept on the remote, since a squash merge does not carry them. The first run was read at `8b154037`. Two
Codex reviews (gpt-6.2-sol: twelve findings, then eight) and one check of this session's own found
counting defects in both directions. Those with a bounded fix were fixed, each with a test that fails on
the scanner before it, and the scanner was run again at `2d4316b8` and at `18b48da7`, the rule and the bars
untouched each time. The third run is the reading; the first two are kept beside it
(`results-e5-first-run*.json`, `results-e5-second-run*.json`). Entries before 2026-11-18T10:00:00Z, one
run of each column.

| without this repository | first run | second run | **third run** | bar |
|---|---|---|---|---|
| W, landed write calls with a typed plan | 6,700 | 6,700 | **6,700** | at least 200 |
| R_A, refused at width A | 395 (5.90%) | 394 (5.88%) | **339 (5.06%)** | at most 5% |
| R_B, refused at width B | 348 (5.19%) | 346 (5.16%) | **303 (4.52%)** | at most 5% |
| U_A, uncertain at width A | 835 (12.46%) | 876 (13.07%) | **931 (13.90%)** | |
| U_B, uncertain at width B | 787 (11.75%) | 831 (12.40%) | **874 (13.04%)** | |
| R_A + U_A | 18.36% | 18.96% | **18.96%** | at most 10% |
| R_B + U_B | 16.94% | 17.57% | **17.57%** | at most 10% |
| verdict | STOP | STOP | **STOP** | |

Third run, all sessions: W 9,183; R_A 551 (6.00%); R_B 498 (5.42%); U_A 1,164; U_B 1,095. Beside the
verdict, without this repository: 2,670 calls sent an anchorless numbered hunk to a written file (39.9% of
W); the hunks refused at width A are 306 `replace`, 44 `delete`, 239 `insert-after` and 31 `insert-before`,
620 in all, 276 of them on a file the session's own `create` or `--create` made; 1,093 shell commands ran
`mrw write` more than once, landed or not; 2,736 landed write calls had no plan the scanner could read and
were not judged.

**What the three runs say.** From the first run to the third the refused share fell by 0.84 points at
width A and 0.67 at width B, as the scanner was corrected: at width A it is now over the 5% bar by 0.06
points, at width B under it. Between the second and third runs the refused counts fell by 55 and 43 and
the uncertain counts rose by the same numbers, so refused with uncertain is 18.96% and 17.57% on both.
The pre-registered rule charges every uncertain call against the 10% bound, and so returns STOP. It does
not say the guard would cost that much: at width B the bound leaves room for 32 of the 874 uncertain
calls to be refusals, and the transcripts cannot say how many are. By the rule written before the first
run, nothing is built and the numbers go to Zy.

Of the 2,670 calls with an anchorless numbered hunk on a written file, at width A the scanner classed 339
as refused, 931 as uncertain and 1,400 as neither. Width B refuses 36 fewer calls than width A. Whether a
rule that treats the lines of a file the caller itself created as known to it would pass was not priced;
this corpus has now been seen, so pricing it needs its own entry and entries after the cut-off. A transcript
cannot settle the uncertain share: the ledger records what a piped read served, and the transcript does
not. A count taken from the ledger itself, as `mrw stats` prices `--strict-balance` (ADR-056), would have
none. The limits that remain, each with its direction, are in `docs/bench/effect-study/README.md`.

## Pre-registered for ADR-200's count (the stale-number pricing in `mrw stats`) — written before the code

ADR-200, drafted on 2026-11-18, amended the same day from two challenges and accepted by Zy that evening, builds a count and no
refusal. E5 above priced the refusal from transcripts and stopped on calls a transcript cannot class. The
count is taken from the ledger a guard would be judged on: landings; landings with a numbered hunk, no
`anchor=`, on a file whose ledger record is whole and written-shaped; and of those, the landings where an
addressed line is not shown in that record. It is a different population from E5's (every landing, not
only those with a typed plan) and is not comparable to E5's 5.06%. "A numbered hunk" is short for ADR-200
Decision 1's candidate: forced, computed, quoted and position-only hunks are not counted.

**The unit.** A root: a directory mrw was run with, which is where the counters live. A session that runs
mrw from a subdirectory of a checkout counts there.

**The reading.** Taken once, on **2026-12-18** (or the first session after it, the date recorded), on
Zy's Mac: for every root named by a `root` marker in mrw's state, `mrw --root R stats --json`, keeping the
roots whose `numbering.landed_writes` is at least **200**, and leaving out this repository's checkout, its
worktrees and its clones (their sessions send stale numbers on purpose). The reading records, per root, the
three counters, the mrw version, and whether `mrw hook read` was installed for it. Fewer than **two** roots
kept: "insufficient", and one more reading is taken on **2027-01-17**, the same way.

**The threshold.** `numbered_would_refuse` is **at most 5%** of `landed_writes` in **every** root kept.
5% is this entry's own choice, the figure ADR-009 used for another refusal rate; nothing derives it.

**What each outcome does.** Met: a new record may build the refusal on ADR-200's predicate and cite the
count. Missed: the guard as designed is withdrawn. Insufficient twice: ADR-200 records that and the count
stays.

**What the count cannot say.** How many counted hunks named the wrong line. Whether a miss is the guard
or its proxy: a whole-file `--quiet` read, a `--sub` plan sent in a later call, a plain rename, a host
Read where the hook is absent and an unacknowledged MCP read are all counted, a file last written by
quoted hunks is not, and three counters do not separate them. Path-only, computed and forced landings are
in the denominator. A narrower rule (lines a write left in place; a file the caller created) cannot be
counted from today's ledger: each needs state the ledger or the writer does not record, and its own record.

**Deferred from ADR-200:**
- The refusal: waits for the reading above.
- A receipt row naming where the numbers moved: waits for the same reading.
- The narrower rule, width B: waits for a record that decides what a write carries into the ledger.

## Pre-registered for an undo of mrw's own write (E6) — written before the scanner is changed

**Why now.** Claude Code's `/rewind` restores files its own edit tools changed and does not track a file only
shell commands changed, which is every mrw write (`docs/comparison.md`, re-checked 2026-11-18). An entry above
("Undo a write whose check failed", deferred from ADR-197) asks for a count before any record: how often a
caller reverts by hand after a write. This is that count, widened from "after exit 3" to "after any landed
write", since the motive is now the missing rewind and not only a failed check.

**What would be built if the count earns it**, so the count is of the right thing: `mrw undo`, which puts
back the files of the last landed write when each still has the sha that write left. Nothing here builds it.

**E6, the count** (`docs/bench/effect-study/scan.py`, per session, in transcript order).
- *Written files.* The paths a landed mrw write of the session changed, as E5 tracks them.
- *A path revert.* A later shell command that runs `git checkout`, `git restore` or `git checkout HEAD --`
  with an argument that names a written file (not `--staged`, not `-b`/`-B`, not a branch switch with no path).
  Counted once per command; the paths it names stop being written files.
- *A tree revert.* A later shell command that runs `git checkout .` or `-- .`, `git restore .`,
  `git reset --hard`, or `git stash` (not `pop`, `apply`, `list`, `show`, `drop`), after the session's first
  landed mrw write. Counted once per command, reported apart: nothing ties it to a file mrw wrote.
- *Near.* A path revert within **5** tool calls of the landed write that last changed that path: the shape
  "undo what I just wrote". The rest are later clean-ups.
- *L* = shell calls whose mrw write landed (E5's landed plan calls plus its landed calls with no typed plan).
- *Runs.* Entries before **2026-11-19T00:00:00Z**, with and without this repository's sessions. The verdict
  is read on the run without them. Revert counts were not looked at in any earlier run on this corpus.

**Verdict, the first rule that applies.** INSUFFICIENT if L < 1,000. **RECORD** if near path reverts are at
least **25** and at least **0.5%** of L: an undo record is drafted for Zy, with this count as its evidence.
Otherwise **STOP**: no record; the deferred entry above is closed with the numbers.

**What it cannot see.** A revert made by writing the old lines back through mrw or the host's Edit; a host
rewind, which leaves no shell command; whether `git checkout` was the right tool (it also throws away
earlier uncommitted work in that file, which an undo of one write would keep, and that difference is the
case for the feature, not something this counts). A `git stash` may have nothing to do with mrw. The
scanner reads a shell command as text, with the limits E5's README section lists.

**Measured 2026-11-19 for E6: STOP, on two runs.** The entry above was committed as `49e84765` and the
scanner with its synthetic tests as `42983e36`, in that order, before the first run. A Codex review of it
(gpt-6.2-sol, seven findings) found the scanner too loose and too tight in places; the bounded ones were
fixed, each with a test, and the scanner was run again at `3af83569` with the rule and the bar untouched.
A final pass found four more in those fixes; they were fixed and it was run a third time at `a5baadfd`,
which gave the same counts in the deciding column. That is the reading; the first run is kept beside it
(`results-e6-first-run*.json`). Entries before 2026-11-19T00:00:00Z.

| without this repository | first run | **second run** | bar |
|---|---|---|---|
| L, shell calls whose mrw write landed | 9,686 | **9,686** | at least 1,000 |
| near path reverts (within 5 tool calls of the write) | 8 (0.08%) | **9 (0.09%)** | at least 25, and at least 0.5% of L, which at this L is 49 |
| path reverts, near or late | 21 | **22** | |
| tree reverts (`git stash`, `reset --hard`, `checkout .`, `restore .`) | 84 | **95** | |
| verdict | STOP | **STOP** | |

Third run, all sessions: L 13,220; near 13; path reverts 39; tree reverts 143. This column includes the
session that ran the scan, whose transcript was still being written, so its L moved by a few between runs.

The scanner found nine near path reverts where the bar needs 49. Counting every path revert it found as
near would give 22. By the rule written before the run, no undo record is drafted. The tree reverts are
counted apart and decide nothing: nothing ties a `git stash` to a file mrw wrote. What the count cannot
see is in the entry above and in the README's limits; the aggregates do not say how large any of them is.

## Pre-registered for ADR-202 (an inverted match on standard input, E7) — written before the scanner is changed

ADR-202 is a draft. It leans on a tally taken on 2026-11-19 that was exploratory: a one-off scan, not kept,
with no bar written first. It found 160 calls refused with "a read of standard input names nothing else"
outside this repository's sessions, 148 of them `--grep -X PATTERN -` with `-v` 109 times. That tally has
been seen, so E7 cannot be a blind test of it; what E7 adds is a committed scanner with synthetic tests, a
stated rule, and a number anyone can reproduce.

**E7, the count** (`docs/bench/effect-study/scan.py`). A shell call counts when the answer of a command that
ran mrw holds the refusal `a read of standard input names nothing else` (the wording before and after
v1.90.1 both hold it). It is classed by the first `--grep` in the command that is followed by a dash and one
letter and then another word: the class is that letter. A call with no such shape is `other`.
*Runs.* Entries before **2026-11-19T00:00:00Z**, with and without this repository's sessions. The verdict
is read on the run without them.

**Verdict.** **PROCEED** when the calls classed `v` are at least **50**. Otherwise **WITHDRAW**: ADR-202 is
withdrawn with the numbers and no flag is built. 50 is under half of what the tally found, so a scanner
that sees the same thing passes with room, and one that sees something else does not.

**What it does not show.** What the caller did after the refusal, or that an inverted match would have
been used. ADR-202 Decision 6 names the tally that answers the second, thirty days after a release.

**Correction, 2026-11-19, before the scanner was changed** (an adr-challenger pass and a Codex challenge, each
checked against `cmd/mrw/stdin.go` at `0149e4b4` and its parent). Three things above are wrong or loose, and
the bar of 50 and the window are not touched:
- *The counted text.* The sentence above says both wordings hold `a read of standard input names nothing
  else`. They do not: before v1.90.1, which is all of the window, the refusal read `- reads standard input,
  and a read of it names nothing else`. A call counts when the answer paired with it by tool-use id, counted
  once, holds `a read of it names nothing else` or `a read of standard input names nothing else`.
- *The class.* In the command's text, the first match of `--grep`, then spaces or `=`, then a dash and one
  letter, then whitespace and a further word: the class is the letter. No match: `other`. This is a rule over
  text, not a shell parse: a quoted string or a heredoc holding that shape is classed by it. So the scanner
  also counts, among the calls classed `v`, those whose command names `mrw read` more than once (`v_multi`),
  where the refusal cannot be tied to one read.
- *The verdict.* PROCEED when `v - v_multi` is at least 50. WITHDRAW when `v` is under 50. Otherwise
  UNCERTAIN, and it goes to Zy with the numbers. PROCEED is not acceptance: it lets the code be written on
  the branch, and ADR-202 merges only when Zy accepts it.
- *What it is.* A replication of a tally already seen, on the same machine's transcripts, reproducible by
  whoever holds them; not a blind test.

**Measured 2026-11-19 for ADR-202 (E7): UNCERTAIN.** One run of the scanner at `6629695c`, entries before
2026-11-19T00:00:00Z. Without this repository: 159 refused reads of standard input, `v` 108, `v_multi` 93,
so `v - v_multi` is 15, under the 50 that PROCEED needs, while `v` is over the 50 that WITHDRAW needs.
With it: 195, 114, 97. The tally's shape holds; the rule cannot tie 93 of the 108 to one read. No flag is
built. ADR-202 stays Proposed with T1 `blocked` on Zy's reading of these numbers
(`docs/bench/effect-study/results-e7*.json`).

**Accepted on the 108 by Zy, 2026-11-19** (the option "Accept on the 108" to the question put with these
numbers). The rule's verdict stays UNCERTAIN and is not rewritten; the owner decided past it, which is what
the rule sent the numbers to the owner for. ADR-202 is Accepted and T1's S2 to S5 are built.

## Pre-registered for ADR-202's use (Decision 7) — written before the flag exists

Read once, 30 days after the tag date of the first release that carries `--invert`, over entries from that
tag date on, without this repository's sessions, with the E7 scanner extended and committed before it runs.
- `uses`: shell calls whose command holds `mrw read` and `--invert` and whose answer is not a refusal.
- `pointed`: calls whose answer holds `an inverted match of a stream is`.
- `unprompted`: `uses` in a transcript with no earlier `pointed` call.
**Reading.** `uses` = 0: the flag is not reaching callers, and it goes back to Zy with the choice of removing
it. `uses` > 0 and `unprompted` = 0: callers reach it only through a refusal, so the instructions are not
teaching it; reported to Zy. Otherwise it stays. Fewer than 20 calls of either kind in the window: no
reading, taken again 30 days later, once.

## From ADR-202

- An inverted match on files or directories: no call asked for it and it would serve most of a file. Waits
  for a count of `--invert` refused on a file under "Pre-registered for ADR-202's use", and a record.
- `-o`, match-only output on standard input: E7 counts the calls classed `o` and sets no bar for them. Waits
  for a record of its own.

## ADR-200's dated reading, set aside by the owner (2026-11-19)

"Pre-registered for ADR-200's count" above says the count is read once on 2026-12-18 and that the refusal
is not built before. On 2026-11-19 Zy was asked "Keep that date?" and chose *"Build it now"*. The bar was
not met and is not claimed to be: the owner set the reading aside. ADR-203 builds the refusal at the width
the count measures. Once it ships, the landings it stops no longer reach `numbered_would_refuse`, so that
counter grows only by writes an older mrw makes on the same root, and the reading of 2026-12-18 is not
taken. The counters and their meaning stay in `mrw stats`.

## Pre-registered for ADR-203 (Decision 6) — written before the code

A friction reading, not a proof of benefit. Read once, 30 days after the tag date of the first release that
carries the refusal, on Zy's Mac, over Claude Code transcripts since that tag, this repository's sessions
left out. The effect-study scanner is extended and committed before it runs. A shell call is counted once,
by its tool-use id:
- `refused`: the answer of a command that ran `mrw write` holds `has no recorded showing in this version`.
- `landed`: the answer reports a write that landed (E5's rule).
- `retried`: a `refused` call followed, within five tool calls of the same transcript, by a landed write whose
  answer names the same target path; each landing answers at most one refusal. A call whose answer holds
  both a refusal and a landing is reported apart, as `mixed`, and is in neither count. When both readings
  below fire, the first one decides.
**Reading.** Fewer than 1,000 `landed`: no reading, taken again 30 days later, once. `refused` over 5% of
`landed + refused`: it goes back to Zy with the numbers and the choice of narrowing or removing the refusal.
`retried` under half of `refused`: callers are not finding the way out, and the reason's wording goes back
to Zy. Otherwise it stays. 5% is the figure ADR-200's own threshold used; nothing derives it.
**What it does not show.** Whether a refused number was in fact stale, which no transcript can say; writes
made through `mrw_write` or another host.
**Amended 2026-11-24, before the reading, on the owner's word** (Zy, to the question whether this reading should leave out ADR-218's refusals: *"3."*, the number of that question): a `refused` call whose refusal reason ends `(reads here record no showing: MRW_SHOWN=off)` is left out of `refused`, and is reported apart as `switched`. That refusal is ADR-218's, made only where a host set the variable; this reading is about ADR-203's refusal as shipped. Nothing else in the rules above changes, and the scanner, which is not written yet, takes this rule when it is.

## From ADR-203

- A selective refusal with ledger state (only below a line an earlier write moved): the first draft,
  withdrawn after two challenges. Reopened only by the reading above going back to Zy, with a record of its own.
- A receipt row naming the shift: no caller asked for it. Waits for a request and a record.

## E6's verdict, set aside by the owner (2026-11-19)

**Then left standing.** The owner agreed to an undo on 2026-11-19 and, the same day, stopped it after three
designs were rejected at the record stage (ADR-204, Withdrawn). E6's STOP is the state of things again.

"Pre-registered for an undo of mrw's own write (E6)" above measured STOP: 9 near path reverts in 9,686
landed writes outside this repository, against a bar of 25 and 0.5%. On 2026-11-19 Zy agreed to an undo
scoped to mrw's own writes (*"ok, re proposal on mrw - agreed"*, then *"good, go on with mrw undo"*). The
bar was not met and is not claimed to be: the owner decided past it. ADR-204 builds it.

## Pre-registered for ADR-204 (Decision 11) — written before the code

**Not taken.** ADR-204 was withdrawn by Zy on 2026-11-19 before any code, so no release carries `mrw undo`
and this reading has nothing to read. Kept as written for the record.

Read once, 30 days after the tag date of the first release that carries `mrw undo`, on Zy's Mac, over
Claude Code transcripts since that tag, this repository's sessions left out, with the effect-study scanner
extended and committed before it runs. Shell calls only (a write over MCP is not counted), each once by
its tool-use id; a call whose command holds more than one mrw command is reported apart, as `mixed`, and is
in no count:
- `kept`: a call running `mrw write` whose answer reports a landing (E5's rule) and holds no
  `mrw: undo: not kept:` line.
- `not_kept`, by reason: the same with that line, grouped by the words after it up to the first colon.
- `restored`: a call running `mrw undo` with neither `--dry-run` nor `--forget` whose answer holds the
  restore's summary line (plain) or `"outcome":"restored"` (`--json`).
- `refused`: the same command with the refusal's line or outcome.
**Reading.** Fewer than 1,000 `kept` in the window (E6's own floor): no reading; it is taken once more
over the 60 days since the tag, and if still under it is recorded as inconclusive and goes to Zy.
`restored` under one per 1,000 `kept`: it goes back to Zy with the choice of removing the command.
Otherwise it stays. The share of `not_kept` among landings, by reason, and `refused` are reported with no
bar. 1 per 1,000 is this entry's choice: E6 found 0.93 near reverts per 1,000 landed writes.

## From ADR-204

- Undo of a write that unlinks, renames, goes through a link or changes a hard-linked name: needs the
  entry kinds, link text and link counts the second design review listed. Waits for the reading above
  showing how many landings keep nothing for those reasons, and a record.
- Undo on Windows: needs a store whose privacy can be shown there, and rules for attributes and held files.
  Waits for a Windows user asking, and a record.
- More than one kept write, and a redo: the owner chose one kept write on 2026-11-19. Waits for a request
  and a record.
- An undo over MCP: a host with no shell cannot run `mrw undo`. Waits for such a host asking, and a record.

## From the design review of 2026-11-19 (Codex gpt-6.2-astra at xhigh, read-only on `ca15bec8`, v1.92.0)

Zy, 2026-11-19: *"fair review, i think we need to address astra findings"*, then *"yes, start with 1 and 2"*
to the proposal below. The review's judgement: the design makes every edit pay to reconstruct what the
agent saw, when the question is whether the proposed change still matches the intended text. Its eight
findings and where each stands; nothing here is built, and each item needs the record it names:

1. *An explicit check means two things on the two surfaces* (its finding 6): ADR-205, drafted, Proposed.
2. *No measurement can choose the default* (finding 8): the pilot pre-registered below, which sizes a
   whether a powered stage is registered and decides nothing else.
3. *A line number is a mutable coordinate used as intent; ADR-203 does not fix it* (finding 1), and *a
   content-first form with explicit target, old text and replacement, direct deletion and every failed
   match reported at once* (finding 2): a prototype, as the pilot's arm X, under a record of its own.
   Whether ADR-203's refusal is kept, narrowed or removed is Zy's, on a record, after a powered stage.
4. *The ledger answers a question about the checkout, not about this edit* (finding 3): looked at through arm X,
   which validates the expected old text and reads no ledger. No ledger work meanwhile.
5. *"Use mrw always" gives up host features when batching buys nothing* (finding 4): the pilot's single-site
   class prices it. The standing instruction is the owner's; wording goes to Zy before any change.
6. *Surface area* (finding 5): no new flag, subcommand or stream-filter feature while the pilot is open.
   Moving shell recipes from the standing instructions to on-demand help waits for a record.
7. *The process* (finding 7): a proposal to retire historical test locks and prose mutants where a current
   behavioural assertion covers the promise goes to Zy as its own record; the drill is unchanged until then.

## Pre-registered: cost per correctly completed edit task (Stage 9, a descriptive pilot) — written before any arm, task or runner exists

**This is the entry's third text, all three written on 2026-11-19 before anything it describes exists**; the
earlier two are in this file's history at `d437abe6` and `1e6d2b53`. The first attached verdicts to 12 tasks
and one repeat. The second, a pilot, still attributed a landed edit to "the wrong line", counted exposure in
different units in its two mrw arms, and promised a transcript cross-check nothing could make. Two challenges
of ADR-206 (Codex gpt-6.2-sol at xhigh and the in-repo challenger, both AMEND) found those. ADR-206 is the
stage's record: how it is run, pinned and counted. This entry is what is measured and what it may lead to.
It decides nothing about ADR-203, the taught form or the standing instruction. **Amended 2026-11-20 by ADR-211**
before any paid run: the question, the one gate, exposure and the cost statistic below are its text.

**The question** (amended by ADR-211 Decision 1, 2026-11-20). Per exact reference completion within budget on
dictated edits, what does each way of editing cost, M against A, by class? N is a negative control: expected to
match M, and a difference is reported as a difference between two builds, not as the hazard. Whether a
number-only edit to a line not shown since mrw wrote the file goes wrong when nothing refuses it is not asked
here: the prompts dictate both edits, so one plan from the pre-write read bypasses the refusal. That question
is the first entry under `## From ADR-211`.

**Arms** (ADR-206 Decisions 1 to 4), one Claude Code release and one bench revision for the stage:
- **A**: configuration A (the host's Bash, Read, Edit, Write, Glob, Grep; mrw not on PATH).
- **M**: configuration B with a build of one mrw tag, and that build's instructions from a frozen file.
- **N**: configuration B with the same tag built with one patch that turns ADR-203's refusal off and logs
  each such hunk that lands; the same instructions file. Runs the follow-on and control classes.
- **X**: a content-first prototype, when a record specifies it. Not part of this pilot's runs; when X runs,
  M runs again beside it.

**Tasks.** Four classes of 12 (ADR-206 T3), each task graded `exact`, creating no file, its base a pinned
commit and its reference a patch. A *site* is one change region of the reference patch.
- *single-site*: one site. *batch*: five or more sites in three or more files.
- *follow-on*: two sites in one file, the first changing the line count above the second, the instruction
  making the second depend on the first's result.
- *control*: two sites in one file, the first keeping the line count.

**Runs.** `claude-opus-5-5` and `claude-sonnet-5-5`, one repeat: 240 planned attempts in six runs, in the
order and under the six spend stops of ADR-206 Decision 8, which sum to $50 of known spend; a run can pass
its stop by one attempt.

**Per attempt** (ADR-206 Decision 7):
- `correct`: a graded attempt, not an error, within budget, whose oracle passed. `outside`: not correct, with
  a change outside the regions the reference allows. `other`: not correct, with none. `missing`: an excluded
  attempt; counted, and in no rate. A run with an attempt that left no receipt is not a completed run.
- `claimed`: the agent's STATUS line says done.
- `exposed` (ADR-211 Decision 5): the attempt has at least one number-only hunk on a line not shown since mrw
  wrote the file. In N it is an event in the kept log: a landed write, a JSON object with the six keys the
  record names. In M it is a validation refusal of ADR-203's, a `FAIL` row of the receipt of a write command
  whose result the parser read to its end; the report says how many write results it could read and how many
  it could not attribute. Each attempt is `exposed`, `not seen` or `unknown`; `unknown` is in no rate, and
  `not seen` in N is not a measured zero, since nothing the runner owns can say capture worked when nothing
  was logged. The two arms are counted side by side and never divided: M's refusal also fires on a dry run and
  beside a failed sibling hunk, and N logs only what landed.
- spend, `num_turns`, `tool_calls`, tokens, wall time. A cost that is not in the receipt is missing, never
  zero.

**What is reported, per model and class, and nothing else:**
- For each arm: planned, started, graded and missing; `correct`, `outside`, `other`; `claimed` beside them.
- A comparison of two arms uses the tasks graded in both. Under 10 of 12 paired, or a paired cost missing, or
  zero `correct` in either arm, it is printed as INSUFFICIENT with the reason and no ratio.
- Otherwise: `correct` in each arm, and spend per `correct` (the spend of every paired attempt in the arm over
  its `correct` count) in each arm, and their ratio, first arm over second, with a 95% percentile bootstrap
  interval over the paired tasks (4,000 resamples, seed 206). A resample in which either arm's figure is
  undefined or zero is dropped and counted; over 5% dropped, INSUFFICIENT.
- `exposed`, `not seen` and `unknown` attempts in M and in N on the follow-on and control classes, with hunk
  counts beside them. Every exposed attempt of M and of N, whatever its outcome, `other` included, has one row
  in RESULTS keyed `<model> <arm> <attempt>`, quoting its kept diff byte for byte (or `unassessable: <reason>`
  where none was kept), the oracle's and the budget's reason its receipt gives, the limits that apply, and one
  adjudication, read by a person: `an edit to a line the task did not ask for`, `no such edit`, or
  `unassessable`. The script does not say an exposed hunk hit a wrong line.
- The statistic is named for what it is: CLI-reported cost of terminal graded attempts per exact reference
  completion within budget, on tasks graded in both arms (ADR-211 Decision 6). Each arm's recorded spend is
  reconciled into terminal graded, terminal excluded, superseded and stray receipts.
- Where the two models disagree, both are printed and neither is called the result.

**What the pilot may lead to** (amended by ADR-211 Decision 2). The one thing it gates is whether a powered
stage is pre-registered, and that stage's own entry sets its size. One gate, M against A, per direction: on
single-site or on batch, on both models, the interval of the spend-per-correct ratio excludes 1 and lies
on the same side of 1. On opposite sides the models are reported as disagreeing and nothing is registered.
M against A on follow-on and control is printed and gates nothing; M against N is printed on follow-on and
control as the negative control and gates nothing. No other pair is read for this. The pilot closes when its
RESULTS are committed. If no powered stage is registered, ADR-203 stands as it is under its own friction
reading, and any change to it, to what mrw teaches, or to "use mrw always" is Zy's, on a record of its own.

**What it cannot show.** Rates: 12 tasks and one repeat bound nothing tightly. That a hazard is absent: both
mrw arms read instructions saying a bare number is refused, so an agent in N may avoid one because it was
told to, and the bench sends one prompt, so an agent may make both follow-on changes in one plan. Which line
an agent meant: a refusal and a log entry name a line, not an intention. Differences from time: the arms of a
model run hours apart, and the host's own tools on PATH and its shared configuration directory are not
recorded. Long sessions with compaction, hosts over MCP, a shared checkout. E5 priced candidate refusals in
transcripts and stopped; it did not measure wrong edits landing, and neither does a pilot of this size. Nor
does this pilot ask whether an unrefused number-only edit goes wrong (see **The question**).

**Before a counted attempt**: what ADR-206 Decision 9 lists, committed and pushed. No rule here or there is
changed after the first counted attempt.

## From ADR-205

- **Field reports after the release:** a host that sends `check: true` on every `mrw_write`, prose included,
  and so waits for a check it did not want, loses a `then` step, or is refused at step depth 8. Owner: Zy.
  Trigger: the first such report, or the first release after ADR-205's. Disposition if it appears: the
  tool's description, not a second spelling of the argument.

## From ADR-206

- **Arm X and the content-first prototype:** needs a record that specifies the form (target, old text,
  replacement, direct deletion, every failed match in one answer). Owner: Zy. Trigger: the pilot's RESULTS,
  or Zy asking sooner. When X runs, M runs again beside it.
  [ADR-217](ADR-217-content-first-benchmark-editor.md) specifies the standalone prototype. Its paired model trial remains open.
- **A powered stage:** registered only by the gate in the Stage 9 entry above; its own entry sets its size.
  Owner: Zy. Trigger: the pilot's RESULTS.
- **A second turn in the bench:** a follow-on task as two prompts, so the second change cannot be batched
  with the first. Owner: unassigned. Trigger: the hazard entry under `## From ADR-211` being taken up (ADR-211
  Decision 2 withdrew the floor of exposed follow-on tasks this entry's trigger named).

## From ADR-211

- **The hazard question, with tasks whose second edit needs a post-write fact:** does a number-only edit to a
  line not shown since mrw wrote the file go wrong when nothing refuses it? Stage 9 cannot say (ADR-211
  Decision 1): its prompts dictate both edits, so one plan from the pre-write read bypasses the refusal. Needs
  a record and tasks whose second edit depends on a fact that exists only after the first write lands, such as
  a line number or a name the first write produces. Owner: Zy. Trigger: Stage 9's RESULTS, or Zy asking sooner.
- **Interleaving M and N within a model:** one run whose attempts alternate the two builds, so their cost
  difference is not confounded with run windows and order. Needs a runner that can hold two pinned binaries in
  one plan. Owner: unassigned. Trigger: a Stage 9 RESULTS where M and N differ on a model, or a causal cost
  claim being wanted.
- **Isolating N's log from the agent:** ADR-211 Decision 3 writes it beside the state home, in the agent's
  `TMPDIR`, which removes a routine signal and is not isolation. Making it unreadable needs a writer the agent's
  user cannot read back, such as another user or a descriptor the bench owns. Owner: unassigned. Trigger: an
  N transcript that reads or lists the log, or a stage whose claim rests on N being unseen.

## From ADR-207 (an empty `body=@` file on a delete is refused)

- **An empty create from a `body=@` file** (2026-11-20, deferred from ADR-207; first deferred by ADR-195, see its entry
  above): ADR-207 refuses a zero-byte `body=@` file on a delete only. On a create it is still an empty file under a
  clean receipt, so a producer that failed before writing the file makes an empty file nobody asked for; the
  caller names the file and can inspect it, which is why it was left out twice. Owner: unassigned. Trigger: an
  adopter report of an empty file created from a failed producer, or a measurement of how often a caller writes
  one on purpose.

## From ADR-209

- **A file-only unlink and a no-replace rename for the undo's private entry:** the undo of a failed content commit moves the file it renamed into a private `.mrw-undo-*` directory and deletes it there. An entry another process swaps in at that private name between mrw's check and its deletion can still be removed (`os.Root.Remove` falls back to removing an empty directory, and the standard library exports no `unlinkat` with flags 0 for `os.Root`). ADR-213 (Proposed, `golang.org/x/sys`) would supply both the file-only unlink and a no-replace rename (`renameat2` `RENAME_NOREPLACE`, `renamex_np` `RENAME_EXCL`), which would also close #744's destination window. Owner: Zy. Trigger: ADR-213 accepted, or a report of a private entry swapped.

## From ADR-215

- **Accept an absolute path to a file inside the root as that file in a plan (deferred from ADR-215)** (2026-11-21): the read side does, a plan refuses it. Arm when callers keep pasting an absolute path from a tool's output into a plan and the refusal's "write dd/zz.txt" sentence costs a visible share of retries.

## From ADR-214

- **An op that removes a file's leading byte order mark (deferred from ADR-214)** (2026-11-21): once a line edit keeps the mark, a plan that unlinks the marked path and renames a markless replacement onto it does it in one plan (`@@ f - unlink`, `@@ new - rename` with `f` as its body line, both paths read first; the instructions give the recipe, ADR-214 T2), with the replacement's own mode; a direct `unlink` then `create` of the same path needs two plans and gives a default mode. Arm when a caller needs to strip marks from files it edits and that route loses something (a link, a ledger record) or costs a visible share of retries.
- **A `bom` key in the read or write receipt (deferred from ADR-214)** (2026-11-21): the read says it in one `-- ` line and the write says nothing. Arm when an adapter that parses receipts needs the file's encoding signature without parsing the read's text.

## From ADR-218

- **Pre-registered before anything is built (2026-11-24): the Code Mode pilot that decides whether ADR-218's refusals are affordable.** The protocol is `docs/break/code-mode-790/pilot/README.md` with its fixture `fixture.py`: five tasks, three runs each, a switched arm and a control arm, on 12 files of 60 lines; the five prompts word for word, the digest each task must leave, the reset, how a write, a refusal and its kind are counted from the hook log, what voids a run, and that no task is rehearsed in the switched arm. Both files were written before the first line of the implementation, and their sha256 was filed in memoryd then, since nothing was committed to witness it. THE BAR, for the switched arm: all 15 runs valid and ending with the task's digest; the median of refused writes per run at most 1; no run with three refusals of the same kind in a row; at least 9 of the 15 runs landing a hand-written plan or block, or the pilot is reported as not exercised, which is a miss. A missed bar means the switch does not release as built; what replaces it is a new decision, not a reading of this one. The pilot measures friction and recovery. It does not show what text reached the model. One model, one Claude Code version, both named in the results; nothing is claimed beyond them.
  **Amended 2026-11-24, before any session ran a task; the operative bar is the protocol file's, not the sentence above.** `docs/break/code-mode-790/pilot/README.md` as amended reads the median of refused writes over the nine runs of tasks 3 to 5 only, and asks that EACH of those nine runs land a hand-written plan or block, where the entry above says the median over all runs and any nine of fifteen. The entry above is left as first written. The result, a miss by the letter, is in `pilot/results.md`.
  **Run again, protocol frozen 2026-11-25 before any of its sessions** (Zy, after the first run missed its bar by the letter on rules its results file names as the protocol's defects: *"fix red, run pilot"*). The second run's protocol is `docs/break/code-mode-790/pilot2/README.md` with `hooklog.py`, `summarise.py` and `run.sh` beside it; the prompts, the fixture, the digests and the bar's four clauses are the first run's, unedited. One change relaxes a rule after data was seen and says so: a host `Write`, `Edit` or `NotebookEdit` voids a run only when it writes under `pkg/`. The others change how a count is taken (every match on the whole output before the logger cuts it, a landing read from the receipt's last line) and which rows are writes (`mrw write --help` is none, and `--dry-run` is judged per command). The files' sha256 are filed in memoryd before the first session; the result is `docs/break/code-mode-790/pilot2/results.md`.
- **A proof for a `from=` copy, and for `occurrence=N`, that needs no recorded showing (deferred from ADR-218)** (2026-11-24): under `MRW_SHOWN=off` both are refused with no remedy but typing the lines or naming the line by number and `anchor=`. Arm when the pilot above, or a field report, shows a caller in such a host reaching for either and giving up.
- **Checkpoints and `ack` on the CLI (deferred from ADR-218)** (2026-11-24): ADR-108's mechanism under the switch, so every consumer of a showing works there. Not built because a script holds the ids and can acknowledge for the model in one pass. Arm if the pilot misses its bar, or if a host appears that hands a script's read to the model whole.
- **ADR-203's friction reading and switched sessions (from ADR-218)** (2026-11-24): that reading counts `mrw write` answers holding `has no recorded showing in this version` (one that also reports a landing is `mixed` and in neither count), and ADR-218's refusal under `MRW_SHOWN=off` keeps that sentence, ending `(reads here record no showing: MRW_SHOWN=off)`. Settled the same day: the owner had the reading leave those out and report them apart (the amendment under "Pre-registered for ADR-203"). Still open, and not decided there: whether the reading leaves out ADR-218's two pilots. Their sessions ran on a Mac with a scratch folder as the working directory, not this checkout: every one of the 1,356 hook events in the two runs' logs gives such a folder as `cwd` (checked 2026-11-25; the logs hold local paths and are not kept here). The pre-registration says "this repository's sessions left out" and not how a session is told to be this repository's, so a scanner that goes by working directory keeps the pilots in. The effect-study scanner (`docs/bench/effect-study/scan.py`, `run`) skips a transcript whose path under the scanned root holds a skip string, and in the same logs every event's `transcript_path` names a project folder that holds this repository's name, because the scratch folder's own path does (checked 2026-11-25); so a run of it whose skip string is that name leaves the pilots out, and one with a narrower string need not. The first pilot (2026-11-24) was 30 counted sessions and two uncounted ones, a control proof and a switched probe; its hand recount in `docs/break/code-mode-790/pilot/results.md` holds 36 landings in the counted runs. The second (2026-11-25) was 30 counted sessions and one uncounted proof run, with 36 counted landings (`pilot2/results.md`). No counted run of either holds an ADR-203 refusal: the first pilot's one refused write is a usage error, and the second pilot's rows that hold `no recorded showing` are all output of `mrw instructions`. Neither results file counts the landings of the uncounted sessions. (Corrected 2026-11-25: this entry first named the first pilot alone, as 31 sessions, three probes and about 45 landings, which its results file does not support.)

## From the review of #795

- **Two Acceptance fences that cannot pass on `main` (found by the Codex review of #795, 2026-11-25):** ADR-212 T1's fence requires `internal/mcp/testdata/legacy_golden.jsonl` to differ from the copy at `git merge-base HEAD origin/main`, which was true on its branch and is false once merged; ADR-217 T1's fence requires nine engine paths, `go.mod` and `go.sum` to equal commit `724d564e`, and later merges changed them. Both tasks are `pending`, so nothing claims them done. Each fix changes a fence, which gives the task a new acceptance digest and leaves its exit-0 rows and killed mutants bound to the old one. Not done in #795, which changes no fence. Arm when either task is next worked, or when Zy asks: compare the two historical blobs (ADR-212) and bound the comparison to the task's landing commit (ADR-217). Done 2026-11-26: both fences now compare their engine paths against the merge base, and what each used to compare (the golden against its pre-change copy, the paths against `724d564e`) is stated beside the fence as a fact about the landing commit, since a comparison of two commits cannot fail. Each task has an exit-0 row and its mutants killed again under the new digest (six and four). ADR-212 T1 is `done`; ADR-217 T1 stays `pending` while its record is Proposed.
- **ADR-206's four `done (#NNN)` status cells keep `adr-lint` from checking their locks (2026-11-25):** with the cells set to `done`, `adr-lint` fails on T4, whose Tests table names `test_bench_stage9.py` as a test, which cannot be hashed. Arm when ADR-206 is next worked: name the tests in T4's table, then move the pull request numbers out of the status cells. Done 2026-11-26: T4's table names thirteen tests and the pull request numbers are out of the cells. T1, T2 and T4 read `done`, so `adr-lint` checks their locks, and passes. T3 reads `partial`: its `[proof: human]` step has no recorded sign-off, which is the owner's to record.

## From the review of #797

- **161 task fences read `[ -z "$(git status --porcelain …)" ]`, which passes when `git status` itself fails (found by the Codex review of #797, 2026-11-26):** the command substitution's exit status is dropped, so a `git status` that exits non-zero and prints nothing reads as a clean tree. Counted with `grep -lE '\[ -z "\$\(git status' docs/adr/ADR-*/tasks/T*.md`. ADR-212 T1 and, since #797, ADR-217 T1 assign the output first (`st=$(git status …)` as its own command), which fails the chain. Not changed here: each fix re-digests a task and unbinds its rows and mutants, for a failure nobody has met. Arm when a fence is next rewritten for another reason: use the assigning form.
