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
| [CB010: Likely-ignorable path in the build context](CB010.md) | warning | `lint` |

## Lint (CB5xx)

| Code | Default severity | Reported by |
|---|---|---|
| [CB500: Whole build context copied before dependency install](CB500.md) | warning | `lint` |
| [CB501: Missing .dockerignore](CB501.md) | warning | `lint` |
| [CB502: Unpinned base image](CB502.md) | warning | `lint` |
| [CB503: Volatile ARG declared early](CB503.md) | warning | `lint` |

## Common fields

All `lint` findings have `confidence: "possible"` and a `docs` URL pointing at
their page. Lines are 1-based and inclusive. `evidence` never contains build-arg
or environment values, including Dockerfile defaults; references are shown as
written (for example `golang:${GO_VERSION}`). Fixes carry a `kind`, a `safe`
flag (an agent may apply `edits` without review only when `safe` is `true`), a
`description` and, unless the kind is `manual`, whole-line `edits`. After
applying one fix, re-run `cacheblame lint`: edits of different findings may
touch the same lines.
