// Package report is cacheblame's public report model (ADR-0007, ADR-0013).
//
// A Report is the JSON document every command produces: an envelope (kind,
// schemaVersion, tool, command, status, inputs, summary), the findings and
// the notices. Its JSON shape is described by the embedded JSON Schema
// (Schema), published at SchemaID. Within schemaVersion 1 changes are
// additive only: fields, codes and enum values are never removed, renamed or
// retyped.
//
// Privacy: reports never contain build-arg or env values, including
// Dockerfile defaults, and paths are relative and slash-separated
// (CLAUDE.md rule 8, D8). Producers are responsible for upholding this.
package report
