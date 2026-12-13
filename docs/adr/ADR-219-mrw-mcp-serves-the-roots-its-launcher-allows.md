# ADR-219: `mrw mcp` serves the roots its launcher allows

**Status:** Draft
**Date:** 2026-12-13
**Owner:** Zy
**Spec:** None — no spec stage
**Cross-references:** ADR-011, ADR-016, ADR-018, ADR-019, ADR-031, ADR-075, ADR-093, ADR-170
**Governs:** `internal/mcp/root.go`, `internal/mcp/tools.go`, `internal/mcp/schema.go`, `internal/mcp/instructions.go`, `cmd/mrw/main.go`
**Enforced-by:** `internal/mcp/allow219_test.go::TestACallNamesAnAllowedRootAndUsesItsLedger`
**Invalidates:** ADR-019 — Fork 3 ("`mrw mcp` stays single-root") and its Served-path sentence "One process, one root, one ledger"; Decision 1 (one root per run, one ledger per that root) is kept, per call.
**Served-path change:** `mrw mcp --allow DIR` (repeatable) and `MRW_MCP_ALLOW` name more directories the server may serve, each expanded from mrw's environment at start; `mrw_read` and `mrw_write` take an optional `root` naming one of them, and the call then runs in that root exactly as a server launched with `--root` there would. Without `--allow` and `MRW_MCP_ALLOW` nothing changes.

## Context

An agent host that has no shell, or that is told to use MCP, cannot reach a directory outside the one
root `mrw mcp` was launched with (ADR-019, pick A). Measured 2026-12-13 on the owner's Linux machine,
Claude Code 2.1.346: every running `mrw mcp` process holds `CLAUDE_PROJECT_DIR` and `CLAUDE_CONFIG_DIR`
in its environment and no variable naming the session's scratch directory. The directories an agent
needs beside the project (the host's config directory, a scratch directory) are at a different path on
each machine, so a fixed second registration with a literal `--root` does not travel between machines.
A plan addressing `/abs/path` on the one root writes `<root>/abs/path` (`known/mrw-mcp-abs-path`).

## Decision (Draft)

1. The launcher, never the model, names the extra roots: `mrw mcp --allow DIR`, repeatable, and
   `MRW_MCP_ALLOW`, a list split by the OS path-list separator. Each entry has `$VAR` and `${VAR}`
   expanded from mrw's own environment at start. An entry whose variable is unset or empty, that is
   not absolute after expansion, or that is not a directory, is dropped and named on the startup line;
   the server still starts.
2. Both tools take an optional `root`: the primary root or one of the allowed roots, spelled as the
   startup line and the tool description print it. Omitted means the primary root, as today. Any
   other value is refused before anything is served, acknowledged or written, and the refusal lists
   the roots this server serves.
3. A call runs wholly in its root: path resolution, the ledger, pending acknowledgements, the write
   lock and the check are that root's, as for a server launched with `--root` there. A plan never
   spans two roots; an ack served under one root licenses nothing under another.

**What shows it works:** a server launched on root A with `--allow B` reads `x` with `root: B`, the
ack licenses a write to `x` with `root: B`, which lands in B; the same write without `root` is refused
in A; `root: C` is refused naming A and B.

**How it may fail:** the handshake grows past its 4096-byte bound once it names the roots; an entry a
launcher writes too broadly (`$HOME`) is honoured, because a named root is stated intent (ADR-018).

## Alternatives Considered

- **A second registration per directory (ADR-019 pick A):** works today and needs no code. Rejected as
  the answer because the paths differ per machine and per host configuration, and one server per
  directory multiplies the tool names a model has to choose between.
- **MCP `roots/list`:** the client names the roots. Rejected for now: a scratch directory is not a root
  any host sends, and ADR-019 measured no client sending it.
- **A per-call `root` with no allow-list:** rejected, as in ADR-019: the model could widen its own reach.

## Wiring & Contract Changes

| Surface | Change | Producer | Consumer(s) |
|---------|--------|----------|-------------|
| `mrw mcp` flag | `--allow DIR`, repeatable | `cmd/mrw/main.go` | a host registration |
| environment | `MRW_MCP_ALLOW`, a path list | the launcher | `mcp.ResolveAllowed` |
| `mrw_read`, `mrw_write` input schema | optional `root` (string) | `internal/mcp/schema.go` | MCP hosts and models |
| startup line on stderr | names the allowed roots and each dropped entry with its reason | `cmd/mrw/main.go` | the host log |
| handshake instructions | one sentence on `root` | `internal/mcp/instructions.go` | MCP hosts |

## Implementation

`tasks/T1-allow-list-and-the-root-argument.md`, lane PoC.

## Out of Scope

- A plan that writes into two roots at once (permanent: boundary: one root per call keeps one ledger and one write lock per transaction, ADR-019 Decision 1).
- Discovering the host's scratch directory by itself (permanent: boundary: mrw reads no host's variables of its own accord; the launcher names what it allows).

## Rollback

Remove `--allow` and `MRW_MCP_ALLOW` from the registration: the server is single-root again. Reverting
the code removes the `root` argument; a caller still sending it is refused by ADR-093.
