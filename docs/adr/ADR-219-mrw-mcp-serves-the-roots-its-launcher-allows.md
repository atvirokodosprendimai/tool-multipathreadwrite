# ADR-219: `mrw mcp` serves the roots its launcher allows

**Status:** Accepted
**Accepted by:** Zy, 2026-12-13, in the session that asked for it: the allow-list set by the launcher, expanded per machine, and a per-call `root` among the served roots, as this record states them; then the go for the READY lane after the PoC result. During PR #835 review Zy confirmed the handshake change for multi-root launches only, within 4096 bytes.
**Date:** 2026-12-13
**Owner:** Zy
**Spec:** None — no spec stage
**Cross-references:** ADR-004, ADR-011, ADR-016, ADR-017, ADR-018, ADR-019, ADR-031, ADR-067, ADR-075, ADR-093, ADR-111, ADR-170, `docs/adr/BACKLOG.md`
**Governs:** `internal/mcp/allow219.go`, `internal/mcp/tools.go`, `internal/mcp/mcp.go`, `internal/mcp/instructions.go`, `cmd/mrw/main.go`
**Enforced-by:** `internal/mcp/allow219_test.go::TestACallNamesAnAllowedRootAndUsesItsLedger`
**Invalidates:** ADR-019 — Fork 3 ("`mrw mcp` stays single-root") and its Served-path sentence "One process, one root, one ledger", together with the clause of T3's test that no tool declares a `root`. Decision 1 (one root per run, one ledger per that root) is kept, per call. ADR-067 Decision 4's public cache hints apply only to launches without extra roots.
**Served-path change:** `mrw mcp --allow DIR` (repeatable) and `MRW_MCP_ALLOW` name more directories the server may serve, each expanded from mrw's environment at start; `mrw_read` and `mrw_write` take an optional `root` naming one of them, and the call then runs in that root exactly as a server launched with `--root` there would. Without `--allow` and `MRW_MCP_ALLOW` a call that sends no `root` is answered as before. Both input schemas gain one property. Only a server with extra roots changes its handshake and marks its modern discovery and tool list private with zero freshness.

## Context

An agent host that has no shell, or that is told to use MCP, cannot reach a directory outside the one
root `mrw mcp` was launched with (ADR-019, pick A). The directories an agent needs beside its project
are the host's config directory and a scratch directory, and both sit at a different path on each
machine. Measured 2026-12-13 on one Linux machine, Claude Code 2.1.346, by reading
`/proc/<pid>/environ` of the five running `mrw mcp` processes: each held `CLAUDE_PROJECT_DIR` and
`CLAUDE_CONFIG_DIR`, none held a variable naming the session's scratch directory. So a second
registration with a literal `--root` does not travel between machines, and a plan addressing
`/abs/path` on the one root is refused (ADR-215), so the directory cannot be reached at all.

**The class.** Every site that decides which tree a call is answered in, found with
`git grep -n -E 'ResolveRoot\(|CheckRoot\(|func Serve\(|callToolCtx\(|callRoot\(' -- internal/mcp cmd/mrw ':(exclude)*_test.go'`
on `2ac106b6`: 9 lines, five sites. `ResolveRoot` and `CheckRoot` choose and guard the launch root
(unchanged); `mrw mcp`'s action hands it to `Serve`, which hands it to every call through
`callToolCtx`; `callRoot`, new here, is the one place a call's root is chosen. Left out on purpose:
the CLI (`--root` already reaches any checkout, ADR-018 leaves it unguarded) and the engine packages,
which keep taking one root per run.

## Existing Primitives Audit

- **`mcp.ResolveRoot` / `mcp.CheckRoot` (ADR-011, ADR-018):** the launch root and its guard. **Reused
  unchanged**: the primary root is chosen as before, and an allowed root is explicit, so ADR-018's
  rule that a named root is honoured covers it.
- **`state.Dir(root)` and the pending store (ADR-004, ADR-031):** one state namespace per resolved
  absolute root already exists, and acks are held per root. **Reused**: a call that runs in root B
  reads B's pending acks and the ledger of B's checkout, so an ack served under B licenses nothing
  under A without new code (`TestAWriteCannotSpendAnotherRootsLedger`, ADR-019's Enforced-by, still
  holds). The ledger and the write lock are keyed by checkout top (ADR-161 Decision 14): when an allowed
  root lies inside the primary's checkout, both share that ledger, which licenses only the same file.
- **The write lock (ADR-075):** per checkout. **Reused**: a call in B takes B's lock.
- **ADR-093's undeclared-argument refusal:** **reused**. `root` is declared in both schemas, so an
  older server refuses it by name rather than ignoring it.
- **`rooted.IsRooted` and `filepath.IsAbs`:** `IsRooted` stays the test for refusing a rooted plan
  path. It is **not** reused here: on Windows it accepts `C:dir`, `\dir` and `/dir`, which name a
  place relative to the current drive or its working directory. An allowed root must be fully
  qualified, which is what `filepath.IsAbs` answers (found by the review of PR #835).

## Decision

1. **The launcher, never the model, names the extra roots.** `mrw mcp --allow DIR`, repeatable, and
   `MRW_MCP_ALLOW`, a list split by the OS path-list separator, flag entries first. Each entry has
   `$VAR` and `${VAR}` expanded from mrw's own environment at start. An entry whose variable is unset
   or empty, that is not absolute after expansion, or that is not a directory is dropped and named on
   stderr as `mrw mcp: not serving ENTRY: REASON`; each kept one is announced as
   `mrw mcp: also serving DIR`. The server starts either way. The expanded path must name a directory before cleaning.
   If cleaning would select a different directory (for example through a symlink followed by `..`),
   the server drops that entry too. The file engine must accept the cleaned spelling, including
   on Windows where the OS can silently discard a trailing dot or space. An expanded path must be
   valid UTF-8 to round-trip through JSON. The primary spelling is already served and each extra
   spelling is listed once.
   Only `$NAME` and `${NAME}` expand: an entry holding any other `$` (`$1`, `$$`, `$@`, an
   unclosed `${`) is dropped, since `os.Expand` would turn it into a directory nobody wrote. A flag
   value is one directory, commas included.
2. **Both tools take an optional `root`**, a string: the primary root as the startup line prints it, or
   one of the allowed roots as listed. Omitted or null, the call runs in the primary root as before. Any other
   value is refused as a tool error before anything is served, acknowledged or written, and the
   refusal lists every root this server serves and says only the launcher adds one. With extra roots,
   the refusal and the descriptions use JSON arrays so even names containing commas are unambiguous.
3. **A call runs wholly in its root**: path resolution, the ledger, pending acknowledgements, the write
   lock and the check are that root's, as for a server launched with `--root` there. A plan never
   spans two roots.
4. **The surface describes this launch.** The single-root handshake stays byte-identical. When the
   launcher allows extra roots, the instructions replace the claim of one fixed checkout with a
   reminder to send `root` on each call. Both fit the 4096-byte bound (ADR-037). Each tool's `root`
   description lists the extra roots and says only the launcher adds them (`mrw mcp --allow DIR`
   or `MRW_MCP_ALLOW`). Extra roots make both the instructions and the tool list specific to this
   launch. Modern `server/discover` and `tools/list` then carry `cacheScope` `private` and `ttlMs` 0
   so clients have no permission to share the paths or reuse stale launch information. Without extra
   roots the hints stay `public` and 3600000, and legacy answers still carry neither field.

What would make this fail: a call naming B whose read, ack or write lands in A, or a root the launcher
did not allow being served. `TestACallNamesAnAllowedRootAndUsesItsLedger` (sixteen cases, three more on Windows, through
`Serve`) and contract §389 (the built binary with both a flag and a path list in the environment) each produce both.

## Alternatives Considered

- **A second registration per directory (ADR-019 pick A):** works today and needs no code. Rejected as
  the answer because the paths differ per machine and per host configuration, and one server per
  directory multiplies the tool names a model has to choose between.
- **MCP `roots/list`:** the client names the roots. Rejected: a scratch directory is not a root any
  host sends, and ADR-019's readings saw no client send it.
- **Choosing the root from an absolute path inside the specs or the plan:** rejected. It needs every
  address form (specs, `files_from`, `paths`, plan headers, foreign formats) parsed for a root before
  the engine sees it, and a path that two roots contain would need a tie rule.
- **A per-call `root` with no allow-list:** rejected, as in ADR-019: the model could widen its reach.

## Component / Boundary Impact

None — internal to `internal/mcp` and the `mrw mcp` subcommand of `cmd/mrw`. The engine packages
(`internal/read`, `internal/apply`, `internal/plan`, `internal/seen`, `internal/check`,
`internal/state`) are unchanged: each still receives one root per run.

## Wiring & Contract Changes

| Surface | Change | Producer | Consumer(s) |
|---------|--------|----------|-------------|
| `mrw mcp` flag | `--allow DIR`, repeatable | `cmd/mrw/main.go` | a host registration |
| environment | `MRW_MCP_ALLOW`, a path list | the launcher | `mcp.ResolveAllowed` |
| `mrw_read`, `mrw_write` input schema | optional `root` (string or null), compared exactly as published; its description says to repeat it on every follow-up call | `internal/mcp/mcp.go`, `internal/mcp/allow219.go` | MCP hosts and models |
| startup lines on stderr | `also serving DIR`, `not serving ENTRY: REASON` | `cmd/mrw/main.go` | the host log |
| modern caching hints | private with zero freshness for extra roots | `internal/mcp/mcp.go` | MCP clients |
| handshake | a server with extra roots tells callers to repeat `root` | `internal/mcp/instructions.go` | MCP hosts and models |
| `root` property description | names `--allow DIR`, `MRW_MCP_ALLOW` and the allowed roots | `internal/mcp/allow219.go` | MCP hosts and models |

No receipt key changes (ADR-111): a refusal is an ordinary tool error.

## Inter-task Contracts

None — one task.

## Implementation

`tasks/README.md`; one task, `tasks/T1-allow-list-and-the-root-argument.md`.

## Consequences

- **Positive:** one registration serves the project and the directories beside it on every machine,
  each by its own ledger; the model cannot widen what it reaches.
- **Negative:** a model now has one more argument to get right, and a root it names must be spelled as
  listed.
- **Neutral:** the legacy `tools/list` transcript gains both `root` properties and a reminder on
  `mrw_read` to repeat the root when continuing a read. The single-root handshake stays
  byte-identical. Calls that omit `root` still use the primary root.

## Out of Scope

- A plan that writes into two roots at once (permanent: boundary: one root per call keeps one ledger and one write lock per transaction, ADR-019 Decision 1).
- Discovering the host's scratch directory by itself (permanent: boundary: mrw reads no host's variables of its own accord; the launcher names what it allows).
- Choosing a root from an absolute path in the specs or the plan (permanent: boundary: Alternatives; a root is named once per call, by `root`).

## Risks

| Risk | Likelihood | Impact | Mitigation |
|------|------------|--------|------------|
| A launcher allows something broad (`$HOME`) | Med | Med | Honoured, as ADR-018 honours a named root; the startup line names it |
| A model sends `root` spelled differently from the list | Med | Low | Refused, the refusal lists the exact spellings |
| A model never reads the `root` description | Med | Low | The call still runs in the primary root; a wrong `root` is refused with the list |

## Rollback

Remove `--allow` and `MRW_MCP_ALLOW` from the registration: the server is single-root again. Reverting
the code removes the `root` argument; a caller still sending it is refused by ADR-093.

## Follow-ups

- [ ] None.
