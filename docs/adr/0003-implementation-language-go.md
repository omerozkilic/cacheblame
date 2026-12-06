# 0003. Implementation language: Go

- Status: Accepted
- Date: 2026-12-06

## Context

cacheblame must parse Dockerfiles exactly as BuildKit does, honour `.dockerignore`
exactly as BuildKit does, talk to BuildKit APIs, and ship as a single binary for
CI runners and developer machines on Linux, macOS and Windows.

## Decision

Implement cacheblame in Go.

## Alternatives considered

- **Python:** fast to prototype, but would need to reimplement the Dockerfile
  parser and ignore-pattern semantics, risking subtle mismatches; distribution
  requires an interpreter.
- **Rust:** single binary and strong safety, but no first-party BuildKit or
  Dockerfile libraries; everything would be reimplemented.

## Consequences

- Reuse BuildKit's parser and `moby/patternmatcher` directly, eliminating a class
  of "our parsing differs from Docker's" bugs.
- Static, cross-compiled binaries via GoReleaser.
- Contributors from the Docker/Kubernetes ecosystem already know the language,
  and code can be proposed upstream without translation.
