# 0017. CLI conventions for build and explain

- Status: Accepted
- Date: 2026-12-09

## Context

Decision IDs (Dn) refer to the [v0.2 design](../plans/v0.2-design.md#10-decisions).

ADR-0014 fixed streams, formats and exit codes for `lint`. v0.2 adds
`cacheblame build`, a wrapper around `docker buildx build`, and `cacheblame
explain`, which explains a build after it ran.

What buildx v0.39.0 does that the wrapper has to handle:
- It exits 125 for flag errors and 1 for everything else, including a failed
  `RUN`.
- It prints progress, including rawjson, to stderr.
- It refuses rawjson together with `-q`.
- It writes no metadata file when the build fails.
- It writes to stdout with `-q`, `-o -` and some exporters.

Linking a Docker or BuildKit client library was measured:
- It adds 2.7 MB (moby client) or 11.1 MB (BuildKit client).
- None of them reads buildx's builder configuration.

## Decision

- **Syntax.**
  `cacheblame [global flags] build [cacheblame flags] [--] <buildx build arguments…>`.
  - cacheblame flags are recognised only before the first other argument (D21).
  - The rest is passed to `docker buildx build` verbatim.
  - A static table of buildx build flags locates the positional context, and a
    CI test keeps the table in sync with `--help`.
- **Arguments cacheblame reads but does not change:** `-f`, `--target`,
  `--platform`, `--build-arg` (values in memory only), `--build-context`,
  `--cache-from`, `--cache-to`, `--builder`, `--no-cache`,
  `--no-cache-filter`.
- **Arguments cacheblame owns:**
  - `--progress`: always rawjson; the user's value selects the re-render.
  - `-q`: emulated.
  - `--metadata-file`: copied to the user's path.
- **Rejected arguments:** `--call`, `--check`, `--print` (D22).
- **What is analysed** (D22):
  - Only local directory contexts with a single platform.
  - Other builds run normally with an `unsupported-context` notice.
- **Shelling out** (D29): cacheblame runs `docker buildx` v0.13.0 or later and
  links no Docker or BuildKit client. Process execution lives in `internal/`.
- **Streams** (D25, D26):
  - Progress is re-rendered as plain text on stderr. Non-JSON buildx output is
    copied to stderr verbatim. There is no TTY live view in v0.2.
  - The report goes to stdout.
  - When buildx writes to stdout, its stdout passes through, the text report
    goes to stderr, and `--format json` is rejected before the build.
- **Formats** (D24): `--format text|json`; the default `--fail-on` is
  `never`.
- **Exit statuses** (D27), with precedence 1 > 4 > 2 > 3:

  | Status | Meaning |
  |---|---|
  | 1 | cacheblame error, missing or too old docker/buildx, or buildx failed before any vertex; stdout is empty |
  | 4 | the build started and failed; a `build-failed` report is written |
  | 2 | `--fail-on` violated |
  | 3 | CB900 with `--fail-on unknown` |
  | 0 | otherwise, including an `analysis-incomplete` notice after a successful build (D23) |
  | 130 / 143 | SIGINT / SIGTERM: the signal is forwarded to buildx and no report is written |

- **First run** (D20): lint findings appear in a `build`/`explain` report
  only when there is no baseline.
- **`explain`.** The syntax is `cacheblame explain [--ref REF] [-f FILE] [CONTEXT]`.
  - Target, platform, args and Dockerfile come from the history record; the
    context comes from the working tree.
  - A stored fingerprint of the same build ref is reused.
  - Exit 4 if the recorded build failed. Exit 1 if history is unavailable or
    the record was evicted with no stored fingerprint.

## Alternatives considered

- **cacheblame flags anywhere in the command line:** collides with future buildx
  flags.
- **A mandatory `--`:** safe, but not a drop-in prefix.
- **Propagating buildx's exit statuses:** 1 and 125 collide with cacheblame's
  meanings.
- **Exit 4 for every buildx failure:** reports "build failed" when no build ran.
- **The BuildKit client or progressui for a live TTY view:** +11 MB, and still
  no buildx builder configuration.
- **Failing when analysis fails:** breaks pipelines whose build succeeded.
- **`--report-file`:** an output-file flag that ADR-0014 avoided. It can be
  added later without breaking anything.

## Consequences

- For most invocations, `cacheblame build` is a drop-in prefix to `docker
  buildx build`.
- The flag table has to follow buildx releases. A CI test catches drift.
- Exit statuses 130 and 143 are documented. CI integrations treat them as
  failures.
- Users of a TTY see plain progress instead of buildx's live view.
