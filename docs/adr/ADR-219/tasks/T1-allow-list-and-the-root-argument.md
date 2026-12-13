# Task ADR-219-T1: the allow-list and the `root` argument

**Lane:** PoC
**Depends-on:** none
**Covers:** none — no spec
**Estimated scope:** M
**Owner:** unassigned
**Produces:** `mcp.ResolveAllowed` (`internal/mcp/allow219.go`), the one place `--allow` and `MRW_MCP_ALLOW` are expanded and judged; the `root` argument of `mrw_read` and `mrw_write`; the startup line naming allowed and dropped entries; contract §389
**Consumes:** `mcp.ResolveRoot` and `mcp.CheckRoot` (`internal/mcp/root.go`); `callToolCtx` (`internal/mcp/tools.go`)
**Data dependency:** hermetic
**Proof map:** v1
**Rests-on:** `the named test passed with every named case and none skipped`, `contract §389 exists and the script parses`, `the engine packages this task does not touch are unchanged`

## Goal

ADR-219 Decisions 1-3: a launcher-set allow-list, expanded per machine, and a per-call `root` that
picks one of the served roots, the whole call then running in it.

## Affected Files

| File | Change | Why |
|------|--------|-----|
| `internal/mcp/allow219.go` | add | `ResolveAllowed`: split, expand `$VAR`, judge each entry (absolute, a directory), name each drop |
| `internal/mcp/allow219_test.go` | add | the cases below, through `Serve` |
| `internal/mcp/tools.go` | edit | `callToolCtx` takes the call's `root`, checks it against the served roots, runs the tool in it |
| `internal/mcp/schema.go` | edit | `root` declared on both tools (ADR-093 refuses an undeclared one), its description lists the roots |
| `internal/mcp/mcp.go` | edit | `Serve` carries the allowed roots to `handle` |
| `internal/mcp/instructions.go` | edit | the handshake says a call may name an allowed root, within 4096 bytes |
| `cmd/mrw/main.go` | edit | the `--allow` flag on `mrw mcp`, `MRW_MCP_ALLOW`, the startup line: what selects all of the above |
| `scripts/contract.sh` | edit | §389 drives the built binary: allowed root served, other root refused |
| `README.md`, `AGENTS.md`, `docs/receipts.txt` | edit | the flag, the variable and the argument, where the MCP surface is described |

## Ordered Steps

1. [S1] Write `TestACallNamesAnAllowedRootAndUsesItsLedger` and watch it fail (TDD red).
2. [S2] `ResolveAllowed`: entries from `--allow` then `MRW_MCP_ALLOW`, `os.Expand` against the lookup passed in; an entry with a variable that is unset or empty, not absolute (`rooted.IsRooted`), or not a directory is dropped with its reason.
3. [S3] `root` on both tools: absent = the primary root; equal (after `filepath.Clean`) to the primary or an allowed root = that root; anything else refused before acks are promoted or anything is served, the refusal listing the served roots.
4. [S4] `mrw mcp --allow` and the startup line: `serving <primary> (from <source>); also allows <a>, <b>; dropped <entry> (<reason>)`.
5. [S5] Contract §389, then README / AGENTS.md / instructions within the handshake bound. [proof: acceptance]
6. [S6] One mutant: `callToolCtx` ignores `root` and keeps the primary root. [proof: mutation]

## Acceptance

```bash
out="$(mktemp)" \
  && go test -count=1 -v ./internal/mcp -run '^TestACallNamesAnAllowedRootAndUsesItsLedger$' > "$out" \
  && [ "$(grep -c '^--- PASS: ' "$out")" -eq 1 ] && ! grep -q -- '--- SKIP' "$out" \
  && for c in served_in_allowed_root ack_licenses_write_there omitted_root_is_primary other_root_refused ack_does_not_cross_roots unset_var_dropped relative_dropped missing_dir_dropped; do grep -q "^    --- PASS: TestACallNamesAnAllowedRootAndUsesItsLedger/$c " "$out" || exit 1; done \
  && grep -q '^# 389\. ' scripts/contract.sh && bash -n scripts/contract.sh \
  && go test -count=1 ./internal/mcp ./cmd/mrw \
  && base="$(git merge-base HEAD origin/main)" && git diff --quiet "$base" -- internal/read internal/apply internal/plan internal/seen internal/check internal/state && [ -z "$(git status --porcelain --untracked-files=all -- internal/read internal/apply internal/plan internal/seen internal/check internal/state)" ]
```

The new test passes with each of its eight cases, none skipped; §389 exists and the script parses;
the two packages the task edits pass whole; the engine packages are unchanged, test files included.

## Tests

| Test name | File | Verifies | Covers | Steps |
|-----------|------|----------|--------|-------|
| `TestACallNamesAnAllowedRootAndUsesItsLedger` | `internal/mcp/allow219_test.go` | eight cases: a read and a write in an allowed root, the omitted root, a refused root, no ack across roots, three dropped entries | none | S1, S2, S3, S4 |

## Reachability

| Rung | How this task shows it |
|------|------------------------|
| 1 — exists | `TestACallNamesAnAllowedRootAndUsesItsLedger` |
| 2 — something selects it | `cmd/mrw/main.go` passes the resolved list to `mcp.Serve`; §389 drives the built binary, and S6's mutant turns it red |
| 3 — the caller can discover it | the `root` property in both tool schemas and the handshake sentence |
| 4 — it is used | nothing measures this yet |

## Mutation Log

## Invariants

- Without `--allow` and `MRW_MCP_ALLOW` every answer is byte-identical to today's.
- The model cannot add a root: only the launcher's flag and environment can.
- A call reads one ledger, takes one write lock, runs one check, all of its own root.

## Risks

- The handshake passes 4096 bytes once it names the roots: the roots go in the tool description, the handshake gets one sentence.
- What the test doubles do not model: the test passes the environment as a lookup function, not the process's own; §389 meets the real environment through the built binary.

## Stop Condition

The handshake cannot carry the sentence within 4096 bytes without dropping an ADR-016 clause; or an
engine package would have to change.

## Out of Scope

- Writes spanning two roots (ADR-219, Out of Scope).
- The CLI: it already takes any `--root`.

## Verification Log
