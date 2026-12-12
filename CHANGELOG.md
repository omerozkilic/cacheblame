# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `--format markdown` for `lint`, `build` and `explain`: the report as
  GitHub-flavoured Markdown, safe to post in a pull request comment.
- `--price-per-minute` and `--currency` for `build` and `explain`: the report
  and the text output show what the re-run steps cost (an upper bound).
  Adds the optional `estimatedLoss.cost` field to the JSON report.
- `--fail-on miss-before-step:N` exits 2 when the first cache miss is at a step
  earlier than N ([ADR-0020](docs/adr/0020-markdown-output-cost-estimate-and-miss-before-step.md)).

## [0.2.0] - 2026-12-10

`cacheblame build` and `cacheblame explain`: simple mode, locally.

### Added

- `cacheblame build [flags] [--] <docker buildx build args>`: runs
  `docker buildx build` unchanged, re-renders its progress on stderr and explains
  the build's cache misses: the first step that missed, its cause, the steps that
  re-ran as a consequence and the time they took. The build is compared with the
  previous build of the same context, Dockerfile, target and platform recorded on
  this machine; a first build is recorded and reported with its `lint` findings.
  cacheblame's flags come before the buildx arguments, or are written with `=`.
  Needs `docker buildx` v0.13.0 or later.
- `cacheblame explain [--ref REF] [-f FILE] [CONTEXT]`: explains a build that
  already ran from BuildKit's build history, without changing the build command.
  The default is the newest record whose context is `CONTEXT` or the current
  directory; `--ref` takes a record id, `<builder>/<node>/<id>` or `^N` (`^0` is
  the newest). Builds that cacheblame recorded can be explained after BuildKit
  drops them from its history (50 records / 48 hours). Needs `docker buildx`
  v0.21.0 or later.
- Causes:
  CB001 (file content changed),
  CB002 (file metadata changed),
  CB003 (file added or removed),
  CB010 in its build form (likely-ignorable path that changed),
  CB100 (instruction changed),
  CB101 (upstream stage changed) and
  CB900 (cause not determined), each with a page in `docs/codes/`.
- Report fields for `build` and `explain` (additive within `schemaVersion` 1):
  `mode`, `build`, `baseline`, `trace`, `firstMiss`, `failedStep`, `causes`,
  `consequences` and `estimatedLoss`, and the statuses `hit`, `miss` and
  `build-failed`.
- Fingerprint format v1 and a local store of build records in the state directory
  (`$XDG_STATE_HOME/cacheblame`, `~/.local/state/cacheblame`,
  `~/Library/Application Support/cacheblame` or `%LocalAppData%\cacheblame`).
  Records hold keyed digests (HMAC-SHA256 with a random local key), never
  build-arg or environment values.
- `--store DIR|file://DIR|none` (or `CACHEBLAME_STORE`) chooses where records are
  kept; `none` neither reads nor records builds.
- A hash cache of file content digests in the user cache directory, so a warm
  scan of the build context reads only changed files; `--no-hash-cache` hashes
  every file again.
- `--redact auto|on|off` masks build-arg values in the re-rendered progress on
  stderr (`auto`: on in CI or when stderr is not a terminal).
- `--fail-on unknown` and exit codes 3 (only `unknown` matched a CB900 cause),
  4 (the build failed), 130 and 143 (interrupted).
- Homebrew (`brew install omerozkilic/tap/cacheblame`) and Scoop
  (`scoop bucket add omerozkilic https://github.com/omerozkilic/scoop-bucket`,
  `scoop install cacheblame`) packages, published by the release workflow.
- A scenario catalog that builds each supported cause against real BuildKit in CI,
  and a performance check of warm context fingerprinting.

### Changed

- `--fail-on` evaluates causes as well as findings.
- SARIF output lists as rules only the codes that `lint` can emit, so codes
  registered for `build` and `explain` do not change `lint` SARIF.

### Fixed

- `lint` no longer reports a `custom-frontend` notice when the `# syntax=` directive
  selects the official frontend by digest alone (`docker/dockerfile@sha256:…`) or
  with a `docker.io/` prefix.
- The binary is about 1.5 MB smaller: `--version` no longer goes through a cobra
  template, which kept unused methods in the binary.

## [0.1.0] - 2026-12-08

`cacheblame lint` and the report contract.

### Added

- `cacheblame lint [CONTEXT]`: finds cache-hostile patterns in a Dockerfile and its
  build context without building, with the rules
  CB010 (likely-ignorable path in the build context),
  CB500 (whole build context copied before dependency install),
  CB501 (missing `.dockerignore`),
  CB502 (unpinned base image) and
  CB503 (volatile `ARG` declared early).
  `-f`/`--file` selects the Dockerfile; ignore files are looked up as BuildKit does.
- Report contract: JSON report `schemaVersion` 1 (`kind: "cacheblame.report"`) with
  a JSON Schema (draft 2020-12) embedded in `pkg/report` and published at
  <https://omerozkilic.github.io/cacheblame/schema/report-v1.json>, and one
  documentation page per code in `docs/codes/`.
- Output formats `text`, `json` and `sarif` (SARIF 2.1.0 for GitHub code scanning).
- `--fail-on` (`never`, `any`, `severity:<level>`, `code:CBnnn`; repeatable) with
  exit code 2 when a finding violates it. The default is `never`.
- Root `--version` flag, printing the same line as `cacheblame version`.
- Importable analysis packages under `pkg/` (`dockerfile`, `buildcontext`, `codes`,
  `report`, `lint`, `policy`, `render`).
- Third-party notices for compiled dependencies in `NOTICE`.
- Release smoke test that uploads `lint` SARIF output to GitHub code scanning in a
  sandbox repository.

### Changed

- A bare `cacheblame` invocation and `cacheblame help <unknown topic>` now print to
  stderr and exit 1.
- `--format` is a persistent root flag, validated per command (`version`:
  `text|json`; `lint`: `text|json|sarif`).
- Go 1.26.8 is the minimum Go version for building from source (BuildKit's
  Dockerfile parser requires it).

## [0.0.1] - 2026-12-07

First release: project foundations. cacheblame does not analyse builds yet.

### Added

- `cacheblame version` command with text and JSON output.
- Project documentation: vision, architecture, roadmap and architecture decision records.
- Continuous integration: tests on Linux, macOS and Windows, linting, cross-platform
  builds, vulnerability scanning and dependency licence checks.
- Community files: contributing guide, code of conduct, security policy, support
  and maintainers; issue forms, pull request template and labels.
- Code scanning with CodeQL and OpenSSF Scorecard.
- Release pipeline: reproducible binaries for Linux, macOS and Windows (amd64 and
  arm64), checksums signed with cosign, SBOMs, and a multi-arch container image on
  GitHub Container Registry.

[Unreleased]: https://github.com/omerozkilic/cacheblame/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/omerozkilic/cacheblame/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/omerozkilic/cacheblame/compare/v0.0.1...v0.1.0
[0.0.1]: https://github.com/omerozkilic/cacheblame/releases/tag/v0.0.1
