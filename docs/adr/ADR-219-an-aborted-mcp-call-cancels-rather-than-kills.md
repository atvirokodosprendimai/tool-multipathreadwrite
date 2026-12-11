# ADR-219: OpenCode requests cancellation and waits for the MCP receipt

**Status:** Accepted
**Accepted:** 2026-12-06 by Zy — agreed change-set item "Fix 2" of the 2026-12-06 write-path audit: cancel an in-flight MCP write instead of killing its child
**Date:** 2026-12-06
**Owner:** Zy
**Spec:** None — no spec stage
**Cross-references:** ADR-067, ADR-089 (Decision 3 amended), ADR-121, ADR-128, ADR-187, ADR-205
**Governs:** `cmd/opencode/mrw-plugin/src/index.ts`
**Enforced-by:** None — the OpenCode CI job runs `cmd/opencode/mrw-plugin/test/smoke.test.mjs`, including "cancelling a running write cancels the check and still answers".
**Served-path change:** A cancelled OpenCode write returns its receipt if available, so callers can tell whether edits landed.

## Context

ADR-089 Decision 3 ends an aborted plugin call by killing its child. For the CLI tools that is the
right shape: the child runs one subcommand and the caller sees its exit code. For the MCP tools it
is not: their child is `mrw mcp` serving a write that may already have landed. Killing that child
mid-landing leaves the tree in a state no receipt can describe — `mrw_write` can land a file and
then run a check, and a kill during the check discards the receipt that would have said the tree is
changed and unverified. The server already carries the better tool: `notifications/cancelled`
(ADR-067, ADR-121, ADR-128), and the audit of 2026-12-06 verified the race away: the serve loop
dispatches each stdin line to a goroutine and registers the call — ADR-121's `released` gate —
before it reads the next line, so a cancel the plugin writes right after its request can never be
processed before the call exists.

## Existing Primitives Audit

- `mrw mcp` cancels a running call on `notifications/cancelled` (ADR-121, ADR-128): the call's
  context is cancelled, a running check is stopped, and — for a write — the call still answers with
  its receipt, the check reported interrupted (ADR-205: a check that ran and did not pass leaves
  the call not an error).
- The plugin's `mcp` helper spawns `mrw mcp` per call; its stdin is the pipe the cancel must ride.
- opencode's `ToolContext.abort` aborts the plugin call on the host side; nothing says the child
  must die with it.

## Decision

1. The plugin's `mcp` helper spawns `mrw mcp` without a kill signal and keeps the child's stdin
   open. On `ToolContext.abort` it writes `notifications/cancelled` naming the request id to the
   child's stdin and starts a bounded grace timer (10 s).
2. The plugin closes stdin when the answer arrives. If a write has already landed, the
   receipt identifies the applied files and records an interrupted check. A call cancelled
   before dispatch never starts the process.
3. The plugin gives the server ten seconds to exit after a cancellation or a response,
   whichever happens first. If it has to stop the server, it returns any receipt already
   received. Without a receipt it reports the tree state as unknown and asks the caller
   to inspect the files before retrying.
4. The CLI tools keep ADR-089 Decision 3's kill-on-abort: their child runs one subcommand whose
   verdict is its exit code. Decision 3 is amended so the kill clause holds for the CLI tools only.

## Alternatives Considered

- **Kill on abort, as before.** Rejected: it discards the receipt of a write that landed and whose
  check was interrupted, and replaces a true answer with no answer — the shape ADR-072 exists to
  prevent (the receipt agrees with the tree).
- **Do not handle abort at all.** Rejected: the call would hang until the check's own deadline, or
  forever if the check never ends, leaving the host's abort unheeded.
- **Reject the plugin promise on abort and leave the child running.** Rejected: the host retries
  and the child keeps landing; the caller gets no receipt either way.

## Component / Boundary Impact

`cmd/opencode/mrw-plugin/src/index.ts` only. No Go package changes; the server's cancel path is
already what this change rides on.

## Wiring & Contract Changes

None on the mrw binary. Between plugin and child, the abort path gains one new wire message:
`notifications/cancelled`. An old binary that ignores it finishes the call on its own; the grace
timer is the backstop.

## Consequences

- Cancelling a check after a write lands preserves the receipt and identifies the interrupted check.
- A stalled server cannot delay the call indefinitely after cancellation or after sending a receipt.
- The cancel cannot be lost to a race: registration precedes the next stdin line (Context).

## Out of Scope

- CLI signal handling (permanent: boundary: the plugin owns only its own child process)
- Host cancellation before the signal reaches the plugin (permanent: boundary: OpenCode owns the host signal)

## Risks

| Risk | Likelihood | Impact | Mitigation |
|------|------------|--------|------------|
| An old binary ignores the cancel notification | Low | Medium | Return its receipt if available. Stop the process after ten seconds. |
| The grace timer races the answer | Low | Low | A receipt received before the deadline survives a forced shutdown. Without one, inspect the tree. |
| The host aborts before the request is written | Low | Low | The plugin checks the signal before dispatch |

## Rollback

Revert the plugin change; the CLI tools and the server's cancel path are untouched.
