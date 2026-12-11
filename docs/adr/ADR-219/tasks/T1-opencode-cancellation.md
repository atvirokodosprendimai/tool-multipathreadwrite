# Task ADR-219-T1: preserve the answer to an interrupted write

**Depends-on:** none
**Covers:** none — no spec
**Estimated scope:** S
**Owner:** unassigned
**Produces:** OpenCode cancellation handling, integration tests and a Windows CI step
**Consumes:** `mrw mcp` cancellation (ADR-121, ADR-128) and check receipts (ADR-205)
**Data dependency:** npm installs the locked dependencies
**Proof map:** v1
**Rests-on:** `Go binary builds`, `locked dependencies install`, `plugin compiles`, `smoke suite passes`, `required cases run`, `abort prevents dispatch`, `CLI stops its check`, `MCP preserves the receipt`, `oversized requests return errors`, `shutdown is bounded`, `explicit exclusions win`, `server cancellation contract`, `file selection contract`, `Windows coverage`, `documented recovery`, `engine unchanged`

## Goal

Return the receipt when an OpenCode write has already landed and the caller interrupts its check.
Bound the wait for shutdown. Preserve ordinary CLI cancellation and refusal diagnostics.

## Affected Files

| File | Change | Why |
|------|--------|-----|
| `cmd/opencode/mrw-plugin/src/index.ts` | edit | Send cancellation while the server is still listening. |
| `cmd/opencode/mrw-plugin/test/smoke.test.mjs` | edit | Observe the check process, the response and the resulting file. |
| `README.md`, `docs/adr/ADR-089-mrw-ships-an-opencode-plugin.md` | edit | Explain when a caller must inspect the tree. |
| `.github/workflows/ci.yml` | edit | Run the plugin tests against the Windows binary too. |
| `scripts/contract.sh` | edit | Cover the MCP file selection flags exposed alongside cancellation. |

## Ordered Steps

1. [S1] Write the failing test first (TDD red). Interrupt a running check after the file lands. The original plugin loses the receipt. Also test abort before dispatch. [proof: acceptance]
2. [S2] Send the cancellation, preserve the receipt and bound shutdown. Exercise the null-id refusal and an unresponsive server. [proof: mutation]
3. [S3] Check the Windows job, the documentation and contract rows for the underlying protocol. [proof: acceptance]

## Acceptance

```bash
set -eu
go build -o bin/mrw ./cmd/mrw
cd cmd/opencode/mrw-plugin
npm ci --no-audit --no-fund
npm run build
out=$(npm test) || { printf '%s\n' "$out"; exit 1; }
cd ../../..
printf '%s\n' "$out"
for name in 'an already cancelled write' 'cancelling a running check' 'cancelling a running write' 'an oversized request' 'a server that ignores cancellation' 'searches and generated writes respect'; do
  grep -Eq "^ok [0-9]+ - $name" <<<"$out"
  if grep -Eq "^ok [0-9]+ - $name.*# SKIP" <<<"$out"; then exit 1; fi
done
grep -q '^# 226\. ' scripts/contract.sh
grep -q '^# 387\. ' scripts/contract.sh
grep -q 'Smoke test the OpenCode plugin on Windows' .github/workflows/ci.yml
grep -q 'If you cancel a write' README.md
base=$(git merge-base HEAD origin/main)
git diff --quiet "$base" -- internal/read internal/apply internal/plan internal/seen internal/check internal/state
[ -z "$(git status --porcelain --untracked-files=all -- internal/read internal/apply internal/plan internal/seen internal/check internal/state)" ]
```

Run on Linux for the POSIX server fixture. The full contract check runs separately.

## Tests

| Test name | File | Verifies | Covers | Steps |
|-----------|------|----------|--------|-------|
| `cancelling a running write cancels the check and still answers` | `cmd/opencode/mrw-plugin/test/smoke.test.mjs` | Interrupted check and applied file | none | S1, S2 |
| `a server that ignores cancellation leaves the tree state unknown` | `cmd/opencode/mrw-plugin/test/smoke.test.mjs` | Bounded wait and explicit uncertainty | none | S2 |
| `an oversized request returns the server's null-id error without waiting for abort` | `cmd/opencode/mrw-plugin/test/smoke.test.mjs` | Protocol refusal before dispatch | none | S2 |

## Reachability

| Rung | Evidence |
|------|----------|
| 1 — exists | The plugin builds and the smoke tests call its exported tools. |
| 2 — selected | `opencode.json` loads the plugin. Both MCP tools use the same helper. |
| 3 — discoverable | The OpenCode section of the README explains cancellation. |
| 4 — used | The write-path audit reproduced loss of the receipt. ADR-009 rules out usage telemetry. |

## Invariants

A cancelled check cannot undo a write. The returned receipt must agree with the files on disk.
The six CLI tools keep their exit codes. A read still requires acknowledgement.

## Risks

A fixed delay can cancel the request before the check starts. The test waits for the check's
child to connect to a local socket before it sends the cancellation.

## Stop Condition

Stop if a cancelled write loses its receipt, the child survives cancellation or the tests
cannot distinguish an applied file from a refusal.

The first acceptance run followed implementation. The next run restores the upstream
adapter with the new tests in place to record the original failure. The revised command
prints the failing test output as well as successful results.

## Mutation Log
- 2026-12-11 · a55acee* · mutant killed · exit 1 · `cmd/opencode/mrw-plugin/src/index.ts` · S2: drop the cancellation notification so the running check cannot return its interrupted receipt · acceptance-sha256:0b5343d427881f8118d52c46691aa8f9822a2b3c1f2ed3a3687cad1f6be0761c

## Verification Log
- 2026-12-11 · a55acee* · exit 0 · `set -eu …` · acceptance-sha256:feeca1439d0c793a8d8cd4c4705d325eb12476d07366214e36b1cf2f445e5a72 · ms:22391
- 2026-12-11 · a55acee* · exit 1 · `set -eu …` · acceptance-sha256:0b5343d427881f8118d52c46691aa8f9822a2b3c1f2ed3a3687cad1f6be0761c · ms:8920 · test-lock-sha256:cc1b76728788340b057a0ed6efc17a721449300c96293725ec9d9d15596831e6 · test-lock-b64:Y2hlY2tAMgkxYmI0OTdlM2UxM2ExMTA1Y2YyNGUzMzU5ZmEzZWY3NWRlMDhiNjZmZjhhMjgzOWNkN2Y5ZWE5NzgyNGQ5ZWIzCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlhIENMSSB0b29sIHJlcG9ydHMgdGhlIGV4aXQgY29kZSBvZiBhIHJlZnVzYWwJZWY1ZGE4Y2NlZDgxNDJlNjNkMzMzYTQzZWYxZThlYWZiYTUzY2E3OTE0Y2NiZTdhNjNlZWZjMDlkZGNlZjMzZgpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYSBjaGlsZCB0aGF0IGV4aXRzIHdpdGhvdXQgcmVhZGluZyBpdHMgaW5wdXQgaXMgcmVwb3J0ZWQsIG5vdCByYWlzZWQJYjY3ZDYxZWU2ZWNkOTMyM2RiZWUwOGQyMjNhMzAwYmRkZDJmYzhiZmQyNmI2YjkzZDRmYjI5YmJjNWMwYWJkYQpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYSBjb25kaXRpb25hbCByZXJlYWQgc2VydmVzIGFuZCBsaWNlbnNlcyBvbmx5IHRoZSBjaGFuZ2VkIGZpbGUJMGNmZDMwN2VmNmI5MTA3YzAzOGZhY2QxMTE3YjUyMjM2NGRiMWZhN2U1ZmYwMjQwMzFkZGIzNTYzM2E2MDljNApib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYSBnZW5lcmF0b3IgZ2l2ZW4gd2l0aCBhIHBsYW4sIG9yIGhhbGYgYSBnZW5lcmF0b3IsIGlzIHJlZnVzZWQgYW5kIHdyaXRlcyBub3RoaW5nCTIxNGFkZDRkNTNiN2IyNDk1MjY1MzQxM2FjYjg2YWM2NjViM2M4YjYxYzc3MjM5ZmJiNjgyZWUwMmM3NmZkM2UKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWEgcGFnZSB0aGUgaG9zdCBjdXRzIGxpY2Vuc2VzIG9ubHkgdGhlIHJ1bnMgdGhhdCBhcnJpdmVkIHdob2xlCTU3MWVjZjE0N2M3MjMzNWIwY2E0ZGY5YzljMDcwYjYzYWFjOTcwYjNhODE5ZTg4MjIzNjFlNTliYzc0YzU0M2QKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWEgcGFnZWQgcmVhZCBmb2xsb3dlZCB3aXRoIHNwZWNzOiBbbmV4dF9yZWFkXSBzZXJ2ZXMgdGhlIHdob2xlIGZpbGUgb25jZQliNjIwMmM0YTA3MmZmMzFiOGU4Mzg4ZjNhMjc1MzhiOTMxNDk5ZmFiNWY2Y2RhMzEyZDkxN2MzOTEyZDA5ZDVjCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlhIHB1cmUgZGVsZXRpb24gYmVmb3JlIEVPRiBjYW4gdXNlIGEgbmF0aXZlIGRlbGV0ZSBhZnRlciBhIHJlYWQJYzQxMTE5NmRhZWViZDc2Yjg3MjhmOTU5YmFkNmEzMjg3Y2UyMjE4NDA0ZGVkMWMxMWFmMDI2MTBiNDhhNWY3NQpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYSByZWFkIGNhcnJpZXMgY2hlY2twb2ludHMsIGFuZCBhIHdyaXRlIHRoYXQgYWNrbm93bGVkZ2VzIHRoZW0gbGFuZHMJMTJiNDZhZWE4NDE3ZDQxZTE1ZDk3N2ZiMjMwYmVhNGVhZjY3NzNiNTkxMTUyZTIxZTNhMjAzMWQ2NjkyNDg3NQpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYSBzZXJ2ZXIgdGhhdCBpZ25vcmVzIGNhbmNlbGxhdGlvbiBsZWF2ZXMgdGhlIHRyZWUgc3RhdGUgdW5rbm93bgkzOGY0YTY2ZjMyMThhYjQyYjQwZWUzN2RkYTQ3MWViYmRjNjNhMjM3MDFiYjc5MTYzMmM0ZTJhOGY4ODk1ZDRhCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlhIHNlc3Npb24gd2l0aCBubyBnaXQgd29ya3RyZWUgd29ya3MgaW4gaXRzIGRpcmVjdG9yeQk3YTBiMmY4MjdhMWI2YTk3OTJlYmNjNzNiYWZmYzNiNThhNWE0ZWMxY2I1MGRkYzUyODhlZjg2MWEyNTFkZTU1CmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlhIHN0cnVjdHVyYWwgcmV3cml0ZSBjaGFuZ2VzIHNjb3BlZCBjYWxscyBhbmQgcHJlc2VydmVzIGxvb2thbGlrZSB0ZXh0CTg1ZDZhMzVlMDIwOTQwNTk1YTY5YTgxMDVmOTM1M2I1OWIyOGRhOWQzOWQxODViNjFlYmViOTM2OGQ5MWVlMjYKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWEgd3JpdGUgd2hvc2UgY2hlY2sgY2Fubm90IHJ1biBsYW5kZWQsIGFuZCB0aGUgYW5zd2VyIGRvZXMgbm90IGNhbGwgaXQgcmVmdXNlZAk1ZGZmMTM0NmZmYmYyNDI1ODI1YzhlNjEwZmEyMGZiOWZhZjkyYjI3NGI5MWU2YjZiY2JiNGE2OTczYjcxZWQyCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlhIHdyaXRlIHdpdGhvdXQgdGhlIGFja25vd2xlZGdlbWVudCwgb3IgdG8gYSBmaWxlIG5ldmVyIHJlYWQsIGlzIHJlZnVzZWQJMjE1ODUyYzhjMTMwM2Q1ZmFjZjFhMjVjMjdjYTM0Njg1YTViNGU0MGQyYTcxYTU4MjRlMWU2NmEwZmQwYjFhNQpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYW4gTUNQIGVycm9yIG9iamVjdCByZWFjaGVzIHRoZSBjYWxsZXIgYXMgaXRzIG1lc3NhZ2UJMmNjYTg1ZGQ1MGEyZjBmMDQwODQ5MjE4MTZlYTFlM2ZkNjRiNGVjNDU4NjM3ZWVlMjFlMTNhNzczOWFhZTIwZQpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYW4gYWxyZWFkeSBjYW5jZWxsZWQgd3JpdGUgbmV2ZXIgc3RhcnRzIHRoZSBiaW5hcnkJOGRjZjc3ZThjODM4OWQyZTIyNzQ1YzcyMzg0ZTQ0NWQ1MzRlNjBiMjY5YjI5N2M0YzAzMWE2YWM5MzQxMjlmNwpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJYW4gb3ZlcnNpemVkIHJlcXVlc3QgcmV0dXJucyB0aGUgc2VydmVyJ3MgbnVsbC1pZCBlcnJvciB3aXRob3V0IHdhaXRpbmcgZm9yIGFib3J0CWM3NjZlYTVjY2Y1MDliODI0MTRjMGVmNWYzNjc3ZWFhMjQ2NWRkZjY1Zjg0ZTk0YTg0NWRiNjYwZDhmMWEzMGQKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWNhbmNlbGxpbmcgYSBydW5uaW5nIGNoZWNrIGFib3J0cyB0aGUgY2FsbCBhbmQgZW5kcyB0aGUgY2hlY2sncyBjaGlsZAkyNWVkZTEyZTVkZDZhM2FhMmE2ZTJhZmVjZWI5OGQ2Y2Y3ZGM0NjY1NjAyMDg1MDM3NzZiZWEyNWQ1YzI4ODdlCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwljYW5jZWxsaW5nIGEgcnVubmluZyB3cml0ZSBjYW5jZWxzIHRoZSBjaGVjayBhbmQgc3RpbGwgYW5zd2VycwllNTZkNTczYWI2NmUwNDQ3NjEzZjY4NjViYjBiOThiZjhiZmExYzE5MDMwN2Q4Yjg5ZTc3NTkxNTBiYzNiYTc3CmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwljb25jdXJyZW50IGRyeSBydW5zIGtlZXAgdGhlaXIgb3duIHBsYW5zIGFuZCBsZWF2ZSBhIG5hbWVzYWtlIGZpbGUgYWxvbmUJMjRhNWVmNDNhN2ZhYjg1OThhMjRjOTk2N2NjMTRjZGY5ZmNjMWE5OWU2YTI5N2MzZTVmNmM4MDJlZWZkMjlmNgpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJZ3JlcCBjYW4gY291bnQgbWF0Y2hpbmcgbGluZXMgd2l0aG91dCBzZXJ2aW5nIG9yIGxpY2Vuc2luZyB0aGVtCWUzMTU2ZTM5Yzc5MTJkNDVmMzE3YzE1MDQ4MzBlNWI1NDFhNTgwNzY2YjMxNzMyOWYzZTZiNzM1MDJmNjBlOTYKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWdyZXAgcmV0dXJucyBhIHdpbmRvdyBhcm91bmQgYSBtYXRjaCBvbiBhIGxpbmUgbGFyZ2VyIHRoYW4gdGhlIHBsdWdpbiBsaW1pdAk4NDUwZGZjOTZhODA1Y2Q2NThlMGMzYWU0M2E5ODc4N2M4YzRmYWZhMzBmZDY2MTBkZjc5NDJiODg4ODU3NjVlCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlncmVwIHdpdGggc3ViIHJlbmFtZXMgaW4gb25lIGNhbGwsIHNjb3BlZCBieSBwYXRocywgYXMgYSBoYW5kLXdyaXR0ZW4gcGxhbiBkb2VzCTJhMjQ3NzM4ZjM2YjczZDkyOTQ1ZjAwMjFjMjNjYWU4ZjA1YjQwMmEwNDcyMjIyMTRkZDY4NzU1ZjI5M2M5N2YKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWluc3RydWN0aW9ucyBjYW4gcmV0dXJuIHRoZSBjb3JlIHJ1bGVzIG9yIHRoZSBmdWxsIGd1aWRlCWI5ZmM4OWI3YTdiNjFlZjg3ZTI3NzBhNDQ1MjUzNjdmZWU2ZDg4Mjc1NDM1NGZmNTZjMjgzODk5ZDc1MmU3YmQKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCWl0ZXIgdGFrZXMgaXRzIHZlcmIgYW5kIHNwZWNzCWI1YTczOGY4YmZjMzIxNDJjNDM3ZDBiMDU3ZmFhOWVjNWQ1N2U4MWZjZGMxZDQzOGVlYjViYTRkYTI2ZDgzMWUKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCXJvb3QgcmVhZHMgYW5vdGhlciBjaGVja291dAlmMmJhMGIzZWQ0ZWVmYzFmM2E1ODRlOTEwZjAyNWU4YWRiNjJiZjM1NzI1MjFhY2M5OGY5NThmNGRhMDY1OGYzCmJvZHkJY21kL29wZW5jb2RlL21ydy1wbHVnaW4vdGVzdC9zbW9rZS50ZXN0Lm1qcwlzZWFyY2hfcmVwbGFjZSBjYW4gcXVvdGUga25vd24gbGluZXMgd2l0aG91dCBhIHByaW9yIHJlYWQJNDliNDBkMWZmOWEyODljOTBkM2Q3NTlhMTFiZTdhZGEwNmI0NTI2YmU1MjMzOGZkOWZlNDllNTU4MWI2YjBmMwpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJc2VhcmNoZXMgYW5kIGdlbmVyYXRlZCB3cml0ZXMgcmVzcGVjdCBpZ25vcmUgcnVsZXMgYW5kIGV4cGxpY2l0IGV4Y2x1c2lvbnMJNTRlZjYyZWMzOGEzNjYwNTRjYzAxZDBjYzYyMDI2OTJmOWM3M2E3NjlkYWE4ZmQ1ZTU0ZWNkYWNlYTQ4YjBlYgpib2R5CWNtZC9vcGVuY29kZS9tcnctcGx1Z2luL3Rlc3Qvc21va2UudGVzdC5tanMJdGhlIHJlYWQgZGVzY3JpcHRpb24gc2hvd3MgbmV4dF9yZWFkIHNlbnQgYmFjayBhcyBhIG9uZS1lbGVtZW50IHNwZWNzIGFycmF5CTI3ZjJiZjA2NDY0NTI2MWIzOTkxNjI5MmUxZjJhYjlmOWNlYmRhMjAxZTdiMTcyOTU3NGZiMjY2Yzk4NzMyMjkKYm9keQljbWQvb3BlbmNvZGUvbXJ3LXBsdWdpbi90ZXN0L3Ntb2tlLnRlc3QubWpzCXdpdGhvdXQgYmluL21ydyBpbiB0aGUgd29ya3RyZWUsIG1ydyBpcyBmb3VuZCBvbiBQQVRICThmNzI3NTgyMDU1NGVhMzEyNWQ2Mzk2Y2E4MzAzMWQ0YmFjNDc5ZjFhYzVmMDIxNGExYzdjYzQ0MjExNDNkMDg
  ```
  --- last 10 line(s) of stdout (of 340 after folding 343 raw)
    ...
  1..31
  # tests 31
  # suites 0
  # pass 24
  # fail 7
  # cancelled 0
  # skipped 0
  # todo 0
  # duration_ms 2484.417414
  --- last 4 line(s) of stderr
  npm warn install-scripts 1 package has install scripts not yet covered by allowScripts:
  npm warn install-scripts   msgpackr-extract@3.0.4 (install: node-gyp-build-optional-packages)
  npm warn install-scripts
  npm warn install-scripts Run `npm install-scripts ls` to review, or `npm install-scripts approve <pkg>` to allow.
  ```
- 2026-12-11 · a55acee* · exit 0 · `set -eu …` · acceptance-sha256:0b5343d427881f8118d52c46691aa8f9822a2b3c1f2ed3a3687cad1f6be0761c · ms:19088

## Definition of Done

The acceptance command and full contract check pass. Windows runs the real cancellation tests.

## Out of Scope

- Changing server behaviour (permanent: boundary: the plugin uses the existing cancellation protocol)
