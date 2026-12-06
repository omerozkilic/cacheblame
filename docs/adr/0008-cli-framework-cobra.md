# 0008. CLI framework: cobra

- Status: Accepted
- Date: 2026-12-06

## Context

The CLI has several subcommands, shared global flags, shell completion and
generated reference documentation.

## Decision

Use `github.com/spf13/cobra` (Apache-2.0).

## Alternatives considered

- **urfave/cli:** simpler, less familiar in this ecosystem.
- **kong:** elegant struct-based definitions, smaller community.

## Consequences

Familiar to contributors from Docker, kubectl and gh; built-in completion and
doc generation. Command logic stays in plain functions so cobra remains a thin layer.
