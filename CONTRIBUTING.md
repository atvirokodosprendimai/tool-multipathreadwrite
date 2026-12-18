# Contributing

## Prerequisites

| for | you need |
|---|---|
| building and testing | **Go 1.27.5 or newer** (the version in `go.mod`), no cgo. CI and the release build with exactly that version (every CI job reads it from `go.mod`), `scripts/static.sh` runs its `go` commands and `gofmt` under it (`GOTOOLCHAIN` from `go.mod`), and the release drill pins the binary it installs the same way; a newer local `go` is fine for `go test`. One module dependency today, `urfave/cli/v3`; a new one needs an ADR saying why the standard library and the existing dependency cannot serve, and `govulncheck` (in `scripts/static.sh`) stays clean. |
| the Stage 9 test in a clone with tag `v1.93.0` | Its [recorded builds](bench/stage-9/builds.md) use Go 1.27.4 with `GOPROXY=off`. Have that compiler and the module dependencies cached. On a POSIX shell, run `GOTOOLCHAIN=go1.27.4 "$(go env GOROOT)/bin/go" version` from the repository root while online to make the historical compiler available. |
| `scripts/measure.sh` | **bash**, **git**, **awk**, and a POSIX userland (`sed`, `tr`, `wc`, `mktemp`, `rm`, …). No `bc`: it was `measure.sh`'s only user and `bc scale=1` truncated the ratios. It builds its own binary from the working tree and stamps the commit — unless `MRW` names one, and then the header says the binary came from elsewhere, because the commit describes only the fixtures and the file list. |
| `scripts/contract.sh` | the same, plus **python3** (JSON, throughout), **perl**, **jq**, **shasum**, **pgrep** and **seq** (not POSIX). ⚠ This row has been wrong four times: it listed `bc`, which nothing needs; it omitted `python3`, which is mandatory; "a POSIX userland" covered `seq`, which is not in POSIX; and it carried counts — 86 python3 lines, 21 `seq` lines — of which the first was 94 by the time anyone re-counted. The counts are gone rather than corrected: a number in prose beside a script goes stale in the very commit that changes the script, and no reader of this row was ever going to act on it. It names the NON-baseline commands and says "a POSIX userland" for the rest rather than pretending to enumerate every `sed` and `wc` — an incomplete list that reads as complete is what made the earlier versions misleading. |
| either script on Windows | **WSL** or **Git Bash**. They are POSIX shell, not PowerShell. The binary itself is native. |
| a **regex address** in Git Bash | `MSYS_NO_PATHCONV=1 mrw …` or `MSYS2_ARG_CONV_EXCL='*' mrw …` on the one command, not an export (it reaches every later command), or PowerShell/WSL. MSYS rewrites `f.go:/re/` before mrw starts and quoting does not stop it — see the README's "Git Bash on Windows mangles a regex address". |
| a clone on Windows | nothing extra up to a clone root of 138 characters: every tracked path is 120 characters or fewer, and `TestNoTrackedPathIsLongerThan120` keeps it so. A deeper root needs `git clone -c core.longpaths=true`. A record from 2026-10-20 on keeps its tasks in `docs/adr/ADR-NNN/tasks/`, the slug on the record file only, so the budget no longer trades against a record's name. |

## The gates

The authoritative list is `AGENTS.md`, §Build and check: CI runs those gates on every push and pull
request, and a release publishes nothing until they are green. Run each one locally on its own before
you push — `go test ./...`, `./scripts/contract.sh` and the static gate `./scripts/static.sh` among
them. This file keeps what a person needs around them — the platform notes below, and why an exit
code is never read through a pipe — and does not carry a second copy of the list, which is how the two
drifted apart once (the opencode plugin gate was here and not there, 2026-09-29).

Besides Go, the static gate runs ruff, shellcheck, actionlint and knip over what is not Go (ADR-147),
so it needs ruff and shellcheck on `PATH` and `npm ci` run in `cmd/opencode/mrw-plugin`; it names
each install when one is missing, and `.claude/rules/static-analysis.md` gives the versions.

Go builds and tests run on **Linux and Windows** in CI; `contract.sh` runs on
Linux, because it drives a POSIX shell.

For a bounded local run on macOS or Linux, use `python3 scripts/test-fast.py`. It runs the
existing four-slot oracle pool beside the remaining Go tests in separate processes, with two
Go runtime workers per process and two package workers per command. Both groups must pass;
a timeout stops their process groups. This is an optional alternative for local iteration;
the declared `go test ./...` gate and the CI test matrix stay in place. More `t.Parallel()`
is unsafe for tests that share environment variables, signals or injected test hooks.

The Windows shell boundary has its own small suite,
`cmd/mrw/shell_windows_test.go`: it builds the real binary and drives it through
PowerShell, so exit statuses, drive-letter paths and a plan file the *shell*
wrote are asserted where a Windows caller meets them. It is deliberately
narrower than `contract.sh` — only the promises the shell takes part in — and it
**fails rather than skips** when no shell is found, because a skip there is
indistinguishable from a pass, and that invisibility is what cost three defects
before it existed.

**Never read an exit code through a pipe.** `./scripts/contract.sh | tail -5`
reports `tail`'s status, not the script's — a red run reads as green. Capture the
output and check `$?`, or let the command stand alone.

## What a change needs

- **A new promise needs a contract row.** `scripts/contract.sh` asserts each
  claim by making it go wrong on purpose. A row that passes without exercising
  anything is the defect class this file exists to prevent — see the `skip()`
  helper, used where the trigger is a permission bit that root ignores.
- **A durable decision needs an ADR** under `docs/adr/`: a change to a public
  contract, an exit code, persistent state, or a trust boundary. Bounded
  implementation does not.
- **Doc comments on exported identifiers**, starting with the name; a package
  comment per package; a short *why* comment on anything non-obvious. Comments
  that restate the code are noise.
- **One logical change per commit.** The message says why, not what.

## Reproducing the numbers in docs/measure.md

```sh
./scripts/measure.sh
```

It builds its own binary from the working tree and stamps the commit, so the
figures always name what produced them — and when `MRW` supplies a binary from
somewhere else, the header says that too. **Re-run it rather than quoting the
table** — the ratios track how large this repository's own files are, and they
have moved by a third within a day.

**The units are interface calls and bytes.** `measure.sh` does not measure model turns,
API requests, task cost or wall-clock performance. Shape D counts M reads plus N edits
against one batched read and one write. A host may issue several tool calls in one model turn.
Actual agent-task outcomes are recorded separately in [docs/bench/RESULTS.md](docs/bench/RESULTS.md).

Earlier model × score readings live in [docs/model-benches.md](docs/model-benches.md).
Caller practices are in [BESTPRACTICES.md](BESTPRACTICES.md), host setup in
[docs/agents.md](docs/agents.md), and upgrades in [UPDATE.md](UPDATE.md).
The authoritative repository check list remains [AGENTS.md](AGENTS.md).

## Releasing

Push a strict `vX.Y.Z` tag:

```sh
git tag v0.1.0 && git push origin v0.1.0
```

The tag filter on `push` is a glob and cannot express "digits only", so a `check`
job re-matches with a regex and everything downstream gates on it —
`v1.2.3-rc1` builds nothing. Five targets cross-compile (linux and darwin on
amd64 and arm64, windows on amd64) and publish as raw binaries, conventional
archives, and a `SHA256SUMS.txt`.

The README **Status** line names the **tagged** SHA (`v1.102.0` is `dff1e661`),
never a later squash or docs commit. Bump it only when a new tag is cut.

## Licence

By submitting a new contribution for inclusion in mrw, you agree to license it
under the [Apache License, Version 2.0](LICENSE). Earlier contributions made
under MIT retain their [original notice](NOTICE).
