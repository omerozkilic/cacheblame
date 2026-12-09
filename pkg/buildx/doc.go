// Package buildx knows the command line of `docker buildx build` without
// running it.
//
// It holds a static table of buildx v0.39.0's build flags, parses the user's
// buildx arguments into an [Invocation], rewrites them for cacheblame's own
// run, parses `docker buildx version` and `docker buildx inspect` output, and
// finds the newest ref in buildx's local state. Running docker is a frontend
// concern: callers supply a [Runner] (ADR-0010, ADR-0017).
//
// Privacy: build-arg values stay in an unexported field. They are returned only
// by [Invocation.BuildArgValues] and never appear in errors or in any
// formatting of an Invocation (CLAUDE.md rule 8, ADR-0019).
package buildx
