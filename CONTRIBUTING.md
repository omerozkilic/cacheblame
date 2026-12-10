# Contributing to cacheblame

Thank you for your interest in cacheblame! This document explains how to propose
changes. By participating you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Before you start

- Read the [vision](docs/VISION.md), [architecture](docs/ARCHITECTURE.md) and
  [roadmap](docs/ROADMAP.md). Work is planned milestone by milestone; changes
  outside the current milestone should start as an issue or a roadmap PR.
- For anything larger than a small fix, open an issue first so we can agree on
  the approach.
- Security problems are never reported in public issues — see [SECURITY.md](SECURITY.md).

## Development setup

Prerequisites:

- Go 1.26 or newer
- Docker with Buildx v0.39.0 or newer (for the build scenarios)
- [golangci-lint](https://golangci-lint.run/) v2, built with Go 1.26 or newer
- `make`

```bash
git clone https://github.com/omerozkilic/cacheblame
cd cacheblame
make test lint build
./bin/cacheblame version
```

## Workflow

1. Create a branch from `main`. One logical change per branch and pull request.
2. **Write the test first.** Add a failing test that describes the behaviour, make
   it pass, then refactor. Every production change needs a test that required it.
3. Renderers and reports are covered by golden files in `testdata/`. Regenerate
   them with `go test ./... -update` and review the diff before committing.
4. Run `make test lint` locally.
5. Open a pull request and fill in the template. CI must be green.

## Build scenarios

`build` and `explain` are tested against real BuildKit by the scenario catalog in
[`testdata/scenarios/build/`](testdata/scenarios/build/README.md): one directory
per case, built, changed and built again, with the expected causes and a golden
report. They skip unless `CACHEBLAME_BUILD_SCENARIOS=1` is set. CI pins buildx
v0.39.0 and BuildKit v0.35.1 in a builder of its own; to run them the same way:

```bash
docker buildx create --name cacheblame-scenarios --driver docker-container \
  --driver-opt image=moby/buildkit:v0.35.1
CACHEBLAME_BUILD_SCENARIOS=1 BUILDX_BUILDER=cacheblame-scenarios \
  go test ./internal/scenario/ -run TestBuildScenarios -count=1 -v
```

`BUILDX_BUILDER` selects the builder (default: the current one). Add `-update` to
rewrite a scenario's `expected.json`, and review the diff. The runner points
`XDG_STATE_HOME`, `XDG_CACHE_HOME` and `CACHEBLAME_STORE` at temporary
directories, so your own store and hash cache are not touched. The scenario
README explains how to add one; `go test ./internal/scenario/ -run
TestBuildScenarioFilesValid` checks scenario files without Docker.

## Performance check

Fingerprinting a 50,000-file build context must take less than 3 seconds warm.
The CI `perf` job runs:

```bash
CACHEBLAME_PERF=1 go test ./pkg/buildcontext/ ./pkg/fingerprint/ -run '^TestPerf' -count=1 -v
go test ./pkg/buildcontext/ -run '^$' -bench 'Scan.*50k' -benchtime 3x
```

The tests skip without `CACHEBLAME_PERF`; the benchmarks are informational.

## Merging

`main` is protected by a repository ruleset:

- Changes land only through pull requests; direct pushes, force pushes and branch
  deletion are blocked for everyone, including maintainers.
- Required checks: `ci-ok` (tests, lint, builds, vulnerability and licence checks,
  release-config check), `Analyze (go)` (CodeQL) and `pr-title`.
- The branch must be up to date with `main`, review conversations must be resolved,
  and history stays linear: pull requests are **squash-merged** only.
- Release tags (`v*`) can only be created by maintainers and can never be moved or
  deleted.

## Commit messages and PR titles

We use [Conventional Commits](https://www.conventionalcommits.org/). PR titles are
checked automatically, and pull requests are squash-merged, so the PR title becomes
the commit on `main`.

| Type | Use for |
|---|---|
| `feat` | A user-visible feature |
| `fix` | A bug fix |
| `docs` | Documentation only |
| `test` | Tests only |
| `refactor` | Code change that neither fixes a bug nor adds a feature |
| `perf` | Performance improvement |
| `ci` | CI configuration |
| `build` | Build system, release tooling, dependencies |
| `chore` | Maintenance that does not fit elsewhere |
| `revert` | Reverting a previous change |

Breaking changes add `!` after the type (`feat!: …`) and a `BREAKING CHANGE:` footer.

## Architecture decisions

Decisions that are hard to reverse, or that affect the public JSON contract,
dependencies, licensing or security, are recorded as an
[Architecture Decision Record](docs/adr/) in the same pull request. Copy
[`docs/adr/template.md`](docs/adr/template.md) and take the next number.

## The report contract

The JSON report, its schema and the `CBnnn` cause codes are a public API used by
CI automation and AI agents (ADR-0007). Within a `schemaVersion`, fields and codes
may be added but never removed, renamed or retyped.

## AI-assisted contributions

AI-assisted contributions are welcome. [`CLAUDE.md`](CLAUDE.md) contains the rules
coding agents must follow in this repository. You remain responsible for every
line you submit: review it, test it and be able to explain it.

## Licensing of contributions

Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in cacheblame shall be under the terms and conditions of the Apache License, Version 2.0, without any additional terms or conditions (Apache-2.0, Section 5). No CLA or DCO sign-off is required.
