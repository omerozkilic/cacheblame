# 0002. Project name: cacheblame

- Status: Accepted
- Date: 2026-12-06

## Context

The tool needs a short, memorable, searchable name that is free across the places
it will be published.

## Decision

Name the project **cacheblame**. The name mirrors `git blame`: it points at the
input — and the commit — responsible for a cache miss.

Availability checked on 2026-12-06: no package named `cacheblame` on PyPI, npm,
Homebrew (formula or cask) or the Go module proxy; no Docker Hub namespace; no
other GitHub repository; `cacheblame.{com,dev,io,sh,app}` reported unregistered
via RDAP.

## Alternatives considered

`cachesleuth`, `whyrebuild`, `layertrail`, `misscause`. Each was free but less
descriptive of the attribution capability or harder to remember.

## Consequences

"Blame" may read as negative; documentation frames it as attribution, as in
`git blame`.
