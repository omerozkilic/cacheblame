# CLAUDE.md

Guidance for AI coding agents working in this repository. Human contributors:
see [CONTRIBUTING.md](CONTRIBUTING.md) (added in v0.0).

## Project

cacheblame explains why a Docker build cache missed. Read before working:
[docs/VISION.md](docs/VISION.md), [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md),
[docs/ROADMAP.md](docs/ROADMAP.md), [docs/adr/](docs/adr/).

## Rules

1. **Stay on the roadmap.** Only work that belongs to the current milestone in
   `docs/ROADMAP.md`. Anything else is proposed first (issue or roadmap PR), not built.
2. **Test first.** Write a failing test, make it pass, then refactor. No production
   code without a test that required it. Renderers and reports use golden files.
3. **One change, one branch, one pull request.** Never commit directly to `main`.
   Keep PRs small and focused.
4. **Conventional Commits** for commit messages and PR titles
   (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `ci:`, `build:`, `chore:`).
5. **Record significant decisions as ADRs** in `docs/adr/` (template provided):
   anything hard to reverse or affecting the public contract, dependencies,
   licensing or security.
6. **The report contract is a public API** (ADR-0007). Do not remove, rename or
   retype JSON fields or cause codes; changes are additive within a `schemaVersion`.
7. **Core stays frontend-free** (ADR-0010): `pkg/` never imports `cmd/`,
   `integrations/`, cobra or CI-specific code.
8. **Privacy.** Never print or persist build-arg/env values in plain text; never
   add telemetry.
9. **English** for all code, comments, docs, commit messages and PRs.

## Commands

Filled in as tooling lands in v0.0 (build, test, lint, release snapshot).
