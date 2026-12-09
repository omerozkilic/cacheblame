// Package buildxexec runs `docker` as a subprocess. It implements
// [buildx.Runner] for the CLI: pkg/ never starts processes or handles signals
// (ADR-0010, ADR-0017).
//
// [Runner.Stream] runs a build: stdin is inherited, stdout is copied to the
// caller's writer, stderr is split into lines for the progress parser, and
// SIGINT/SIGTERM received by cacheblame are forwarded to docker before it is
// waited for. [Inspect] reads the builder and reports an unreachable Docker
// daemon as [ErrDaemonUnreachable].
//
// Privacy: errors never contain the arguments passed to docker, which may
// carry build-arg values (CLAUDE.md rule 8).
package buildxexec
