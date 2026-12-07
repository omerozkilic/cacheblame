# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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

[Unreleased]: https://github.com/omerozkilic/cacheblame/compare/v0.0.1...HEAD
[0.0.1]: https://github.com/omerozkilic/cacheblame/releases/tag/v0.0.1
