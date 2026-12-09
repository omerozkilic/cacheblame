# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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

[Unreleased]: https://github.com/omerozkilic/cacheblame/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/omerozkilic/cacheblame/compare/v0.0.1...v0.1.0
[0.0.1]: https://github.com/omerozkilic/cacheblame/releases/tag/v0.0.1
