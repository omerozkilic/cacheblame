// Package dockerfile parses Dockerfiles with BuildKit's parser and maps the
// result into cacheblame's own model.
//
// BuildKit types never appear in this package's exported API (ADR-0012, D20),
// so BuildKit upgrades cannot break library users. The model carries 1-based
// line ranges only: BuildKit's parser has no column information.
//
// Privacy: ARG defaults and ENV values are never exposed by the model, its
// formatting methods, warnings or errors (CLAUDE.md rule 8, D8).
package dockerfile
