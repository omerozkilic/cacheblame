# 0011. Deep mode on ephemeral CI runners

- Status: Accepted
- Date: 2026-12-06

## Context

BuildKit's cache-key debug database lives in the builder's local state. Imported
remote caches do not carry it, so on a fresh CI runner there is no record of the
previous build's cache keys. Most cache misses that matter happen in CI.

## Decision

Deep mode supports ephemeral CI runners from v0.5. cacheblame persists the debug
records relevant to a build alongside the baseline fingerprint and restores or
diffs them on the next run. The transport (BuildKit's store/load debug endpoints
or an offline diff) is chosen after the v0.5 experiment and recorded in a
follow-up ADR.

## Alternatives considered

- **Local and persistent builders only in v0.5, CI later:** smaller first step,
  but delays confirmed explanations where users need them most.

## Consequences

v0.5 grows in scope and carries more uncertainty; the experiment at its start is
a hard gate. Persisted debug records follow the same redaction, size and
fork-safety rules as fingerprints.
