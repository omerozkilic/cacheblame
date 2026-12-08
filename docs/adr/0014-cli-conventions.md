# 0014. CLI conventions

- Status: Accepted
- Date: 2026-12-08

## Context

Decision IDs (Dn) refer to the [v0.1 design](../plans/v0.1-design.md#7-decisions).

Agents and CI scripts parse cacheblame's stdout and key on its exit status. v0.0
printed help to stdout with exit 0 for a bare `cacheblame` and for an unknown
help topic, and only `version` had a `--format` flag. v0.1 adds the first command
with a policy-driven exit status (`lint`), so the conventions must be fixed now
and shared by every later command.

## Decision

- **Streams.** stdout carries only output that was explicitly requested (a
  report, `--help`, `help`, `--version`). Everything else goes to stderr. A
  non-zero exit always has a message on stderr.
- **Bare invocation and unknown help topics** (D23): bare `cacheblame` prints
  usage to stderr and exits 1; `cacheblame help <unknown>` prints
  `Error: unknown help topic "<topic>"` to stderr and exits 1. Explicit
  `--help`, `help` and `help <command>` print to stdout and exit 0.
- **Output format** (D24): one persistent root flag `--format`, without
  shorthand, validated per command (`version`: `text|json`; `lint`:
  `text|json|sarif`). `-o` is left for `docker buildx build` output (passed
  through by `cacheblame build` in v0.2) and `-f` means "Dockerfile". Reports go
  to stdout; files via shell redirection.
- **Root `--version`** prints the same line as `cacheblame version`.
- **Exit codes** (ARCHITECTURE §6), applied to `lint`: `0` ran successfully and no
  finding violates `--fail-on`; `1` cacheblame error (missing, unreadable or
  unparsable Dockerfile, bad flag or policy, internal error), stdout empty; `2` at
  least one finding violates `--fail-on`. `3` and `4` are not produced by `lint`.
  Precedence `1 > 4 > 2 > 3` is implemented once in `pkg/policy` and reused by
  every command.
- **Parse errors** (D25): exit 1 with `Error: <file>:<line>: <message>` on stderr
  and nothing on stdout.
- **`--fail-on` grammar** (D26, D27): `--fail-on <term>[,<term>…]`, repeatable.
  Terms: `never`, `any`, `severity:<note|warning|error>` (at or above),
  `code:CBnnn`, `unknown` (CB900, exit 3). `miss-before-step:N` is reserved for
  v0.3 and rejected as not supported yet; unknown terms are an error (exit 1).
  The default for `lint` is `never`. The `cause:CBnnn` spelling in earlier
  drafts is replaced by `code:CBnnn`.
- **Colour** (D19): text output is coloured only when stdout is a character
  device and `NO_COLOR` is unset or empty; detection uses the standard library
  only and lives in `internal/cli`. Renderers receive a boolean option. There is
  no colour flag.

## Alternatives considered

- **Help on stdout with exit 0 for bare invocations:** familiar, but breaks the
  stdout contract and lets a mistyped help topic look successful.
- **`--json` alias or `-o/--output`:** convenient, but two spellings for one
  setting, and clashes with buildx's `-o` and with "output file" expectations.
- **Default `--fail-on severity:warning`:** behaves like most linters, but
  adopting cacheblame would immediately break pipelines on heuristic findings.
- **Parse errors as a report with an error status, or as a finding code:**
  machine-readable, but breaks "stdout empty on error", and a parse error is not
  a cache cause.
- **`--color auto|always|never`:** full control, at the cost of another global
  flag.

## Consequences

- Behaviour change from v0.0: bare `cacheblame` and unknown help topics exit 1;
  `version --format` becomes a persistent root flag (same spelling).
- Every command shares one exit-code mapping and one policy parser, so the
  GitHub Action (v0.3) can reuse `pkg/policy`.
- CI logs are uncoloured unless the runner provides a TTY.
