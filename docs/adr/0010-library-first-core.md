# 0010. Library-first core

- Status: Accepted
- Date: 2026-12-06

## Context

The analysis must be reachable from a CLI, a GitHub Action, a GitLab template and
an MCP server, and may one day be proposed to upstream Docker tooling.

## Decision

Implement all analysis in importable packages under `pkg/`, with no dependency on
cobra, CI platforms or terminal output. Frontends live in `cmd/` and
`integrations/` and depend on `pkg/`, never the reverse.

## Consequences

Slightly more interface design up front; in exchange the core is testable in
isolation, reusable by other tools, and portable upstream.
