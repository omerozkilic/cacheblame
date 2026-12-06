# 0004. License: Apache-2.0

- Status: Accepted
- Date: 2026-12-06

## Context

The project depends on and may contribute back to Apache-2.0 projects (Moby,
BuildKit, buildx), and should be easy for companies to adopt.

## Decision

License cacheblame under the Apache License 2.0, with a `NOTICE` file.

## Alternatives considered

- **MIT:** shorter, but no explicit patent grant and differs from the ecosystem.
- **MPL-2.0 / GPL family:** reciprocal obligations would slow corporate adoption
  and complicate upstream contribution.

## Consequences

Dependency licences are checked in CI with `go-licenses`; only licences
compatible with Apache-2.0 (Apache-2.0, MIT, BSD, ISC, MPL-2.0 as a dependency)
are allowed.
