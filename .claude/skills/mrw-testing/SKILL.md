---
name: mrw-testing
description: Design and diagnose Go tests, benchmarks and profiles for mrw. Use for read and write regressions, flaky deadlines, memory costs or changes to the benchmark driver.
---

# Testing mrw

Start with the invariant in the owning ADR or issue. Read the applicable checks in `AGENTS.md` and the fixture rules in `.claude/rules/testing.md`. A focused experiment can explain a change. The release checks still run separately, each with its own exit code.

## Make the failure observable

- For a rule, give the smallest input, the expected verdict and an adjacent case that must still work. Keep pure decisions in table tests. Exercise real files, locks, processes and protocol delivery at their boundaries. Show the failing case on the old code or a deliberate reversal of the fix.
- For a read, compare the exact lines shown with the receipt and ledger. Try the next edit. Include an empty file, a missed range and a file changed between reading and recording. A late read must preserve a newer write or removal.
- For an MCP acknowledgment, check both stores after failure and on retry. Try a lost or replaced id and two versions of one path. For a multi-file write, compare disk bytes for every sibling and check its verdict. A failed validation leaves all targets unchanged.

## Control time and ordering

- Investigate a non-end-to-end test taking over one second. Use `go test -json` to separate test, subtest and package durations. Check for builds, child processes, real sleeps, large fixtures and repeated scans. Keep speed comparisons in benchmarks. A slow run alone cannot establish complexity or a race.
- For Go timers, use `testing/synctest.Test` and a controlled input such as the load probe in `cmd/nativebench/runner_test.go`. Check just before, exactly at and after expiry. Pass the earliest applicable deadline to the operation itself. Include a favorable answer that arrives too late.
- For concurrency, signal when the operation reaches the critical point. Hold it there while the other actor reads, replaces or forgets, then release it. Use a real timeout to bound a hang. Increasing a sleep cannot establish order. Scope `defer` to the critical section and verify the acquisition order of nested locks.
- A child process runs on real time. Bound it, reap it and inspect the exit and side effects. Preserve the seed, measured load and failing event on a flaky run. Reproduce the ordering before treating a retry as evidence of a fix.

## Measure useful work

Use disposable fixtures and a separate state home. Bound the runs and avoid overlapping heavy jobs. Start with one affected package. These examples run from the repository root in a POSIX shell.

```sh
go test -p 1 -timeout 45s -count=1 -run '^TestLoadWaitStopsAtTheFirstDeadline$' ./cmd/nativebench
go test -p 1 -timeout 45s -run '^$' -bench '^BenchmarkSparseReadAndMissingEnd$/^16384$' -benchmem -benchtime=100ms ./internal/read
```

- Validate the timed action. Set up a real served read when the edit needs a shown line. Time only the intended operation. Afterwards verify the expected exit, diagnostic and exact bytes. A refused write has no successful-write timing. Reject missing samples, failed logging and unequal workloads.
- Keep the same fixtures, toolchain, bounds and output checks across revisions. Alternate their order. Report sample counts, median and spread. Identify diagnostics run outside a registered load gate. Keep the original registration and raw results intact.
- Use `-cpuprofile` and `-memprofile` and put both profiles and the `-o` test binary in a temporary directory for a single package. Inspect CPU and `go tool pprof -top -alloc_space` separately. Report bytes and allocations per operation, peak RSS and retained heap as different measures. For a GC claim, compare cycles and GC CPU for equal work. Run the race detector separately from allocation measurements.
- Prefer removing copies. Give a reusable buffer a clear owner, size bound and lifetime. Test growth, shrinkage, partial reads, errors and retained pages. Compare many small files with one large file and check memory after the batch. A process-wide pool needs evidence beyond a single faster sample.
- For agent efficiency, record the completed task, calls, output bytes, retries and verification. Include stderr and compare equivalent work. `scripts/measure.sh` measures its own input shapes. A byte count alone cannot establish time or tokens saved.
