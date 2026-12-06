# 0007. Agent-facing report contract

- Status: Accepted
- Date: 2026-12-06

## Context

AI coding agents open, review and merge a growing share of changes, and they are
both a cause of cache misses and a consumer of their explanations. Free-form text
is unreliable for agents; changing output silently breaks automations.

## Decision

Treat machine-readable output as a public API from v0.1:

- Stable cause codes (`CBnnn`) with one documentation page each.
- A JSON report described by a published JSON Schema with `schemaVersion`.
- Confidence levels (`confirmed`, `likely`, `possible`).
- Fixes expressed as an enumerated set of mechanically applicable kinds.
- Documented exit codes.
- Additive-only changes within a schema version; codes and schema frozen at v1.0.

The same contract is exposed through the CLI, the GitHub Action and the MCP server.

## Consequences

Every finding must be modelled before it is rendered. Human-readable text is a
rendering of the report, never the other way round. Golden tests guard the contract.
