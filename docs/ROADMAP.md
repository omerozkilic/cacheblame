# cacheblame — Roadmap

Each release has a goal, a scope, a definition of done (DoD) and an effort
estimate (S ≈ 1–2 weeks, M ≈ 3–4 weeks, L ≈ 5–8 weeks of part-time work).
Releases follow [Semantic Versioning](https://semver.org/); before 1.0, minor
versions may contain breaking changes, which are always called out in the changelog.

Work not listed here is out of scope until the roadmap is updated through a PR.

| Version | Theme | Effort |
|---|---|---|
| v0.0.x | Foundations: repository, CI, release pipeline | S |
| v0.1 | `lint`: value on day one, the report contract | M |
| v0.2 | `build` / `explain`: simple mode, locally | L |
| v0.3 | CI-first: GitHub Action, PR prediction, blame | L |
| v0.4 | Beyond the context: args, base images, platform, cache import | M |
| v0.5 | Deep mode: BuildKit cache-key debug data, locally and in CI | L+ |
| v0.6 | Everywhere: remote cache backends, bake/Compose, GitLab, what-if, cost trends | L |
| v0.7 | Agents: MCP server, agent instructions, opt-in auto-fix PRs | M |
| v1.0 | Stable: frozen contract, compatibility matrix, documentation site | M |

---

## v0.0.x — Foundations

**Goal:** a professional, secure repository in which an empty CLI is built,
tested, signed and released by automation alone.

Scope:
- Go module `github.com/omerozkilic/cacheblame`; `cacheblame version` command (cobra).
- Community files (see [checklist](#open-source-checklist)): LICENSE, NOTICE, README,
  CONTRIBUTING, CODE_OF_CONDUCT, SECURITY, SUPPORT, MAINTAINERS, CHANGELOG.
- `.github/`: issue forms, PR template, CODEOWNERS, labels, Dependabot.
- CI: `go test -race`, `golangci-lint`, `go vet`, `govulncheck`, build matrix
  (linux/macOS/windows × amd64/arm64), CodeQL, OpenSSF Scorecard, license check.
- Release: GoReleaser on tag → archives, checksums, cosign signatures, SBOM,
  auto-generated release notes; container image on GHCR.
- Branch protection on `main`; Conventional Commits enforced on PR titles.

**DoD:** pushing tag `v0.0.1` produces a signed GitHub release with binaries for
six OS/arch pairs, an SBOM and a GHCR image; all CI checks are required and green;
Scorecard runs.

## v0.1 — `lint` and the report contract

**Goal:** useful the first time someone runs it, with no build history; establish
the output contract agents will rely on.

Scope:
- Dockerfile model on BuildKit's parser; `.dockerignore` via `moby/patternmatcher`.
- `cacheblame lint` with rules CB500–CB503 and CB010 (static form).
- Report model + JSON Schema `schemaVersion: 1` (draft); cause-code registry and
  one documentation page per code (`docs/codes/`).
- Renderers: text, JSON, SARIF (GitHub code scanning shows findings on Dockerfile lines).
- Exit-code contract and `--fail-on`.
- Scenario catalog scaffolding (`testdata/scenarios/`) with lint scenarios.

**DoD:** lint runs on cacheblame's own Dockerfile and 10 popular open-source
Dockerfiles without false crashes; every finding has a code, a doc page and,
where safe, a mechanical fix; SARIF uploads render in GitHub; golden tests cover
all renderers.

## v0.2 — Simple mode, locally

**Goal:** explain context-driven misses on a developer machine.

Scope:
- **Research spike (first):** `--progress=rawjson` vs BuildKit build history for
  first-miss detection and vertex→instruction mapping, per driver; record an ADR.
- `pkg/buildcontext`: parallel hashing, Merkle tree, hash cache.
- Fingerprint format v1 and local store (`$XDG_STATE_HOME/cacheblame`).
- `cacheblame build` (wrapper) and `cacheblame explain` (post-hoc from history;
  args/target/platform from the history record, context from the working tree).
- Baseline selection rules (ARCHITECTURE §3) and baseline identity in reports.
- First-run behaviour: lint findings + baseline recorded, never an empty report.
- Causes CB001–CB003, CB010, CB100, CB101; consequence propagation; time-loss estimate.
- CB900 for misses that v0.2 cannot attribute: inputs unchanged since the baseline
  (pruned cache, recreated builder) or inputs it does not model yet (named contexts,
  build args, base images), so a miss is never reported without a cause.
- Redaction (`pkg/redact`) on by default for values.
- Scenario catalog: one real-BuildKit scenario per supported code.

**DoD:** each supported code has a passing scenario that builds twice against
real BuildKit and asserts the exact cause; `explain` works without changing the
build command when history is available; fingerprinting a 50k-file context takes
< 3 s warm.

## v0.3 — CI-first

**Goal:** the first place cacheblame meets most users is a pull request.

Scope:
- GitHub Action (composite, pinned by SHA), used as a step after
  `docker/build-push-action` (`explain`) or as a wrapper (`build`): writes the job
  summary, uploads the JSON report and fingerprint.
- Baseline stored next to the cache it describes, keyed by cache source/scope,
  target and platform.
- Baseline storage: GitHub Actions artifact and cache backends; baseline = last
  successful build on the base branch.
- `cacheblame predict`: on pull requests, predict misses without building and post
  a single, updatable PR comment (fork-safe `workflow_run` design, see
  ARCHITECTURE §8).
- `pkg/blame`: attribute changed inputs to commits and pull requests.
- Policy gate: `--fail-on "miss-before-step:3"`, `--fail-on code:CB010`, …
- Money estimate from a configurable per-minute runner price.
- Markdown renderer.

**DoD:** the Action runs on cacheblame's own repository and on 3 external public
repositories; a PR that adds an ignorable directory to the context receives a
correct prediction comment before merge; fork PRs cannot obtain write tokens.

## v0.4 — Beyond the build context

**Goal:** explain misses whose cause is not a file.

Scope:
- CB200/CB201 build-arg and ENV changes (with ARG scoping across stages).
- CB300 base image digest changed under the same tag (registry digest resolution).
- CB301 platform; multi-stage propagation and `COPY --from`.
- CB400–CB403: cache not imported, import failed/expired, scope collision,
  builder change — clearly separated from "input changed".
- CB011 nondeterministic inputs from the last *N* fingerprints (`pkg/history`).

**DoD:** scenario catalog covers every CB0xx–CB4xx code with real BuildKit;
an expired/missing GHA cache is reported as CB401/CB400, never as an input change.

## v0.5 — Deep mode

**Goal:** `confirmed` explanations from BuildKit's own cache-key data, on
developer machines, persistent builders and ephemeral CI runners.

Scope:
- **Manual experiment (first, before any code):** start `buildkitd` with
  `--save-cache-debug --debugaddr 127.0.0.1:6060`, run two builds with a known
  difference, and diff the records by hand via `/debug/cache/lookup` and
  `/debug/cache/all`. Repeat across two fresh builder instances to validate moving
  records between runs (`/debug/cache/store`, `POST /debug/cache/load`, or offline
  diff). Capture the findings and fixtures in an ADR; confirm the minimum
  BuildKit version.
- `pkg/debugdb`: client, version adapters, cache-key tree diff to the leaf,
  mapping leaves back to cause codes; access through `docker exec` for the
  `docker-container` driver.
- CI support: persist filtered debug records with the baseline (GHA artifact/cache
  store), restore them on the next ephemeral runner, and enable
  `--save-cache-debug` through the GitHub Action's builder setup (opt-in).
- Fallback to simple mode with an explicit reason.
- Canary workflow against BuildKit `master`; recorded fixtures per release.
- Core packages documented as a stable-enough Go library (upstream-friendly).

**DoD:** for every scenario whose cause is visible in cache-key data (CB001–CB003,
CB100–CB101, CB200–CB201, CB300–CB301), deep mode yields the same or a more
specific cause than simple mode with `confidence: confirmed`; ≥ 90% correct
attribution on those scenarios; the canary has run green for two consecutive
weeks. Codes not provable from cache keys (CB010, CB011, CB4xx, blame) remain
simple-mode findings. The same results hold in a GitHub Actions workflow on
fresh runners, with the debug records restored from the previous run.

## v0.6 — Everywhere

**Goal:** cover the ways real teams build and cache.

Scope:
- Remote cache backends: `gha`, `registry`, `s3` (and `local`) — import diagnostics
  and scope analysis per backend.
- `docker buildx bake` and Docker Compose build targets (one report per target).
- GitLab CI template; OCI-registry fingerprint store for non-GitHub CI.
- `cacheblame whatif`: replay history under a hypothetical `.dockerignore`/reorder.
- `cacheblame history` / `report`: hit-rate and cost trends, weekly summary output.

**DoD:** each backend has an integration test proving CB401/CB402 detection; a
bake file with three targets produces three reports; `whatif` results match an
actual rebuild in the scenario catalog.

## v0.7 — Agents

**Goal:** agents can find, understand and fix cache misses without a human.

Scope:
- `cacheblame mcp`: MCP server (stdio) with tools `lint`, `explain`, `predict`,
  `whatif` and resources for cause-code docs.
- Ready-made agent instructions (an `AGENTS.md` snippet and equivalents for common
  coding agents) describing when to call cacheblame and how to apply fixes.
- Opt-in auto-fix: the Action can open a PR applying mechanical fixes
  (`dockerignore-append`, `pin-base-image`), never enabled by default, with
  least-privilege token guidance.

**DoD:** an end-to-end test where an agent harness receives a failing CI report
and produces a correct `.dockerignore` fix using only the JSON contract and MCP
tools; auto-fix PRs are authored by a clearly labelled bot identity and never touch files other
than those in the fix.

## v1.0 — Stable

**Goal:** a contract people and agents can depend on.

Scope:
- JSON schema v1 and cause codes frozen; deprecation policy published.
- Compatibility matrix (Docker Engine, buildx, BuildKit, drivers, CI platforms)
  generated from CI.
- Documentation site (usage, how it works, every cause code, examples).
- Security review of the Action and MCP server; Scorecard ≥ 8; OpenSSF Best
  Practices badge (passing).

**DoD:** no breaking change to the contract in the last two minor releases;
every row of the matrix is backed by a CI job; docs site published.

---

## Open-source checklist

| Item | Purpose | Release |
|---|---|---|
| `LICENSE` (Apache-2.0) + `NOTICE` | Terms of use; patent grant; attribution notices | v0.0 |
| `README.md` | What, why, quick start, badges; demo GIF from v0.2 | v0.0 (GIF v0.2) |
| `CONTRIBUTING.md` | Dev setup, workflow, Conventional Commits, testing expectations | v0.0 |
| `CODE_OF_CONDUCT.md` | Contributor Covenant 2.1 | v0.0 |
| `SECURITY.md` | Private vulnerability reporting via GitHub advisories; supported versions | v0.0 |
| `SUPPORT.md` | Where to ask questions (Discussions) vs file bugs | v0.0 |
| `MAINTAINERS.md` | Who maintains; `GOVERNANCE.md` added when there are ≥ 2 maintainers | v0.0 / later |
| `CHANGELOG.md` | Keep a Changelog format, generated sections from Conventional Commits | v0.0 |
| Issue forms (bug, feature) + config | Structured reports; bug form asks for `cacheblame version`, Docker/BuildKit versions, redacted report | v0.0 |
| PR template | Checklist: tests, docs, changelog | v0.0 |
| `CODEOWNERS` | Automatic review requests | v0.0 |
| `FUNDING.yml` | Optional sponsorship links | v0.3 |
| Labels | `good first issue`, `help wanted`, `area/*`, `kind/*`, `cause/CBxxx` | v0.0 |
| Semantic Versioning | Version meaning | v0.0 |
| Conventional Commits | PR-title lint; changelog/release-notes generation | v0.0 |
| Contribution sign-off | None beyond Apache-2.0 §5 (ADR-0005) | v0.0 |
| Branch protection | Required checks, linear history, no force-push, signed tags | v0.0 |
| CI: test, lint, build matrix | Quality gate | v0.0 |
| GoReleaser, checksums, cosign, SBOM | Reproducible, verifiable releases | v0.0 |
| Homebrew tap, Scoop bucket, GHCR image | Distribution | v0.0 (GHCR), v0.2 (Homebrew, Scoop) |
| Dependabot (gomod, actions, docker) | Dependency updates | v0.0 |
| OpenSSF Scorecard, CodeQL, govulncheck | Supply-chain and code security | v0.0 |
| `go-licenses` check | Dependency licence compatibility | v0.0 |
| Unit, golden, scenario, deep-mode contract tests | See ARCHITECTURE §9 | v0.1 → v0.5 |
| Docs: usage, how it works, cause codes, `examples/` | User documentation | v0.1 → v1.0 |
| GitHub Discussions | Community Q&A | v0.2 |
| Launch plan | See below | v0.3 |

## Launch plan

After v0.3 (first release with the CI workflow):
1. Blog post: "Why did my Docker build cache miss?" with real scenarios from the catalog.
2. Show HN; r/docker and r/devops; dev.to cross-post.
3. A short, non-promotional comment on moby/moby#9294 linking the tool as one
   possible answer, offering to help upstream.
4. Example PRs to a few open-source projects fixing real cache misses found by cacheblame.

After v0.5: technical write-up on BuildKit's cache-key debug data.

## Risks and contingencies

| Risk | Likelihood | Impact | Response |
|---|---|---|---|
| Docker/BuildKit ships native "why" explanations | Medium | High | Core is a library by design; offer to contribute the analysis upstream (e.g. as a `buildx history` subcommand), keep cacheblame as the CI/agent layer (PR prediction, blame, policy, MCP) on top of the native data. |
| Debug endpoints change or are removed | High | Medium | Adapter layer, version detection, recorded fixtures, canary CI, fallback to simple mode (ARCHITECTURE §7); push for a stable upstream API. |
| Simple mode disagrees with BuildKit's real hashing | Medium | High | Scenario catalog as ground truth; `confidence` levels; CB900 instead of guessing. |
| Leaking sensitive values in PR comments | Low | High | Digest-only storage, redaction on by default, fork-safe Action design. |
| Single-maintainer bus factor | High | Medium | Good docs, `good first issue` pipeline, recruit a second maintainer before v1.0. |
| GitHub Actions cache/artifact limits | Medium | Low | Compact Merkle fingerprints; registry store as alternative. |
