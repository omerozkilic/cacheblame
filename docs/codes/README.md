# Codes

Every finding and cause in a cacheblame report carries a stable code (`CBnnn`).
Agents and humans can key on these codes: they are part of the public report
contract ([ADR-0007](../adr/0007-agent-facing-report-contract.md),
[ADR-0013](../adr/0013-report-schema-v1.md)). Codes are provisional until v1.0,
then append-only. Each page below explains what the code means, why it breaks
the build cache, how cacheblame detects it, the `evidence` fields a finding
carries, the fix and known false positives.

Only the codes that cacheblame implements are documented here. The full planned
code table is in [ARCHITECTURE.md § 5](../ARCHITECTURE.md#5-cause-codes).

## Build context (CB0xx)

| Code | Default severity | Reported by |
|---|---|---|
| [CB001: File content changed](CB001.md) | note | `build`, `explain` |
| [CB002: File metadata changed](CB002.md) | warning | `build`, `explain` |
| [CB003: File added or removed](CB003.md) | note | `build`, `explain` |
| [CB010: Likely-ignorable path in the build context](CB010.md) | warning | `lint`, `build`, `explain` |

## Dockerfile (CB1xx)

| Code | Default severity | Reported by |
|---|---|---|
| [CB100: Instruction changed](CB100.md) | note | `build`, `explain` |
| [CB101: Upstream stage changed](CB101.md) | note | `build`, `explain` |

## Lint (CB5xx)

| Code | Default severity | Reported by |
|---|---|---|
| [CB500: Whole build context copied before dependency install](CB500.md) | warning | `lint` |
| [CB501: Missing .dockerignore](CB501.md) | warning | `lint` |
| [CB502: Unpinned base image](CB502.md) | warning | `lint` |
| [CB503: Volatile ARG declared early](CB503.md) | warning | `lint` |

## Unknown (CB900)

| Code | Default severity | Reported by |
|---|---|---|
| [CB900: Cause not determined](CB900.md) | warning | `build`, `explain` |

## Common fields

All `lint` findings have `confidence: "possible"` and a `docs` URL pointing at
their page. Lines are 1-based and inclusive. `evidence` never contains build-arg
or environment values, including Dockerfile defaults; references are shown as
written (for example `golang:${GO_VERSION}`). Fixes carry a `kind`, a `safe`
flag (an agent may apply `edits` without review only when `safe` is `true`), a
`description` and, unless the kind is `manual`, whole-line `edits`. After
applying one fix, re-run `cacheblame lint`: edits of different findings may
touch the same lines.

## Common fields of causes

`build` and `explain` report causes in `causes[]`. A cause has the fields of a
finding plus `step`, the 1-based number of the build step that missed (steps
are counted over the whole Dockerfile, as in the report's `firstMiss`).
Confidence is `likely` when the baseline is tied to the cache the build used
and the step was mapped from the build's provenance, and `possible`
otherwise; a notice explains each downgrade. Causes never contain build-arg,
`ARG`, `ENV` or `LABEL` values, or digests of them.

Only the codes that `lint` emits (CB010 and CB500–CB503) are SARIF rules: in
v0.2, `build` and `explain` do not write SARIF. Every code still has a rule
name, shown on its page.
