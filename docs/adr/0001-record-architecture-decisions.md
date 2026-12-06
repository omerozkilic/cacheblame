# 0001. Record architecture decisions

- Status: Accepted
- Date: 2026-12-06

## Context

Decisions about language, licensing, interfaces and BuildKit integration have
long-lived consequences. Contributors need to understand why things are the way
they are without reconstructing past discussions.

## Decision

Record significant decisions as ADRs in `docs/adr/`, numbered sequentially, one
decision per file, using `template.md`. A decision is significant if it is hard
to reverse or affects the public contract, dependencies, licensing or security.

## Consequences

Pull requests that make such a decision include an ADR. Accepted ADRs are not
edited except for typos and status; reversals are new ADRs.
