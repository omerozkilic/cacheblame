# 0009. Repository location and module path

- Status: Accepted
- Date: 2026-12-06

## Context

In Go the repository URL is the module path; changing it later breaks importers.

## Decision

Host at `github.com/omerozkilic/cacheblame`; module path
`github.com/omerozkilic/cacheblame`.

## Alternatives considered

A dedicated GitHub organisation (`github.com/cacheblame/cacheblame`) would ease
adding maintainers and sibling repositories (Homebrew tap, Action) but adds
administrative overhead now.

## Consequences

If the project moves to an organisation later, GitHub redirects the repository,
and a new major version or a vanity import path can be introduced; this decision
would be superseded by a new ADR.
