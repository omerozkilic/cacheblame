# 0006. Two-tier detection: simple mode and deep mode

- Status: Accepted
- Date: 2026-12-06

## Context

The only authoritative record of why a cache key changed is inside BuildKit, and
it is available only when `buildkitd` runs with `--save-cache-debug` — a debug
feature, not available on Docker's default builder and not a stable API. Most
users run the default builder in CI.

## Decision

Provide two tiers sharing one report model:

1. **Simple mode** — cacheblame records its own fingerprint of all build inputs
   and diffs it against a baseline. Works everywhere. Confidence `likely`.
2. **Deep mode** — when available, read BuildKit's cache-key debug data and diff
   key trees. Confidence `confirmed`. Falls back to simple mode otherwise.

## Alternatives considered

- **Deep mode only:** precise, but unusable for most users and fragile.
- **Simple mode only:** universal, but cannot see causes outside the inputs it
  models (e.g. subtle metadata) and can disagree with BuildKit.

## Consequences

Two code paths to maintain; the scenario catalog is required to keep them
consistent. Deep-mode access is isolated behind `pkg/debugdb` (see ARCHITECTURE §7).
