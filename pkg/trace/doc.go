// Package trace turns BuildKit progress into a build trace: the vertices of a
// build, merged by digest, with their inputs, timestamps and cache status.
//
// The input is the JSON-lines stream that `docker buildx build
// --progress=rawjson` writes to stderr, or the same stream replayed by
// `docker buildx history logs --progress=rawjson` (ADR-0015). The package
// consumes bytes only; running buildx is a frontend concern (ADR-0010).
//
// Privacy (CLAUDE.md rule 8, D6): vertex names, error messages, statuses, logs
// and non-JSON lines can contain expanded build-arg values and host paths. They
// are kept in memory for mapping and progress rendering only and are never
// formatted: Vertex, Status, Log, Event and BuildTrace implement String,
// GoString and Format without them. Only StepStatus is meant to be persisted.
package trace
