# ADR-220: Distribute mrw under Apache-2.0 and preserve the original MIT notice

**Status:** Accepted
**Accepted:** 2026-12-17 by Zy — “Taip, Matyt metas migruoti Apche 2.0”
**Date:** 2026-12-17
**Owner:** mrw maintainers
**Spec:** None — no spec stage
**Cross-references:** ADR-089, ADR-172, #757, `CONTRIBUTING.md`
**Governs:** `LICENSE`, `NOTICE`, `.github/workflows/ci.yml`, `cmd/opencode/mrw-plugin/package.json`, `scripts/brew_tap.py`
**Enforced-by:** `scripts/test_third_party_notices.py::test_release_distributes_licences`, `scripts/test_brew_tap.py::test_formula_tracks_distribution_licence`
**Invalidates:** none — checked. ADR-172 still owns tap authorization and publication. The dependency notices remain generated from their original sources.
**Served-path change:** Release archives, the OpenCode package and the Homebrew formula identify Apache-2.0 from v1.100.0, with the original MIT terms preserved for earlier material.

## Context

The project used [MIT](https://opensource.org/license/mit). The owner chose
[Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) for future
distribution and contributions. Existing copies retain their terms. The
change cannot grant additional patent rights on behalf of earlier contributors.

## Existing Primitives Audit

The release workflow already includes the project licence alongside the Go
dependency notices. The OpenCode package has its own distribution root. The
pinned renderer in ADR-172 accepts an explicit licence in `renderFormula`,
but its command line always takes the MIT default.

## Decision

1. Use the unmodified Apache-2.0 text in `LICENSE` for mrw as a whole. Preserve
   the full prior copyright and permission notice in `NOTICE`. Apply the new
   contribution terms prospectively. Leave old tags and third-party terms intact.
2. Include both files in ZIP and tar archives and the standalone plugin. Link
   the tagged notices from the release for users of raw binaries. Keep the
   existing asset names and checksum manifest.
3. Render the licence for the release tag. The first Apache-2.0 tag is
   `v1.100.0`. A repair from the default branch can still target the previous
   current MIT release. Refuse a missing, repeated or wrong licence before
   pushing a formula.

## Alternatives Considered

- Keeping MIT would omit the owner's chosen express patent terms for new work.
- Replacing the sole licence file would drop the original notice from copies.
- Editing the tap by hand would be undone by the next run of ADR-172.

## Component / Boundary Impact

The project and plugin distribute their own notices. The tap publisher uses
the existing pinned generator and credential boundary. CLI and MCP behaviour,
stored data and exit codes stay unchanged.

## Wiring & Contract Changes

| Surface | Producer | Consumer |
|---------|----------|----------|
| Project terms and attribution | repository and CI archive step | source, archive and raw binary recipients |
| Package terms | plugin directory and npm metadata | OpenCode users |
| Formula licence | pinned renderer and publisher | Homebrew |

## Inter-task Contracts

None — a single task keeps distribution and attribution together.

## Implementation

See [tasks](ADR-220/tasks/README.md) and [T1](ADR-220/tasks/T1-distribution-licence.md).

## Consequences

The licence and notice appear in two package roots. Tests check their
contents for drift. A later licence transition must update the tag boundary.

## Out of Scope

- Changing dependency licences (permanent: boundary: each dependency retains its own terms).
- Replacing published releases (permanent: boundary: each historical tag retains its terms).

## Risks

| Risk | Mitigation |
|------|------------|
| An archive or package drops the MIT notice | Check both archive commands and compare package notices byte for byte. |
| A tap replay uses the current checkout's licence | Test both sides of the numeric version boundary and inspect the served formula. |

## Rollback

Before publication revert the distribution change as a unit. After publication
preserve the issued terms and tags. Any correction ships in a new release after
review of the affected rights.

## Follow-ups

Verify the published archive contents and the downstream formula at release time.
