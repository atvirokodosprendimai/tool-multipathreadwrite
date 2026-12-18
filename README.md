# mrw — multi-path read and write

mrw is a command-line tool for reading and editing files in batches. It is designed for
coding agents, and you can also use it directly in a terminal.

Read the parts you need, then put the changes in one plan. mrw validates the whole plan
before changing any file, including checking that it has read the existing lines you want
to edit. If validation fails, no files change. The output tells you what happened to each edit.

**Status: stable at v1.101.0 (2026-12-18), the tag cut from `cd4d34f8`.**
All 59 [release validation probes](docs/break/campaign-v1.101.0.txt) returned the same exit codes as v1.100.0.
See [updating mrw](UPDATE.md) when choosing or upgrading a binary. Keep a benchmark's chosen version pinned.

## Quick start

On macOS or Linux with Homebrew:

```sh
brew install atvirokodosprendimai/tap/mrw
```

For release downloads, Windows or `go install`, see [Install](#install).
Once `mrw` is on PATH, try a two-file edit in a disposable directory. These commands use a POSIX shell:

```sh
demo_dir=$(mktemp -d)
cd "$demo_dir"
printf 'hello\n' | mrw write --no-check --create first.txt
printf 'hello\n' | mrw write --no-check --create second.txt
mrw read first.txt second.txt
```

Save this as `change.plan` with your editor or the host's file tool. A plan file is input to mrw:

```text
@@ first.txt 1 replace
hello, world
@@ second.txt 1 replace
hello, world
```

Apply the plan and read the result:

```sh
mrw write --no-check change.plan
mrw read first.txt second.txt
```

Both files now contain `hello, world`. The write reports a result for each edit.
This demo uses `--no-check` for disposable text files. For real code, configure your project's
checker and [verify the final tree](docs/agents.md#queue-code-edits-then-check-the-final-tree).

## What mrw checks

- **The lines are known.** Existing text needs a current read licence; a file mrw just wrote is wholly known, though a number alone is refused on a line no read has shown since the write.
- **The plan can apply.** A validation failure leaves every file unchanged. Filesystem failures during the actual write are reported separately under [Safety](#safety).
- **The result is visible.** The receipt names the edits and files, with failures and any check results.

mrw does not understand whether your code is correct. Your tests and linters still need to run;
a successful write is not a substitute for them. Batching can reduce separate tool calls, but
that alone does not establish lower task cost or faster completion. See the
[benchmark results and limits](#swe-bench-verified-results-and-limits).

## Find the right guide

- [Command reference](#command-reference): expand the full read/write syntax, checks, exit codes and integrations below.
- [Best practices](BESTPRACTICES.md): everyday use of an installed binary.
- [Agent setup](docs/agents.md): host instructions, skills and compaction hooks. Start an agent session with `mrw instructions --core`.
- [Updating](UPDATE.md): release assets, Homebrew, Go installations and version checks.
- [Contributing](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md): changing this repository and running its checks.


## Command reference

Expand this section for installation options, command syntax, safety rules and integrations.
The full reference stays here so existing links and recorded acceptance checks keep working.

<details>
<summary>Full command reference</summary>

## Install

```sh
OS=$(uname -s | tr '[:upper:]' '[:lower:]')   # linux | darwin
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -fsSL -o mrw \
  "https://github.com/atvirokodosprendimai/tool-multipathreadwrite/releases/latest/download/mrw-${OS}-${ARCH}"
chmod +x mrw && ./mrw version
```

Windows: `mrw-windows-amd64.exe`. Every release also carries archives
(`mrw_<os>_<arch>.tar.gz` / `.zip`) and a `SHA256SUMS.txt`.

Two other ways in:

- **Homebrew** (macOS and Linux, amd64 and arm64): `brew install atvirokodosprendimai/tap/mrw`. The
  tap's formula is generated and pushed by CI from the release's four archives and their checksums
  (ADR-172), so it serves the published binary; `release-smoke-brew.yml`, run by hand after a release,
  installs from the tap and checks the binary against `SHA256SUMS.txt`.
- **`go install`** (Go 1.27.5 or newer, `go.mod`):
  `go install github.com/atvirokodosprendimai/tool-multipathreadwrite/cmd/mrw@latest`, or `@<tag>`, or
  `@<commit>`. That build is compiled by your Go and carries no release stamp: `mrw version` reports
  the module version Go recorded for it, the tag or a pseudo-version ending in the commit
  (`vX.Y.(Z+1)-0.<time>-<commit>`, the commit after vX.Y.Z). `--check-latest` judges it by that from
  the first release after v1.78.0 (ADR-183); v1.78.0's own binary answers `cannot be compared` for it.

`mrw version` prints the same string `-v` / `--version` already print. Extra
arguments are usage (exit 2). `mrw version --check-latest` also asks GitHub for
the latest release and says whether this mrw is current, newer or older: exit 1
when a newer release exists, 2 when it could not ask. A `go install …@<commit>`
build is judged by the release its commit follows, and is a commit after it
(exit 0) unless a later release exists (ADR-183); a checkout build is named
without a verdict, exit 0. It is the only network call mrw makes, and only that
flag makes it (ADR-149).

`mrw instructions` prints the contract from the binary: use mrw always and plan
the activity, the two rules that produce most refusals, and the traps that make
a red run look green. Exit 0. One flag, `--core`, prints the eight rules that matter
most in under 300 words (ADR-141). `mrw --instructions` is refused, exit 2,
with a message naming `mrw instructions`; so is any other undefined flag that is
exactly the name of a subcommand of the command it was given to.

### Tools beside mrw

mrw is one static binary and needs nothing else to read, search or write: the `.gitignore` walk, the regex
search and the JSON paths are its own code, so no `git` binary is called for them. Two features run another
program, and a few tools make an agent's session shorter:

| Tool | What uses it | Without it |
|------|--------------|------------|
| [`ast-grep`](https://ast-grep.github.io/) | `--ast-grep PATTERN` (read), `--ast-grep … --rewrite …` (write), `ast_grep` / `rewrite` on MCP | those flags exit 2: `ast-grep: not found on PATH`; everything else works |
| a POSIX `sh` | the project's check (`write --check`), `mrw check`, `--then`, `--then-sh` | the check reports it could not start; on Windows mrw falls back to the `sh.exe` Git for Windows installs beside `git.exe` (ADR-082) |
| `rg`, or any searcher | `--files-from -`, when your own index beats a walk | use `--grep`, which walks and serves in one call |
| `jq` | nothing in mrw; reading a `--json` receipt or `mrw read --json` from a script | read the human receipt |

Install ast-grep with `brew install ast-grep`, `npm install -g @ast-grep/cli` or `cargo install ast-grep --locked`.
mrw looks for the binary named `ast-grep`, not its `sg` alias. Checked with ast-grep 0.51.0 on 2026-10-27: a
read and a `--rewrite` write both work, and with no `ast-grep` on PATH the read exits 2 naming it.

### Tell your agent to use it

An agent with mrw on its PATH still reaches for `cat`, `grep` and its own Edit tool unless its standing
instructions say otherwise. Put a short trigger — *use mrw always: one read of every site, one plan, one
write* — in the file its host loads every session (`CLAUDE.md`, `AGENTS.md`, a Cursor rule), say "always"
rather than a threshold, and point at `mrw instructions --core` instead of copying the contract. Brief a
subagent with the commands, not the word. In a sandbox, export `XDG_STATE_HOME` to a writable directory
first. [docs/agents.md](docs/agents.md) has the trigger, the brief and the evidence behind each.

A host that loads skills can be handed the same rules as a skill: `mrw --skill` prints mrw's Agent Skills
`SKILL.md`, and `mrw --skill --dir DIR` installs it as `DIR/mrw/SKILL.md` in the folder the host reads skills
from (on one Mac on 2026-10-22: `~/.claude/skills`, `~/.codex/skills`, `~/.cursor/skills`,
`~/.agents/skills`; your host's documentation says which). It replaces only a skill it wrote, so run it again
after upgrading mrw. Add it beside the trigger, not in its place: a host loads a skill when it judges it
relevant, and nothing measured says it does for a routine edit (ADR-168). `mrw --help` opens with this line.

**What allowing mrw allows.** mrw runs as you. A harness rule that allows it (`Bash(mrw:*)` or its equivalent)
allows writes to any file you can write, under any `--root` it is given, and the shell the project declares
(`mrw check`, `write --check`, `--then NAME`); a host's
per-path rules for its Edit and Write tools do not reach it. `--then-sh` and `mrw run` run a command the caller
wrote and are off unless `MRW_SHELL=on` is in
mrw's environment, so with it unset no command written on mrw's command line reaches a shell. That is not
containment: mrw writes any file its user can, `.quality-harness.json` and the files a check runs included, so an
agent allowed mrw can still change what the declared check runs and trigger it with a code write. mrw's own
refusals — `.git`, its state, a link that leaves the root — keep a plan honest, not an agent contained.
Contain an agent with the host's sandbox or the operating system's permissions, or allow mrw only where you
would allow every write ([docs/agents.md](docs/agents.md) §7, ADR-168, ADR-174).

### From source

Go 1.27.5 or newer (`go.mod`). One dependency, no cgo:

```sh
go build -o bin/mrw ./cmd/mrw          # Linux, macOS
go build -o bin/mrw.exe ./cmd/mrw      # Windows
```

`go test ./...` needs only Go. `scripts/contract.sh` and `scripts/measure.sh`
need bash (WSL or Git Bash on Windows) — see [CONTRIBUTING.md](CONTRIBUTING.md).

## Read

```sh
mrw read internal/apply/apply.go:1-40
mrw read a.go:1-8,100-130 b.go:/func Handle/,/^}/ c.go --stat
mrw read --grep 'func Handle' -C 3 --exclude vendor --exclude '*_test.go' internal/
```

A range is `3-6`, `5`, `3-` (to EOF), `-20` (from the start), `A,+N` (line `A`
plus the `N` lines after it, so `12,+2` is 12–14), `/pattern/`, or
`/start/,/end/`. `$` is the last line. In a JSON file a path — `file.json:$.a.b`,
`$.a[0]`, `$["k"]` — serves and licenses the lines of that one value; a path that is not
there, or a file that is not one JSON document, is a range not served (exit 1), and a plan
refuses the form, so read it and address the lines (ADR-155). Output ranges print as `@@ 3-6`, which is
the address a write plan takes. A ranged read also serves, and licenses, the line after each range that
ends before the file does (ADR-161), so `f.txt:2` prints lines 2 and 3: a multi-line replace is refused
unless a line after its range was served, when the range ends before the last line, and this is that line.
Quote a JSON path for the shell: pwsh 7 takes `'t.json:$["k"]'`, Windows PowerShell 5.1 needs `'t.json:$[\"k\"]'`,
cmd needs `"t.json:$[\"k\"]"`, and Git Bash and other POSIX shells take single quotes; an unquoted `[0]` is a glob (ADR-157).

`--json-path EXPR[,EXPR…]` takes a few fields out of a JSON file, or of `-` for piped output, as one line each,
`EXPR = VALUE`, the value compacted: `mrw read --json-path '$.name,$.scripts.build' package.json`, or
`CMD --json | mrw read --json-path '$.a,$.b' -`. A path address of single-line JSON serves the whole line; this does not.
A projection licenses nothing and records nothing, so read the path address (`package.json:$.scripts.build`) before editing
the value; an expression the document lacks prints `NOT FOUND`, a file that is not one JSON document prints `NOT JSON`, and
either exits 1. It takes `--max-cols` and `--max-chars`, and `--json` for a named file (on `-` it is refused), and refuses the flags that serve lines, `-N` included (ADR-178). Quote
the expressions as above.

`--root DIR` (or `-C DIR`) is `mrw`'s own flag and goes before the subcommand: `mrw --root DIR read …`. Most
subcommands also take it after the verb; `read` does not, because its own `-C` is context, and a `read --root`
is refused with that spelling (ADR-165).

`--grep` walks and serves in one call. A named directory is walked; with no
paths the walk starts at `--root`. `--exclude GLOB` is repeatable and matches
both the root-relative path and the basename — that is what makes `'*_test.go'`
work at any depth. Inside a git checkout it skips what `.gitignore` and
`.git/info/exclude` ignore, and any walk skips a binary file; a `-- skipped:`
line counts them, and `--no-ignore` walks what they skip (a name Windows will not keep stays skipped). It does not enter a
nested repository — a directory below the checkout holding its own `.git` — as
git does not (ADR-130); a path you name inside one is walked. A `.git/` the walk meets
is skipped; one you name is walked.
On Windows, a file whose name Windows will not keep (`trail.`) or that is named for a device (`aux.txt`, `nul`) is not
served by a walk and is counted, each kind with its own words, on the `-- skipped:` line; name it to be told why
(ADR-135, #752). A directory a walk cannot list, or a file it cannot open, is `UNREADABLE`, and the read exits 1 with the rest served.
A path you name that is not there is `UNREADABLE` too, as a direct read says; one outside the root stays `REFUSED` (#764), and on
Windows so does a link that leads outside the root, dangling or not.
A link to a directory met inside the root is not followed and is counted on the `-- skipped:` line; name the directory
it leads to (ADR-138).
A link to a directory is not followed: one the walk meets is skipped, one you name is refused with
the directory to name instead — unless you spell it as an absolute path, which names the directory
it leads to — and one that leads to the root is walked as the root.

`--files-from FILE|-` is the same idea for a searcher you already trust:

```sh
rg -l 'func Handle' . | sed 's|$|:/func Handle/|' | mrw read -C 3 --files-from -
```

| flag | effect |
|---|---|
| `--stat` | length, bytes and sha only — no content, so it licenses nothing |
| `--count` | with `--grep`: each matching file's header and how many of its lines match, then a total — no content, so it licenses nothing (ADR-153). Omit `--max-cols` on a count, even when the width is zero. On MCP, send `grep` and `count: true` and omit `max_cols`. |
| `--if-changed PATH=SHA` | repeatable, one per file: each spec of PATH whose whole content still has that sha (a prefix of 8 to 64 hex digits; the 8 a header prints suffice) is answered with one line, `==> PATH  unchanged since sha SHA — N lines, B bytes not served`, instead of its text, and a changed file is served as ever. An unchanged answer records nothing, so it licenses no write, and exits 0. A guard on a file the read names but does not serve is refused, exit 2; a guard on a file a `--grep` or `--ast-grep` walk did not reach is named on `-- guard not used:` and does nothing. Not with `--count`, `--stat`, `--quiet`, `--sub` or `--rewrite`. `if_changed` on `mrw_read` does the same (ADR-169) |
| `-C N` | context around a single-pattern match |
| `--max-lines N` | cap per spec, where zero means zero: `0` serves nothing. Omit the flag for no cap. Use it instead of `\| head`, which loses mrw's exit code: what it withholds is named, and the read exits 0 with `mrw: capped: …` last on stderr: a range your own cap withheld is not one mrw could not serve (beside a missed range, a refused path or `--max-chars` reached it exits 1 `incomplete:`) |
| `--max-chars N` | write at most N characters to standard output, in whole lines, counting everything the read prints there: what does not fit is not served and not licensed, each range and file it kept back is listed on standard error, and the read exits 1 `incomplete: … ; --max-chars N reached`. `0` prints nothing. For a host whose output limit would otherwise cut the answer where it likes (ADR-165) |
| `--json` | print one JSON document: `content`, the read's standard output exactly as without `--json`, and `receipt`, the object `mrw_read` sends as `content[1]` for the same read (`observed` with each file's ranges and sha, `problems`, and `skipped`, `counts` or `matches` where the read has them), built by the same function. A refusal before the answer is `{"error": …}`; the exit code and standard error are the plain read's. Under `--max-chars` the budget bounds `content`; the JSON around it and the receipt are not charged. Content that is not valid UTF-8 is refused, exit 2, nothing recorded: read it without `--json`. Not on standard input (ADR-165) |
| `--max-cols N` | cut a line longer than N characters to a window of N centred on the first match of a pattern (the start otherwise), holding the whole match when it fits, marked `[cols A-B of L]`; a line served cut is not recorded as read, so a plan that replaces it is refused until it is read whole (ADR-137, ADR-164). `max_cols` on `mrw_read` does the same, and a line it served cut is in no checkpoint, so no ack licenses it (ADR-154) |
| `--outline` | print each file's structure instead of its lines: a `.go` file's top-level `func`, `type`, `var` and `const` declarations, a `.md` or `.markdown` file's headings outside fenced blocks, each as `A-B text` with the lines it spans. It licenses nothing: the file is hashed, no line is recorded as read. Any other file is named in one line on standard error and the read exits 1. Refused beside every flag that serves, searches or plans lines, `--max-lines` and `--max-cols`, on `-` and with an address (ADR-179) |
| `--max-matches N` | with `--grep` or `--ast-grep`: show matching lines across all the files in walk order until N have been shown, and count the rest. When matches remain unshown the answer ends `-- max-matches N reached: M more matching line(s) in K file(s) not shown` and the read exits 0 with `mrw: capped: --max-matches N reached, M matching line(s) not shown` last on stderr (a read that showed them all says nothing; with `--max-chars` reached it exits 1 `incomplete:`); a match inside a span already shown (context, the line after a range) counts as shown, so more than N lines can print; only what was shown is licensed (ADR-179) |
| `--fold` | a run of two or more non-blank lines that are identical, or identical but for digits, is its first line and `-- ×N: lines A-B like A`. The folded lines are not shown, so not licensed; a line a `--grep` matched and the line after a range are never folded away (ADR-179) |
| `--no-comments` | in a `.go` file, a run of two or more whole-line comment lines (`//` or `/* */`) is `-- … N comment line(s), A-B` and is not licensed. Trailing comments, `//go:`, `//line` and `//export` directives, the cgo preamble, the line after a range and any line a `--grep` matched stay. Other files and `-` are served whole and named once on standard error (ADR-179) |
| `--if-served PATH=SHA` | repeatable, one per file: answer a spec of PATH by `-- same as served: lines A-B at sha SHA` instead of its text when the file still has the sha you quote and the ledger reports every line of the spec shown to you in that version; nothing is recorded, a missed range is still reported (exit 1), and `--json` lists each reference as `same_as_served` (`path`, `sha`, `spans`). Only for a session alone in its checkout whose host runs `mrw seen --forget` on start, resume, clear and compaction and whose reads were made under `--max-chars` below the host's output limit: a line recorded as shown may never have reached you (ADR-179, `docs/agents.md` §8) |
| `--grep PATTERN` | serve every regexp match under the given paths (measured 2026-09-03: the walk took 0.76× the time of a `grep -rl … \| mrw read --files-from -` pipeline over this repository, ADR-007) |
| `--invert` | with `--grep`, on standard input only: `cmd \| mrw read --grep PATTERN --invert -` serves the lines that do not match, numbered as in the input, each run of them under its `@@ A-B` line and no line after a run; nothing is recorded. Beside it only `--max-lines`, `--max-cols`, `--max-chars`, `--fold` and `-N`; on a file, or with any other flag, it is refused, exit 2, before standard input is read. When no line is left it prints the header and one `!!` line and exits 1 (`mrw: no match:`). `-v` is not a flag: its refusal names this form (ADR-202) |
| `--ast-grep PATTERN` | serve every `ast-grep` hit (binary on PATH; missing is exit 2; a hang is, on unix, sent SIGTERM at 2 s and killed by 3 s if it ignores it; on Windows it is killed at 2 s). A hit in a file whose lines end in `\r` alone is reported, not served — read that file directly |
| `--exclude GLOB` | skip matching paths (needs `--grep` or `--ast-grep`) |
| `--files-from FILE\|-` | one spec per line |

A pattern that matches no file is reported by name and exits 1.

`MRW_MAX_COLS=N` in the environment is `--max-cols N` for a read that serves lines when the flag is absent (`--max-cols 0` on the command line turns it off; `--quiet`, `--sub`, `--rewrite`, `--count`, `--stat`, `--outline` and `--json-path` ignore it; a value that is not a non-negative integer is named once on standard error and ignored). A read that serves a line over 400 columns whole, with no width chosen, says so once on standard error and names `--max-cols 200` (ADR-179).

A read whose standard output is the null device (`>/dev/null`, cmd.exe's `>NUL`) is still
served and exits as usual, but records nothing in the ledger and says so on stderr (ADR-133).
That read adds no licence; it does not remove one. When every line it served in full of a file is
still licensed by an earlier read or write of the same version, under any spelling of that file,
a second stderr line names the file, and a write to those lines is judged on that licence with the
usual checks. A file it leaves unnamed may still be licensed in part; a line no read or write has
licensed is refused as unread, as after `--stat` (ADR-148). mrw cannot see past a pipe or a file,
so those record as before, and so does PowerShell's `> $null` or `| Out-Null`, which hand mrw a
pipe, as does PowerShell 7's `> NUL`. In Windows PowerShell 5.1 `> NUL` fails before mrw starts
(Out-File cannot open a device), so nothing is read. A licence means you saw the lines: an answer
sent to a file you never open licenses all the same, and mrw cannot tell.

The ledger's first line names its format and the mrw that wrote it (`#mrw-seen v5 v1.66.0 (abc1234)`). A
ledger in a format older than v4 is discarded, once, with a notice; v4 and v5 are read. A ledger in a newer
format, which only a newer mrw writes, is left untouched: nothing this mrw reads licenses a write from it, its
reads record nothing, every command that consults the ledger says it was written by a newer mrw and names
that one, and so does a write refused for an unread line (ADR-150). The writer name is information: a v5
ledger is read whoever wrote it. An mrw up to v1.65.0 compares that line byte for byte, so it still calls a
v5 ledger older and replaces it.
Inside a git checkout (a `.git` directory or file at or above the root) the read ledger is the checkout's, not the directory's: relative keys are stored from the checkout's top, so a read in `sub/` licenses a write from the top and the reverse, and the write lock is the checkout's too. Paths still resolve against the root (ADR-161 Decision 14).

**A shell glob and an address suffix do not mix.** `mrw read 'dir/*.go:1-3'`
takes the star literally and reports the path UNREADABLE; unquoted, zsh refuses
it first. Use `--grep` or `--files-from`.

## Write

A plan is a sequence of hunks. Every address resolves against the original file
— no offset arithmetic between hunks.

Every path in a plan is relative to the root. One that begins with a separator
(`/d/x`, and on Windows also `\x`) or names a drive (`C:x`, on Windows) is refused
for every op as a failed hunk, exit 1, nothing written, and the refusal names the
relative spelling when it is clear (ADR-215). A bare `@@ /x` header with no second
`/` is a plan error instead, exit 2. On macOS and Linux `\x` and `C:x` are ordinary
names. `mrw read` takes a real path, an absolute one included when it is inside the root.

```
@@ internal/apply/apply.go 42-58 replace anchor="func Apply" lines=17
        ... new lines ...
@@ internal/apply/apply.go 12 insert-after
        "sort"
@@ README.md 3-4 delete
@@ docs/new.md - create
# a new file
```

```sh
mrw write plan.mrw
mrw write --dry-run plan.mrw
mrw write --no-check plan.mrw
mrw write --terse plan.mrw
MRW_RECEIPT=quiet mrw write plan.mrw   # every write prints as --quiet; terse, or full (the default) (ADR-188)
export MRW_SHOWN=off                   # for the whole session, where a script stands between mrw and the model: reads then record no showing and a number alone needs one (ADR-218)
mrw write --json plan.mrw
mrw write -
```

A plan piped to `mrw write -` that ends with nothing in the tree (a refusal once the plan is read, a dry run, a commit that landed nothing) is kept in `<state home>/mrw-refused/`, the newest 16, beside mrw's state directory and not in it: stderr names the path (`refused_plan` under `--json`), and the caller edits that file and runs the same command with the path in place of `-` instead of sending the plan again (ADR-176).
Every `mrw write --json` receipt and every `mrw_write` structured result carries `mutation` (`none`, `partial` or `complete`): how much of the plan reached the tree, so an exit 2 can say whether resending is safe. When an MCP result ceiling leaves recovery detail out of every answer, the whole receipt is kept in `<state home>/mrw-receipts/`, the newest 16 (plus any younger than 10 s, until the next save), beside `mrw-refused/`, and the answer names it.

Ops are `replace`, `insert-after`, `insert-before`, `delete`, `create`,
`unlink`, `rename`. `@@ path - unlink` removes the path. `@@ old - rename`
with a one-line dest body moves it, edited first when the plan also edits it; on a filesystem that folds case it may change only the case of the name (`a.txt` → `A.txt`, ADR-129). A moved symbolic link's destination entry reports no content, since the write does not read the link's target to report it (the human receipt prints `sha -` for it), and the move records no licence at the link's new path (#712). Only `delete` may carry no body among
the line-range ops: a lost body reads like one never written, so an
empty file is `@@ new.txt 0 create body=0`; a create's address is `-` or `0`. A bare `create` with nothing under
it is refused and leaves no file behind.

`--format=apply_patch` compiles a Codex `*** Begin Patch` document to that same
native plan. `--format=search_replace` compiles Aider SEARCH/REPLACE. A SEARCH block that quotes every line it replaces, exactly and matching once, needs no read (ADR-190). Other hunks still
refuse an unread sibling and write nothing. A git patch is not an apply_patch;
`--format=git` is usage. The flag is required — there is no auto-detect.
Sequential apply_patch — one hunk, then another — is the leak, not the feature.

`mrw write --create PATH` makes one new file from standard input without a plan or a hand-counted `body=`:
the lines of the content become the file exactly as the `create` plan of the same lines would (each line ends
in a newline, so a missing final newline is added and CRLF becomes LF, which stderr names), through
the same lock, check and receipt. It is refused if PATH exists and takes no PLAN argument and no `--format`
(ADR-139). Empty input is refused, exit 2, nothing created: zero bytes read exactly like a producer that failed before it
printed, so an empty file is asked for with the plan `@@ PATH 0 create body=0` (ADR-195), not with `--create`. CLI only.

A file's leading UTF-8 byte order mark (U+FEFF, bytes `EF BB BF`) is part of its line 1 for reads and patterns:
`mrw read` says so once, and `^one` misses it while `^.one` and `^\x{FEFF}one` match. A line edit keeps the mark at
byte zero whatever its body holds, so replacing line 1 cannot remove it; an old side (a delete's expected lines,
a SEARCH side) must include it, typed as the character itself (`printf '\357\273\277'` builds it in a POSIX shell),
or it misses line 1 and can match a later line that reads the same (ADR-214). To remove a mark, write the content
without it to another path, read both paths, then in ONE plan `unlink` the marked path and `rename` the new file onto it:
`@@ f.txt - unlink`, then `@@ new.txt - rename` with `f.txt` as its one body line.

`from=PATH:ADDR` on a plan header takes the body from lines of a file you have read, as it was before the plan,
so a block is copied without being typed again; the lines must have been served to you, `--force` or not.
A move is that copy plus a `delete` of the same range in one plan (ADR-167).

`anchor=` is required on a `replace` that addresses more than one line. Take it
from the `NNN| content` a read printed; one typed from memory can be wrong in
the same way the address is. `sha=` and `lines=` do not stand in for it: `sha=`
pins the whole file and `lines=` the count, neither which lines (ADR-164). Both
are optional and are checked on every op, insertions included.
An anchor that is not in the addressed line is refused, and the refusal ends with
where it is: `; the anchor is in line N` or `lines N, M, …` (the first five, then
a count), or `; no line of PATH holds it` (ADR-197). A line that holds the anchor
once its double quotes are gone, when no line holds it as written, ends with how
to quote it instead.

Addresses are 1-based and inclusive; `$` is the last line, and `A,+N` is the line `A` plus the `N` lines AFTER it. A read CLAMPS a relative end at the last line; a write REFUSES one that runs past it. `/from/,/to/` means the same on both paths: the end is the first match
at or after the start. A write refuses unless the start matches exactly once, or
names the Nth match with `occurrence=N` — refused unless every match before it has
been served (ADR-118); a read serves a span for every start match that is not
already inside a span it served.

## Safety

These are gates, not a tour of the records behind them.

- **All-or-nothing.** Any hunk that fails validation writes nothing. Siblings
  report `skip`, never `ok`. A filesystem failure while committing reports what
  reached disk: `PARTIALLY APPLIED` naming what landed, or `NOTHING WRITTEN`
  when the undo put everything back.
- **Per-line licence.** Being served lines 1–5 does not license line 40.
  `--stat` and a match that printed nothing observe nothing.
  A file mrw just wrote is wholly known, but a number alone is refused on a line no read has shown since the write (the reason says `has no recorded showing in this version`): read the line (a whole-file `--quiet` read shows nothing), address it by pattern, or give `anchor=`. A file whose every hunk in the write was a SEARCH/REPLACE block gains the lines written, not the whole file, unless it leaves the file byte-identical (the earlier licence stays under the same spelling).
- **One writer at a time.** Writers on one checkout take turns (ADR-075). A writer waits up to 120 s for the
  one before it, then is refused, exit 2, nothing applied, naming the holder's pid; `MRW_WRITE_LOCK_TIMEOUT`
  sets the wait in seconds, `0` for one try (ADR-110).
- **MCP ack.** A served `mrw_read` licenses nothing until you send `ack` ids.
  Send an id in ack only if you hold BOTH its open and close markers AND counted the N numbered lines the open marker says follow: one marker is not enough, because a cut starting inside a span leaves the other end.
  A checkpoint brackets consecutive lines only, and served lines holding bytes that are not valid UTF-8 get none:
  the JSON answer replaces those bytes, so edit such a file with the CLI (ADR-108).
- **Neighbour licence.** A multi-line `replace` is refused unless a prior read
  already covered a line after End. Last line of the file is exempt. Where the line
  after is licensed and not shown (the lines a write produced, a `search_replace`
  write's included, a `--quiet` read's lines whole or ranged, a `read --rewrite`
  plan written by a later call), a multi-line replace that ends before the last
  line also needs the line after it shown since the write (ADR-208); the refusal names the read to make.
  `--echo-pad N` (MCP `echo_pad`, default 0) prints N lines after an applied
  body so a surviving closer is visible; the hunk stays `ok`. The pad is not a
  checker.
- **No check unless asked (ADR-187).** A CLI write runs no check; `--check` runs the project's
  check, prose included (exit 2 when none can run); `--no-check` is accepted and does nothing.
  With `--check`, a `{files}`- or `{dirs}`-only `scoped_check` still runs on a `.rs` write when
  `packages()` cannot map. A `{packages}`-only one that places some of the written files runs over
  those packages and names the rest on an `outside the scoped check:` line (`check.outside_scope`
  in `--json`); it runs the whole check when nothing places, or a `.go` path cannot be placed, a
  directory holds no package, a module file (`go.mod`, `go.sum`, `go.work`, `go.work.sum`) was
  written, or the write removed a Go or module file. Its pass covers the packages it could place only.
  A tree that declares no check gets none, except a Go module: with a `go.mod` and no declared check, mrw runs `go test` (`internal/check/check.go`). For any other stack, declare one (ADR-054). To check
  Ruby, declare it: `"scoped_check": "bundle exec rubocop --force-exclusion {files}"` in `.quality-harness.json`.
  A non-prose hunk
  whose `{}` `()` `[]` nets moved prints a balance row and stays `ok` — a
  balanced insert in the wrong place is invisible to it.
  A replace whose body ends in a closer (a fence, `}`, `</div>`, `@endif`) that
  its range did not end in, and that one of the next four non-blank lines
  repeats, prints a `closer` row and stays `ok`, counted in `hints` (ADR-119);
  it is advice, never a refusal.
  `mrw stats` prints every outcome at zero — `failed_check` and, since ADR-102, `partially_applied`
  among them — and a landed-writes line.
- **Steps after the check.** `--then NAME` runs a step declared under `"steps"` in
  `.quality-harness.json`, and `--then-sh 'CMD'` an ad-hoc shell step; both repeat and run in
  command-line order after a landed write whose check passed, on `write` and `check`. The first that
  does not pass stops the rest, named `NOT RUN`; exit 3 (2 if it could not start); `--json` carries
  `then: {steps, pruned_logs}`. --then-sh and mrw run run any shell command they are given, so both are off unless MRW_SHELL=on is in mrw's environment (a step the project declares in .quality-harness.json runs with --then NAME); with them off, allowing mrw still runs the project's declared check and steps and no ad-hoc shell, but that is not containment: mrw writes any file its user can, .quality-harness.json included.
  `could_not_start` means the shell could not start (a missing command inside it is a `fail`, exit
  127); a step runs with `MRW_STEP_DEPTH` one deeper, and `--then` is refused at depth 8, so a step
  that re-runs mrw with steps cannot recurse without end; `"steps"` is read only when a step is asked for.
  A step runs as written: a step command holding {files}, {dirs} or {packages} is refused, since mrw expands them only in scoped_check. A passing step prints the last line of its output under its verdict.
  A check, like a step, runs with MRW_STEP_DEPTH one higher than mrw's own; at depth 8 mrw starts neither: --then and --then-sh, a write whose check is due, and mrw check are refused, exit 2, before anything is written or run, while a write that starts no check still lands (--no-check writes without it). A command that clears the environment, such as env -i or sudo, restarts the count below it, as setsid leaves the process group. On unix a stopped check, step or ast-grep process group hears SIGTERM first, and whatever ignores it is killed a second later; an mrw killed that way can leave its own check running (ADR-095).
  A check that ran the whole project's command for the files a write touched (or `mrw check PATH`), and took 60 s or more, adds a `hint:` line saying to declare `"scoped_check"` in `.quality-harness.json`, or why the declared one could not name those paths; the JSON carries it as `check.hint` (ADR-152).
  On Windows a check, a step or ast-grep runs in a job object that is closed with it, so its grandchildren stop too and none can leave the job (ADR-120).
- **Advisories are counted where you read.** The summary line says
  `N failed, A advisories`, zero included, and the JSON receipt carries
  `advisories`. Three advisories in your last ten writes print a `pattern:`
  line on the receipt. `--strict-balance` (MCP `strict_balance`) is opt-in and
  refuses the wrap-tail shape — a single-line replace whose line's delimiters
  do not balance and whose body does not match — as a failed hunk, exit 1,
  nothing written. Both JSON receipts carry `pattern` on every write, and
  `mrw stats` prices the flag as writes land: how many it would have refused,
  and whether those writes then broke, held or went unchecked — the numbers the
  pre-registered default question (BACKLOG) is decided on.
- **Check miss refuses.** An in-root `mrw check` miss is exit 2 and names the
  path — not a silent whole-project PASS. Under `--json` every refusal `mrw check` makes once its flags
  are parsed is one document, `{"error": …}`, with no `exit_code`; a flag the parser rejects is
  refused before that and prints nothing on stdout. When no
  check could run the receipt says `"ran": false` and `"exit_code": -1`, the value every check or step
  with no exit status carries, never 0 (ADR-100, ADR-101).
- **The process is the verdict.** A check that prints `PASS` and exits 1 is a
  failure. Never read an exit code through a pipe: `mrw write plan | head` is
  `head`'s status.
- **A path means what it says.** A trailing `/` names a directory, so a file
  spelled `a.txt/` is refused, and so is a rename to `d/`. A read-only file is
  refused for every op that would change it. On Windows a name the OS opens as
  a device (`NUL` always, `CON` and the rest where that Windows reserves them)
  is refused. The receipt names a symlink's `target`, the directories
  a plan made (`dirs_created`), what it made and could not remove
  (`left_behind`), and a removed file's former sha.
- **A delete says what it removed.** Its verdict carries `removed_first` and
  `removed_last`, and a `delete` may carry a body: the lines it expects to remove,
  refused before anything is written when the count differs (ADR-008).

After any multi-line body, read on past the range until the enclosing structure
closes. mrw models no target syntax; the damage is never inside the lines you
named, which is why the receipt cannot show it.

A plan names a file once, however it is spelled. Two spellings that reach the
same file — case-folded names, or a file and a symlink to it — are refused with
both named.

It will not write outside `--root`, even through a symlink or a Windows
junction, and not even through a directory another process swaps for a link
while the write runs: every change after validation goes through the root, held
open (ADR-106). It will not replace a symlink, and will not change your line
endings. A file a plan edits that another process replaces or rewrites after
mrw read it is refused by name rather than overwritten, when either of two
checks sees the change: the one before the first rename, which leaves nothing
written, or the one just before that file's own rename, where the commit stops
at that file (ADR-106). A change in the instant after the second check, or an
in-place rewrite that keeps both size and modification time, is not seen. The
source of an unlink or a rename gets the same two checks, on the entry itself (a
link is judged as a link): a file swapped in since mrw read it is not removed or
moved, and the step is refused by name, before anything is written or, at the
second check, as a commit failure (#730). A rename of a file the same plan edits
is not checked, since the edit replaces it. Staging
failures write nothing; a later rename failure can leave a partial tree and
names the files already written. When two callers share a checkout, pin each
file with `sha=` from the read header (`==> a.go … sha 1a2b3c4d`), so a plan
written against a file the other caller has since changed is refused. `sha=`
matches a prefix of at least 8 hex digits, so 8 pin 32 bits; `anchor=` is
matched against the range's first line only. The write lock and the read ledger
are kept per checkout and state home: two callers whose state homes resolve to
different directories do not share them. A file is judged binary by a UTF-16/32 byte
order mark or a NUL in its first 8 KiB; a NUL further in is edited as text. The
records are in [docs/adr/](docs/adr/).

## What a failure leaves on disk

Each file lands by a rename, so no file is ever half-written. What a failed run
leaves depends on where it stopped (ADR-001, ADR-066, ADR-102, ADR-105). Anything
mrw made in the tree and could not take away is named in `left_behind` (`left
behind: <path>` on the human receipt), on success and on failure.

| Stage | On disk | Receipt | Exit | Recovery |
|-------|---------|---------|------|----------|
| validation | nothing changed | the failing hunks with reasons, the rest `skip`, NOTHING WRITTEN; a file mrw cannot open names why — permission denied, held exclusively by another process, a name the system refuses (ADR-125) | 1 | fix the plan, or the file, and send it again |
| staging | nothing changed; the temp files and directories staging made are removed, and any that could not be are in `left_behind` (a temp another process moved away with its directory is at a path mrw never made, and is not named) | the unstageable file's hunks fail with the filesystem error, the rest `skip`; on Windows a target held without delete sharing fails here, before any rename, naming that it is held (ADR-125) | 1 when the cause is the target's — held, a permission, a name refused, changed or removed since mrw read it; 2 for the environment — disk full, an I/O error, an error mrw cannot name (ADR-132) | fix the plan or the file, or the cause (space, permissions), and send again; delete what `left_behind` names |
| commit | a commit failure puts the content files back (NOTHING WRITTEN): each content file that exists is hard-linked under a `.mrw-aside-*` name before the first rename, and the undo removes only the file mrw renamed in, by identity, size and modification time, then links the aside back, which never replaces; a file no aside could be made for, or the undo could not put back, stays written (PARTIALLY APPLIED); a create target or rename destination that another process made after validation is never replaced where the filesystem can hard-link: that step fails and the plan is undone (where the OS says it cannot hard-link — exFAT or FAT, a directory, Linux protected_hardlinks, another device — mrw checks the name and then renames, and a name made in the instant between is replaced; where it can hard-link, the old name is removed only after the new one was looked at twice, and a destination swapped in after the second look, in the instant before the removal, still costs the source its last name (no no-replace rename is available to mrw there, Go's os.Root offers none); a name it cannot look at is not renamed onto; on a Windows without POSIX delete semantics (Go then falls back to the legacy delete) a renamed file's old name stays delete-pending while another process holds it open, and a later step of the plan that needs that name fails — an unlink is not affected, it moves its file aside with a plain rename) | `files[].written` says what landed; `error` names the step that stopped | 2 | read the written files; send only what did not land, never the whole plan again |
| undo | an unlinked file whose path a rename still holds stays in a `.mrw-aside-*` recovery file | `UNDO INCOMPLETE` names the aside and the path it belongs at, and `left_behind` names the aside | 2 | settle what now holds that path first, then move the aside there; never move it over a file. The undo itself never overwrites (on the same terms: where hard links are unavailable it checks the name and then renames): a file another process made at a path meanwhile stays, and the file that belonged there stays in its aside or at the rename's destination, named in `UNDO INCOMPLETE`; PARTIALLY APPLIED names what could not be put back, each with its reason, and its `.mrw-aside-*` stays as the recovery file; a content file changed since mrw wrote it is left as it is |
| ledger | the write landed; mrw could not record it | `applied: true` with `error` naming the ledger (CLI and `mrw_write`) | 2 | read the files again before the next edit |
| check | the write landed and is unverified | the check's verdict and `full output:`; a failing check that printed shows `check last:` above it | 3; 2 when no check could start | fix the code or the check; the tree is already changed |
| process death | a run killed mid-commit can leave some files renamed and others not, `.mrw-*` temps beside them, an empty file at a create's own path (its name probe, made and removed again during staging; ADR-086), two names for one file when it died between a move's link and the removal of the old name (a rename's source and destination, or an aside beside the file still in place: `ls -li` shows one inode twice, and you remove the name you do not want), and a `.mrw-aside-*` that is an empty placeholder (its file is still in place), an unlinked file's only copy, or beside a content file its previous version: after a killed undo the path can be missing, its content only in the aside; mrw's state files are whole, since each is replaced by rename | none: a killed run writes neither its undo nor a receipt | none | `git status` shows what landed; read each `.mrw-aside-*` before touching it — move a copy back only to a path that is missing, never over a file; delete the other `.mrw-*` temps, but never a `.mrw-undo-*` directory: it can hold an entry another process put at a target (a directory with its files included), so inspect it and move out what is not yours;  an empty file at a path the plan creates can be the plan's name probe or another process's own file, so check that it is yours (an empty file you did not make, at a name nothing you ran creates, is not) before removing it; read before the next edit |
| power loss | staged tree files and the directories a write changed are synced before the ledger (ADR-210), the ledger and the acknowledgement store as before; a volume that gives no device barrier (a macOS volume that refuses F_FULLFSYNC, a Windows directory flush over SMB) is said so in `sync_note` and the write proceeds with the weaker guarantee; storage that answers a sync early is not caught | the previous version, only for a write that did not return | none | check the tree; a ledger that came back older only refuses edits until you read the files again |
| sync | the write landed; a directory or drain sync after it failed (a mount can refuse one) | `applied: true` with `error` naming the path; no check or step ran | 2 | the files are written but not known to be on stable storage: do not send the plan again; check the tree |

## MCP

Two tools: `mrw_read` (`specs`) and `mrw_write` (`plan`). Same engine, same
ledger.

### Use it from an MCP host

```json
{
  "mcpServers": {
    "mrw": {
      "command": "mrw",
      "args": ["mcp", "--enable"]
    }
  }
}
```

The tools are off until enabled (ADR-170, v1.75.0): `mrw mcp` started without `--enable` or `MRW_MCP=on` lists no tools
and refuses every call, naming the switch, so a host that has a shell uses the CLI. A host with no shell adds `--enable` to
the registration's `args`, or `MRW_MCP=on` to its environment, and restarts the server. `--enable=false` turns them off
whatever `MRW_MCP` says, which is read only when the flag is absent; any value but `on` or `off` leaves them off and is named on stderr.

A write's check does not hold the server: requests sent while it runs are answered, and a call that sends
`_meta.progressToken` hears `notifications/progress` until its answer (ADR-121).

Use an absolute path for `command` if `mrw` is not on the host's `PATH`. Launch
with an explicit root when the host does not set `CLAUDE_PROJECT_DIR`:

```sh
mrw --root DIR mcp --enable
```

```json
{
  "mcpServers": {
    "mrw": {
      "command": "/absolute/path/to/mrw",
      "args": ["--root", "/absolute/path/to/repo", "mcp", "--enable"]
    }
  }
}
```

On a host with a shell, prefer the CLI. Where you register the server decides
where its tools appear. At user scope (`claude mcp add -s user mrw -- mrw mcp --enable`)
both tools load in every project on the machine; at local scope, run from one
checkout (`claude mcp add -s local mrw -- mrw mcp --enable`), they load only there.
Choose user scope when every project should reach mrw over MCP, and local scope
when only one should.

`format`, `echo_pad`, and `ack` sit on the existing write/read — not a third
tool. `format` is `plan` (default), `apply_patch`, or `search_replace`.
`echo_pad` is the same opt-in pad as `--echo-pad`. `ack` is how a served read
becomes a licence. `mrw_write` runs no check unless `check: true`, which runs the project's check after any write that
lands, prose-only included, as `mrw write --check` does (ADR-205), and returns the verdict as `check`
(and `drift`); `check: false` is the default. A check that ran and failed leaves the
write applied and the call not an error; one that could not run, such as a tree with no check declared or inferred (a root `go.mod` supplies an inferred one), is an error with the applied receipt and `check.ran` false. The write lands before the check runs, so
a lost answer means read the files before re-sending the plan. `then` names steps declared in
`.quality-harness.json`, run in order (ADR-115): with `check: true` after a passing check, not run when that check fails or cannot run; without `check` on their own after the write (not when the read ledger could not be updated after it landed). Their verdicts are in the receipt's
`then`; ad-hoc shell (`--then-sh`) stays on the CLI. Its receipt's hunks carry
the same `balance` field the CLI prints.
An argument a tool does not declare is refused, naming it and the arguments the tool takes; nothing is done.

Without `--root`, the server uses `CLAUDE_PROJECT_DIR` when the host sets it,
else its working directory. A silent fallback to `/` or `$HOME` is refused
(exit 2). An explicit `--root` is always honoured, including `--root /`.

Beside its root, the launcher may allow more directories (ADR-219): `mrw mcp --enable --allow DIR`,
repeatable, and `MRW_MCP_ALLOW`, a list split like `PATH`. Each entry must be a fully qualified path once expanded (on Windows a drive and a separator, or a UNC share) and has `$VAR` and `${VAR}` expanded
from the server's own environment when it starts, so one registration fits machines whose directories
differ, for example `--allow '$CLAUDE_CONFIG_DIR'`. An entry whose variable is unset or empty, that is
not absolute, or that is not a directory is dropped and named on stderr, as is one holding any other `$`
(`$1`, `$@`, an unclosed `${`). The server also drops an entry if cleaning it would select a different
directory, as can happen with a symbolic link followed by `..`. The cleaned path must be usable by
mrw and valid UTF-8 for JSON. On Windows this excludes names ending in a dot or space. The server still starts.
Repeating the primary path adds no root. With extra roots, modern `tools/list` and `server/discover`
responses are marked private with `ttlMs` set to 0.
A `--allow` value is one directory, commas included. A call
names one of the served roots with the `root` argument of either tool, spelled exactly as the stderr line and
the argument's description list it, and the whole call then runs in that root: its read, acks, ledger,
write and check; send the same `root` again on every follow-up (a `next_read` page, an index's `after`, the call that sends its acks). Omitted or null, `root` is the server's own root; any other value is refused before anything is
served or written. Only the launcher adds a root, and a plan never spans two.

An ordinary read of an empty file has no numbered lines to acknowledge.
To edit it, call `mrw_read` with `{ "specs": ["empty.txt"], "quiet": true }`
first. A quiet read licenses the requested content without showing it.

The pending store holds 512 checkpoints. A read that needs more room than is
available returns a page, an index or a refusal asking for a smaller read.
When `mrw_read` returns a plan, warnings about unrecognized acknowledgments
appear in a leading `#` comment when they fit. The plan text can go straight to `mrw_write`.

An answer is bounded at 200,000 characters of encoded result. Set it with
`mrw mcp --max-result-chars N` or `MRW_MAX_RESULT_CHARS`. The flag beats the
variable; `0` means zero. A ceiling too small to report a write refuses the
write before anything is applied.
What mrw reads is bounded as well (ADR-104): a request line up to 64 MiB, a file up to 1 GiB,
an ast-grep answer up to 256 MiB; past each the answer says so by size.

`grep` / `exclude` map onto `--grep` / `--exclude`. `ast_grep` maps onto
`--ast-grep`. A grep too large to serve returns an index — one spec per
matching file, no content — which licenses nothing — and names every path the
walk could not use. Like a grep's, an ast_grep index pages with `after`: send the
same finder again with `after` set to `next_index`, until it is empty.

A read of ONE spec — a whole file, or `path:N-` — too large for the ceiling can come
back as a first page with `next_read`, which is one spec string: send it back as a
one-element array, `"specs": [next_read]`, to continue, and repeat until it is
absent. Other reads too large are refused, and the refusal says why and what to do
instead: most often to ask for a narrower range or name fewer files.
`mrw_read`'s result is the served text, with no `structuredContent` (ADR-023);
the write result's `structuredContent` carries the receipt.

The server speaks MCP `2025-11-25` and `2025-06-18` through `initialize`, and
answers the version the host asked for. It also speaks `2026-07-28`: a request
carrying `_meta["io.modelcontextprotocol/protocolVersion"]` is served per
request, with `server/discover`, `resultType`, and caching hints on
`tools/list`. A version it does not speak gets `-32022` naming the ones it does.
A mistake inside a tool's arguments comes back as a tool result with `isError`,
which the model reads. A call that is not a valid request stays a JSON-RPC error.

### Git Bash on Windows mangles a regex address

`mrw read 'internal/f.go:/^func main/'` **fails in Git Bash**, and the error
names a line number you never typed. MSYS2 rewrites the argument *before* mrw
is started when its file part holds a `/`, and a one-letter pattern such as
`/x/` becomes a drive. Quoting does not prevent this.

| environment | regex addresses |
|---|---|
| Git Bash / MSYS2 | **fail** |
| Git Bash, `MSYS_NO_PATHCONV=1 mrw …` on the command | work |
| Git Bash, `MSYS2_ARG_CONV_EXCL='*' mrw …` on the command | work |
| PowerShell | work |
| WSL | work |

Line-number, range and `$` addresses are unaffected. A `--grep` pattern that
starts with `/` is rewritten too, into a false "no match". Put the setting on
the mrw command, not in an export: an export reaches every later command in the
shell, and another native tool then gets POSIX paths MSYS no longer converts.

## Exit status

| code | meaning |
|---|---|
| 0 | everything asked for succeeded |
| 1 | a hunk failed, or the answer is incomplete; **nothing written**. For `mrw version --check-latest`: a newer release exists |
| 2 | usage, parse or I/O error — including a check miss |
| 3 | the write applied and the check failed, timed out or was interrupted (before it started, too); the tree is changed and unverified. Not a rollback |

`mrw run 'CMD'` gives the codes a meaning of its own (ADR-177), as `mrw version --check-latest` does: it exits with the command's own code, `128+N` when a signal N killed it (on Windows, Git for Windows' sh reports N as `N<<8`, which mrw reads back), `124` when it reached its 24-hour deadline and `130` when mrw was interrupted. Its own failures (a usage error, a log that could not be made, a shell that could not start) are `2` with a `mrw:` line on stderr and no `exit` line in the receipt, which tells them from a command that exited 2.

Exit 1 on `read` means incomplete: `UNREADABLE`, `REFUSED`, `no match`, or a
`WITHHELD` range you did not cap. The output always names which, and the last stderr line begins with the kind
(ADR-146): `mrw: no match: …` when a search found no file and nothing it was asked for was
refused or unreadable, `mrw: incomplete: …` when a requested range or path was not served, a search
that matched no file beside a refused or unreadable path included. A range your own `--max-lines` or `--max-matches`
withheld is not one (ADR-173): that read exits 0 and its last stderr line begins `mrw: capped: …`;
beside a missed range, a refused path or `--max-chars` reached it still exits 1 `incomplete:`.


A read whose state directory cannot be written or made — a read-only sandbox, an unwritable `XDG_STATE_HOME` — still
serves its answer and exits as the read itself would; its last stderr line begins `mrw: nothing was recorded` (on exit 1, the line above ADR-146's kind line), and a write
to those lines is refused until a read can record them. `mrw_read` answers it without checkpoints, with a line saying so.
A read whose purpose is the licence (`--quiet`, `--sub`, `--rewrite`, an `ack`) and every write still exit 2 (ADR-166).
## opencode

mrw supports [opencode](https://opencode.ai) through a plugin in this repository,
`cmd/opencode/mrw-plugin/` (ADR-089). It gives an opencode session eight tools:

| tool | runs | arguments |
|---|---|---|
| `mrw_read` | `mrw mcp`'s `mrw_read` | `specs`, `grep`, `astGrep`, `exclude`, `after`, `ack`, `maxLines`, `maxCols`, `count`, `quiet`, `stat`, `ifChanged`, `filesFrom`, `root` |
| `mrw_write` | `mrw mcp`'s `mrw_write` | `plan`, `ack`, `dryRun`, `check`, `then`, `format`, `echoPad`, `strictBalance`. In place of `plan`, omit `format` and use `grep` with `sub`, or `astGrep` with `rewrite` (requires ast-grep on PATH). Give `paths` to scope either walk. Omitted or empty paths search the whole checkout. |
| `mrw_check` | `mrw check` | `paths` |
| `mrw_stats` | `mrw stats` | `json` |
| `mrw_seen` | `mrw seen` | `prune`, `dryRun` |
| `mrw_iter` | `mrw iter` | `args`: a verb and its specs, e.g. `["add", "a.go:10-20"]` |
| `mrw_version` | `mrw version` | none |
| `mrw_instructions` | `mrw instructions` | `core: true` returns the eight CLI rules for session start. Omit it or pass `false` for the full guide. |

For a grep inventory, `count: true` returns the matching line count per file and the total. To see a match on a long line, use `maxCols` instead. Counted and shortened lines carry no edit checkpoint. [Examples and measured response sizes](docs/bench/opencode-grep.md)

To revisit files already in context, pass their earlier header hashes, for example `{ specs: ["a.go", "b.go"], ifChanged: { "a.go": "a1b2c3d4", "b.go": "e5f60718" } }`. Each unchanged file returns a short notice. A changed file returns its requested lines and checkpoints as usual. [Measured reread sizes](docs/bench/opencode-conditional-read.md)

To make the same change at many sites, give `mrw_write` the search and its replacement in place of a plan, and name the files, for example `{ grep: "_loop_exits_early", sub: "_loop_may_exit_early", paths: ["pylint/checkers/base/basic_error_checker.py", "pylint/checkers/looping_iterator_checker.py", "pylint/checkers/refactoring/refactoring_checker.py"] }`. mrw builds one plan, with one hunk per line the replacement changes, and needs no read or `ack` first; if any hunk fails validation, nothing is written. Without `paths`, or with an empty list, it walks the whole checkout, so name the files whenever a match elsewhere must stay. [Measured calls and payload sizes](docs/bench/opencode-grep-sub.md)

**Read and write go through the MCP engine, because opencode cuts long output.** It
truncates a tool's result at 2,000 lines or 50 KiB, and a CLI read has licensed
every line it served by then, so the hidden tail would be writable unseen. Over
the plugin's `mrw mcp` connection, a read page fits both limits including the
checkpoint markers and continuation. A numbered line is licensed only when
acknowledged. Use `quiet: true` to license known content, including an empty
file, without requesting any numbered lines. Send an id in `ack` only when both of its
markers and all its lines arrived; a cut page loses its tail's close markers, and
those runs stay unwritable (see [MCP](#mcp)). `mrw_write` runs a check only with
`check: true`, as `mrw write` does only with `--check`, and `mrw_check` runs it on
demand. The other six tools run the CLI and answer `exit: N` first, the CLI's
exit code (see [Exit status](#exit-status)). An answer the server marks as an
error starts `error:` — a write whose receipt says it applied still landed.

### Setup

Build the plugin once:

```sh
cd cmd/opencode/mrw-plugin
npm ci
npm run build
```

Then list it in the workspace's `opencode.json` (this repository ships one), or in
your global opencode config with an absolute path, and restart opencode:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "plugin": ["./cmd/opencode/mrw-plugin/dist/index.js"]
}
```

The plugin runs `bin/mrw` (`bin\mrw.exe` on Windows) from the worktree when it is
there, and otherwise `mrw` on `PATH`. In a session with no git worktree it works in
the session's directory.

### Or over MCP alone

opencode is also an MCP host, so `mrw mcp --enable` works there without the plugin: list it
under `mcp` in `opencode.json` as a local server running `mrw mcp --enable` (see [MCP](#mcp)).
opencode prefixes an MCP tool with its server's name, so a server named `mrw`
answers as `mrw_mrw_read` and `mrw_mrw_write` beside the plugin's tools. Both work
together, over the same engine and ledger; the plugin adds `check`, `stats`, `seen`
and `iter`.

`cmd/opencode/mrw-plugin/test/smoke.test.mjs` drives the built plugin's tools against
the built binary, a page cut the way opencode cuts one included, and CI runs it on
Linux. opencode itself is not run in CI.
## Other commands

`mrw skill` (or `mrw --skill`) prints mrw's Agent Skills `SKILL.md`, and `mrw --skill --dir DIR` installs it as
`DIR/mrw/SKILL.md`, replacing only one it wrote and nobody edited (ADR-168); see "Tell your agent to use it".

`mrw run 'CMD'` runs one command string with `sh -c` in the root and keeps its output out of your context: standard
output and standard error, interleaved, go to a log in `<state home>/mrw-runs/` (mode 0600, beside mrw's state
directory and never in it, so `mrw seen --prune` does not look at it), and mrw prints a receipt of four lines instead
(ADR-177; six on Windows, ADR-181):

```
exit 1 · 2,314 lines · 187,902 bytes · 41.2 s
last: FAIL	github.com/x/y/internal/read	3.112s
log: /home/user/.local/state/mrw-runs/run-20261027T101500.123Z-4242.log
read: '/usr/local/bin/mrw' read -- '-:2275-$' < '/home/user/.local/state/mrw-runs/run-20261027T101500.123Z-4242.log'
```

`last:` is the last non-empty line, cut to 200 characters; `read:` serves the log's last 40 lines with the running
binary, not the `mrw` on PATH. On Windows there is one such line per shell, labelled, since the forms do not mix
(ADR-181): `read (PowerShell): cmd /d /v:off /c "`"EXE`" read -- -:N-`$ < `"LOG`""` (cmd's redirection, since a pipe turns
non-ASCII into `?` in Windows PowerShell 5.1), `read (cmd): "EXE" read -- -:N-$ < "LOG"` and
`read (Git Bash): 'EXE' read -- '-:N-$' < 'LOG'`; a path holding `!` gets no cmd line, since cmd expands `!NAME!`
under delayed expansion. `mrw read --grep P -C 3 - < LOG`
searches it. A log is not a tree file, so a named-path read of it is refused; standard input reaches it and
records nothing. Its exit code is the command's (see "Exit status"), which `CMD | tail` loses. Standard input is the
null device, the deadline is 24 hours, and an interrupt, terminate or hangup sent to mrw stops the command's group. In Windows PowerShell 5.1 a command holding `"` reaches mrw as several arguments (its legacy native-argument quoting): use single quotes inside the command, or pwsh 7.
`--json` prints one document, receipt type `run` in [docs/receipts.txt](docs/receipts.txt); at `MRW_STEP_DEPTH` 8 it
is refused, and its command runs one level deeper. Every log is kept, passing ones too, and **stays on disk with
whatever the command printed**: logs older than 7 days, and all but the newest 64, are eligible for removal and a
later completed `mrw run` removes them. When `XDG_STATE_HOME` is inside a checkout (or `--root "$HOME"`), `mrw-runs/`
is inside it too and is an ordinary directory there: ignore it. It runs any shell command it is given, as
`--then-sh` does, so it is off unless `MRW_SHELL=on` is in mrw's environment. CLI only: MCP is for hosts with no shell.

`mrw check`, `mrw iter`, `mrw seen`, `mrw seen --prune`, `mrw seen --forget`, and `mrw stats` exist
only on the CLI, and so through the opencode plugin, which runs it. `mrw check` is not read-only: it runs whatever the project
declared. Nothing calls `--prune` for you. `mrw seen --forget` empties the checkout's read ledger so that a write needs a fresh read;
a host hook runs it after a compaction (ADR-175, [docs/agents.md](docs/agents.md) §8). Details: [AGENTS.md](AGENTS.md).

Round trips are 2 for any N. Re-run `./scripts/measure.sh` rather than quoting
a table — the ratios track this repository's own files. The contract is
`./scripts/contract.sh`; it prints its own total.

</details>

<a id="on-swe-bench-verified-claude-code-with-mrw-costs-less-and-finishes-sooner"></a>

## SWE-bench Verified results and limits

The recorded MRW A/B runs do not establish a general cost or speed advantage. Some workloads cost more with mrw, and
fewer tool calls alone do not establish cheaper or faster task completion. The recorded runs cover
specific versions and environments; they do not establish the payoff of the current release in your repository.

[Detailed MRW A/B tables, methods, verdicts and limitations](docs/bench/overview.md) preserve the evidence,
including losing results. [Native performance results](docs/bench/native-baseline/RESULTS.md) measure
binary overhead separately; [scripted shape measurements](docs/measure.md) count interface calls and bytes.

<a id="every-swe-bench-stage-per-attempt"></a>
<a id="what-the-numbers-say"></a>
<a id="how-mrw-is-judged"></a>
<a id="evidence-for-anyone-who-wants-to-check"></a>

Follow the [benchmark overview](docs/bench/overview.md) for the detailed sections previously on this page.

## Licence

mrw is distributed under the [Apache License, Version 2.0](LICENSE).
[NOTICE](NOTICE) preserves the original MIT terms for earlier material.
[Third-party notices](THIRD_PARTY_NOTICES) cover the Go code bundled in the binary.
