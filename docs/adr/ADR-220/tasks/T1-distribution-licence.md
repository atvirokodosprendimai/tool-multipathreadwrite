# Task ADR-220-T1: Carry the correct licence and attribution through distribution

**Depends-on:** none
**Covers:** none — no spec
**Estimated scope:** M
**Owner:** mrw maintainers
**Produces:** Apache-2.0 distribution with the original MIT notice
**Consumes:** none
**Data dependency:** hermetic
**Proof map:** v1

## Goal

Keep the licence, archived notices, package metadata and generated formula
consistent across the transition from v1.99.0 to v1.100.0.

## Affected Files

| File | Change | Why |
|------|--------|-----|
| `LICENSE`, `NOTICE` | distribute | preserve both sets of terms |
| `README.md`, `CONTRIBUTING.md`, `docs/bench/FAQ.md` | edit | distinguish new contributions from past releases |
| `cmd/opencode/mrw-plugin/{LICENSE,NOTICE,package.json,package-lock.json}` | distribute | the plugin has a separate package root |
| `.github/workflows/ci.yml` | edit | include notice in both archive shapes and link tagged terms |
| `scripts/brew_tap.py` | edit | supply and check the requested licence |
| `scripts/test_brew_tap.py`, `scripts/test_third_party_notices.py` | test | catch stale metadata and missing terms |

## Ordered Steps

1. [S1] Write the failing tests and confirm they are red on the previous distribution and renderer default. [proof: acceptance]
2. [S2] Preserve the MIT notice and ship Apache-2.0 in both archive shapes and the plugin. [proof: mutation]
3. [S3] Select the licence by numeric tag and reject a wrongly labelled formula before publication. [proof: mutation]

## Acceptance

```bash
python3 -B -m unittest discover -s scripts -p test_third_party_notices.py -v \
  && python3 -B -m unittest discover -s scripts -p test_brew_tap.py -v \
  && git diff --quiet "$(git merge-base HEAD origin/main)" -- internal cmd/mrw
```

## Tests

| Test name | File | Verifies | Covers | Steps |
|-----------|------|----------|--------|-------|
| `test_release_distributes_licences` | `scripts/test_third_party_notices.py` | original terms and distribution wiring | — | S1, S2 |
| `test_formula_tracks_distribution_licence` | `scripts/test_brew_tap.py` | old and new formula licences and refusal on drift | — | S1, S3 |

## Reachability

| Rung | Evidence |
|------|----------|
| 1 — exists | the tests inspect the real distribution roots and drive the publisher against a local Git remote |
| 2 — selected | CI runs both suites, packages the files and triggers the tap workflow |
| 3 — discoverable | the README and release page point to the terms |
| 4 — used | the owner requested the transition. Verify release and tap delivery separately, without user telemetry |

## Mutation Log
- 2026-12-17 · a3b11bd5* · mutant killed · exit 1 · `.github/workflows/ci.yml` · S2 drop the preserved MIT notice from the Windows archive · acceptance-sha256:326309b99f4c68fe8db967010f8db9e287d0fad00661b0fd841a4e667536fc7c
- 2026-12-17 · a3b11bd5* · mutant killed · exit 1 · `scripts/brew_tap.py` · S3 force the new release to keep MIT · acceptance-sha256:326309b99f4c68fe8db967010f8db9e287d0fad00661b0fd841a4e667536fc7c

## Invariants

- Both archive commands include `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`.
- A wrong licence cannot pass `validate_formula`.
- Earlier releases keep their published terms.

## Risks

The local tap double cannot prove the external renderer or GitHub publication.
Check the real pinned renderer and the published release separately.

## Stop Condition

Stop if the earlier notice is lost, the licence is ambiguous or a stale formula
can be pushed.

## Out of Scope

- New Go engine behaviour (permanent: boundary: this task changes distribution only).

## Verification Log
- 2026-12-17 · a3b11bd5* · exit 1 · `python3 -B -m unittest discover -s scripts -p test_third_party_notices.py -v \ …` · acceptance-sha256:326309b99f4c68fe8db967010f8db9e287d0fad00661b0fd841a4e667536fc7c · ms:1024 · steps:S1 · test-lock-sha256:1561626daed87d29df9df4e783ccff5be2a17edbe6782c7e02e600a774c67f00 · test-lock-file:docs/adr/locks/1561626daed87d29df9df4e783ccff5be2a17edbe6782c7e02e600a774c67f00.lock
  ```
  --- last 1 line(s) of stdout (3 raw, folded)
  THIRD_PARTY_NOTICES matches go.mod  (x3)
  --- last 10 line(s) of stderr (of 40 after folding 41 raw)
                       "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30")
                       ^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
  AssertionError: '7af6e48cee030c3dc930dcb949f12b7042f7644e839f82a8be2d0a6064351b6c' != 'cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30'
  - 7af6e48cee030c3dc930dcb949f12b7042f7644e839f82a8be2d0a6064351b6c
  + cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30
    (x2)
  ----------------------------------------------------------------------
  Ran 18 tests in 0.959s

  FAILED (failures=1)
  ```
- 2026-12-17 · a3b11bd5* · exit 0 · `python3 -B -m unittest discover -s scripts -p test_third_party_notices.py -v \ …` · acceptance-sha256:326309b99f4c68fe8db967010f8db9e287d0fad00661b0fd841a4e667536fc7c · ms:5160 · steps:S2
- 2026-12-17 · a3b11bd5* · exit 0 · `python3 -B -m unittest discover -s scripts -p test_third_party_notices.py -v \ …` · acceptance-sha256:326309b99f4c68fe8db967010f8db9e287d0fad00661b0fd841a4e667536fc7c · ms:4372 · steps:S3
- 2026-12-17 · a3b11bd5* · exit 0 · `python3 -B -m unittest discover -s scripts -p test_third_party_notices.py -v \ …` · acceptance-sha256:326309b99f4c68fe8db967010f8db9e287d0fad00661b0fd841a4e667536fc7c · ms:4325 · steps:S1,S2,S3
