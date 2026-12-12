# cacheblame — Architecture

Status: **draft for v0.x**. Decisions referenced as `ADR-NNNN` live in [`docs/adr/`](adr/).

## 1. Overview

cacheblame answers one question: *for the first build step that was not served from
cache, which input changed?* It does so in two tiers (ADR-0006):

| Tier | Works with | How it knows | Confidence |
|---|---|---|---|
| **Simple mode** | Any BuildKit builder, including Docker's default builder, any CI | Records its own fingerprint of every build input and diffs it against the previous build | `likely` |
| **Deep mode** | A builder started with `buildkitd --save-cache-debug` | Reads BuildKit's own cache-key inputs from its debug database and diffs the key trees | `confirmed` |

A third, history-free capability, **lint**, analyses the Dockerfile statically.

```
                     ┌───────────────────────── inputs ─────────────────────────┐
                     │ Dockerfile · .dockerignore · build context · build args │
                     │ base image refs · platform · cache import config · git   │
                     └───────────────┬──────────────────────────────────────────┘
                                     │
           ┌─────────────────────────┼──────────────────────────┐
           ▼                         ▼                          ▼
   ┌──────────────┐        ┌──────────────────┐        ┌──────────────────┐
   │   dockerfile  │       │   fingerprint     │       │      trace        │
   │ parse + model │──────▶│ hash inputs per   │       │ build events →    │
   │ (BuildKit     │       │ step, honour      │       │ per-step cached?  │
   │  parser)      │       │ .dockerignore     │       │ duration, errors  │
   └──────┬───────┘        └────────┬─────────┘        └────────┬─────────┘
          │ lint rules              │ Fingerprint (JSON)         │ BuildTrace
          ▼                         ▼                            ▼
   ┌──────────────┐        ┌──────────────────────────────────────────────┐
   │     lint      │       │                 analyze                       │
   │ static        │       │ first miss → diff(prev, curr) → causes        │
   │ findings      │       │ + import-failure detection + blame (git)      │
   └──────┬───────┘        │ + deep mode: cache-key tree diff (debugdb)    │
          │                └───────────────────────┬──────────────────────┘
          │                                        │ Report (schema v1)
          └──────────────────────┬─────────────────┘
                                 ▼
                     ┌────────────────────────┐        ┌──────────────────┐
                     │        render           │       │      store        │
                     │ text · json · sarif ·   │       │ local dir · GHA   │
                     │ markdown · gha summary  │       │ artifact/cache ·  │
                     └───────────┬────────────┘        │ OCI registry      │
                                 │                     └──────────────────┘
         ┌───────────────────────┼────────────────────────┬──────────────┐
         ▼                       ▼                        ▼              ▼
     CLI (cobra)          GitHub Action            GitLab CI       MCP server
                          (PR comment, summary)    template        (agents)
```

## 2. Components

All analysis code lives in importable Go packages under `pkg/`; frontends live
under `cmd/` and `integrations/`. The core never imports a frontend (ADR-0010).

| Package | Responsibility |
|---|---|
| `pkg/dockerfile` | Parse Dockerfiles with BuildKit's parser (`github.com/moby/buildkit/frontend/dockerfile/parser` and `instructions`); resolve stages, ARG scoping, `COPY --from`. A `# syntax=` directive selects a frontend image whose version may differ from the vendored parser; cacheblame records the directive and warns when it cannot guarantee identical parsing. |
| `pkg/buildcontext` | Locate and load the ignore file exactly as BuildKit does, walk the build context honouring it (`github.com/moby/patternmatcher`); hash files in parallel; cache hashes by (size, mtime, ctime, inode, device, mode) to avoid rehashing unchanged files (ADR-0016). |
| `pkg/fingerprint` | Build and (de)serialise the versioned fingerprint (§4). |
| `pkg/trace` | Turn build events into a `BuildTrace`: ordered steps with `cached`, duration, digest, errors, cache-import status. Two sources (§3). |
| `pkg/analyze` | Find the first miss; diff fingerprints; classify causes (§5); detect cache-import failures; propagate consequences; estimate loss. |
| `pkg/history` | Keep the last *N* fingerprints/traces per build target; detect nondeterministic inputs (changed in most of the last *N* builds); trends. |
| `pkg/blame` | Map changed paths to commits and pull requests (`git log`, forge APIs). |
| `pkg/debugdb` | Deep mode: client for BuildKit's debug endpoints, version adapters, cache-key tree diff (§7). |
| `pkg/lint` | Static rules over the parsed Dockerfile and `.dockerignore`; results are report `findings`. |
| `pkg/codes` | Registry of cause codes: title, family, default severity, SARIF metadata, documentation URL. |
| `pkg/policy` | `--fail-on` grammar and exit-code computation, shared by every command and the GitHub Action. |
| `pkg/report` | The public report model and JSON schema (§6). |
| `pkg/render` | Text (colour, TTY-aware), JSON, SARIF 2.1.0, Markdown, GitHub job summary. |
| `pkg/store` | Fingerprint storage backends: local directory, GitHub Actions artifact/cache, OCI registry artifact. |
| `pkg/redact` | Masking of values, credentials and paths (§8, ADR-0019). |
| `pkg/buildx` | buildx flag table and argument parsing for the `build` wrapper (no process execution; that lives in `internal/`). |
| `cmd/cacheblame` | CLI built with cobra (ADR-0008). |
| `integrations/github-action` | Composite action: run, upload summary, PR comment, store fingerprint. |
| `integrations/gitlab` | CI template. |
| `cmd/cacheblame mcp` | MCP server exposing lint / explain / predict / whatif as tools. |

### CLI surface (provisional until v1.0)

| Command | Purpose |
|---|---|
| `cacheblame lint [path]` | Static analysis; no build, no history. |
| `cacheblame build [docker buildx build args…]` | Wrap a build: fingerprint → build with `--progress=rawjson` (output re-rendered for humans) → explain. |
| `cacheblame explain [--ref <build-ref>]` | Explain a build that already ran. Build args, target and platform come from the BuildKit build-history record; the context fingerprint is computed from the checked-out working tree. No change to the build command; this is the recommended CI integration (a step after `docker/build-push-action`). |
| `cacheblame predict --base <fingerprint>` | Fingerprint the working tree without building and predict misses against a stored baseline. Used on PRs. |
| `cacheblame whatif --ignore <pattern>…` | Replay stored history with a hypothetical `.dockerignore` change. |
| `cacheblame history` / `cacheblame report` | Hit rate and cost trends over stored history. |
| `cacheblame mcp` | Start the MCP server on stdio. |

Global flags: `--format text|json|sarif|markdown|github`, `--redact auto|on|off`,
`--store <url>`, `--fail-on <policy>`.

## 3. Finding the first miss

Two event sources produce the same `BuildTrace` model:

| Source | When | Strengths | Weaknesses |
|---|---|---|---|
| `--progress=rawjson` stream | `cacheblame build` | Live; includes cache-import vertices, errors and client-side warnings (buildx ≥ v0.13.0) | Requires wrapping the build command; no source locations |
| BuildKit build history (`buildx history`) | `cacheblame explain`, and mapping for `build` | Zero changes to the build command; `history logs` replays the stream; provenance maps vertices to source lines (buildx ≥ v0.21.0) | Kept only within the newest 50 records or 48 h per builder; context path known only on the building machine |

Mapping a BuildKit vertex to a Dockerfile instruction must not rely on parsing the
vertex name (`[stage 4/12] COPY …`) alone. The `rawjson` stream carries vertex
names, digests and cached status but **no source locations**, and vertex names
contain expanded build-arg values. The v0.2 research
([ADR-0015](adr/0015-build-trace-sources-and-vertex-mapping.md)) settled the
approach:

- **Mapping.** Source locations come from the provenance stored with the build
  history record (`digestMapping`). It maps every step with the built-in
  frontend. When it is unavailable (a `# syntax=` gateway frontend, a failed
  build), cacheblame matches vertex names against its own Dockerfile model,
  with confidence `possible`. A local `dockerfile2llb` conversion is not used.
- **First miss.** The stream is not in dependency order. The first miss is a
  graph root: a non-cached step whose inputs are all cached or are sources.
  Every root is reported.

### The baseline

A miss is only meaningful relative to the cache the builder actually had. The
**baseline** is the fingerprint of the build that most recently *wrote* the cache
the current build *imports*, keyed by (cache source + scope/ref, target, platform).

1. If the current build imports a cache source (`--cache-from`), the baseline is
   the fingerprint stored alongside that source's last export.
2. Otherwise (local builder with persistent state), the baseline is the previous
   build of the same (context path, Dockerfile, target, platform) on that machine.
3. For `predict` on pull requests, the baseline is the last successful build of the
   base branch, because that is what the PR's first CI build will import.

The report always identifies its baseline (`baseline.commit`, `baseline.cacheSource`).
If the baseline cannot be tied to the imported cache, causes are downgraded to
`possible` and the report says why.

### First run (no baseline)

The first time cacheblame sees a build there is nothing to diff against. It must
still be useful, never just "nothing to say":

1. **Lint findings** for the Dockerfile and `.dockerignore` are included in the
   report (`confidence: possible`), so cache-hostile patterns show up immediately.
2. **Cache-import diagnostics (CB400–CB403)** do not need a baseline: a configured
   cache source that failed to import, or an ephemeral runner with no cache source,
   is reported on the very first run.
3. **In CI**, `predict` and `explain` fetch the base branch's latest baseline from
   the store, so a repository's first PR after installation already gets a
   comparison as soon as one main-branch build has run.
4. The current fingerprint is saved as the new baseline, and the report states
   `baseline: none` with a one-line note that the next build will be compared.

### "Input changed" vs "cache never imported"

These are different failures with different fixes and must never be conflated:

- **CB4xx (cache import)**: a `--cache-from` source was configured but its import
  vertex failed, returned nothing, or the builder/driver differs from the one that
  produced the cache; or no cache source was configured on an ephemeral runner.
  Signal: the miss starts at the first step after `FROM` with no input change, and
  the import vertex reports an error/empty manifest.
- **CB0xx–CB3xx (input changed)**: the cache was available, and a specific input
  differs from the baseline.

## 4. Fingerprint format

A fingerprint is a JSON document, one per (target, platform) build, versioned
independently of the report schema.

```jsonc
{
  "kind": "cacheblame.fingerprint",
  "schemaVersion": 1,
  "tool": { "name": "cacheblame", "version": "0.2.0" },
  "createdAt": "2026-12-06T10:00:00Z",
  "source": { "vcs": "git", "commit": "a1b2c3d…", "ref": "refs/heads/main", "dirty": false },
  "build": {
    "dockerfile": "Dockerfile",
    "dockerfileDigest": "sha256:…",
    "target": "runtime",
    "platform": "linux/amd64",
    "builder": { "driver": "docker-container", "buildkitVersion": "v0.26.x" },
    "cacheImports": [ { "type": "gha", "scope": "main" } ],
    "args": { "GO_VERSION": { "digest": "sha256:…", "redacted": true } }
  },
  "stages": [
    {
      "name": "build",
      "base": { "ref": "golang:1.24", "digest": "sha256:…" },
      "steps": [
        {
          "index": 7,
          "instruction": "COPY . /app",
          "normalized": "COPY . /app",
          "inputs": {
            "contextRoot": "sha256:…",           // Merkle root of the files this step reads
            "files": { "src/main.go": { "sha256": "…", "mode": "0644", "uid": 0, "gid": 0, "size": 1234 } },
            "env": { "CGO_ENABLED": { "digest": "sha256:…" } }
          }
        }
      ]
    }
  ],
  "result": { "trace": "optional embedded BuildTrace summary" }
}
```

Design notes:

The sketch above shows the concepts. The v1 format
([ADR-0016](adr/0016-build-context-fingerprinting.md),
[ADR-0018](adr/0018-fingerprint-format-and-local-store.md),
[v0.2 design §4](plans/v0.2-design.md#4-fingerprint-format-v1-and-the-local-store))
differs in the following ways:

- **Context table.** One table per fingerprint, built after `.dockerignore`,
  holds every context path, grouped by directory, with a Merkle root. Each
  `COPY`/`ADD` step stores a selector and a selection digest instead of a file
  list.
- **Metadata.** Modification times and uid/gid are **not** recorded: BuildKit's
  checksum ignores them, and the client zeroes ownership. The 12-bit mode is
  recorded. `--chown`/`--chmod` are **not** applied before hashing, because
  BuildKit hashes source metadata regardless. Directory-mode and xattr changes
  only miss on a fresh sync and are reported with confidence `possible`. Parity
  with BuildKit is validated by the scenario catalog, not assumed.
- **Digests.** Values and file digests are stored as keyed HMAC-SHA256 digests,
  never in plain text (§8). Per-file hashes are truncated to 64 bits.
- **Size.** The document is gzip-compressed JSON, about 1 MB for a 50k-file
  context, small enough to store as a CI artifact.

## 5. Cause codes

Stable identifiers that agents and humans can key on. Every code has a
documentation page with explanation, evidence format and fix. Codes are
**provisional until v1.0**, then append-only.

| Range | Family | Initial codes |
|---|---|---|
| CB0xx | Build context | CB001 file content changed · CB002 file metadata changed (mode/owner) · CB003 file added/removed · CB010 likely-ignorable path in context (VCS dirs, coverage, dependency dirs, editor/agent dirs such as `.claude/`, `.cursor/`) · CB011 nondeterministic file (changes in most builds) |
| CB1xx | Dockerfile | CB100 instruction text changed · CB101 upstream stage changed (multi-stage propagation) |
| CB2xx | Arguments & env | CB200 build-arg value changed · CB201 env value changed |
| CB3xx | Base & platform | CB300 base image digest changed under the same tag · CB301 target platform changed |
| CB4xx | Cache import & builder | CB400 no cache source on an ephemeral runner · CB401 cache import failed or expired · CB402 cache scope collision · CB403 builder/driver/BuildKit version changed |
| CB5xx | Lint (static) | CB500 whole-context `COPY` before dependency install · CB501 missing `.dockerignore` · CB502 unpinned base image · CB503 volatile `ARG` used early. Lint also reports CB010 in its static form. |
| CB9xx | Unknown | CB900 cause not determined — enable deep mode for more detail |

## 6. Report contract (agent-facing)

The JSON report is a public API (ADR-0007). It is described by a JSON Schema
published at a stable URL
(`https://omerozkilic.github.io/cacheblame/schema/report-v1.json`) and
versioned with `schemaVersion`. The full v1 shape, including the `lint` report,
is defined in [ADR-0013](adr/0013-report-schema-v1.md) and the
[v0.1 design](plans/v0.1-design.md#2-report-model-and-schemaversion-1).

```json
{
  "kind": "cacheblame.report",
  "schemaVersion": 1,
  "tool": { "name": "cacheblame", "version": "v0.2.0" },
  "command": "build",
  "status": "miss",
  "mode": "simple",
  "baseline": { "kind": "previous-local-build", "tiedBy": "same-builder" },
  "firstMiss": { "stage": "build", "step": 7, "of": 12, "stageStep": 7, "instruction": "COPY . /app",
                 "location": { "file": "Dockerfile", "line": 14, "endLine": 14 } },
  "causes": [{
    "code": "CB010",
    "title": "Likely-ignorable path in the build context",
    "severity": "note",
    "confidence": "likely",
    "step": 7,
    "summary": "COPY . /app on line 14 missed because coverage changed; coverage is not excluded by .dockerignore",
    "location": { "file": "Dockerfile", "line": 14, "endLine": 14 },
    "evidence": { "path": "coverage", "class": "cache", "changedPaths": ["coverage/report.html"], "changedTotal": 1 },
    "fix": { "kind": "dockerignore-append", "safe": true, "description": "Add \"coverage\" to .dockerignore",
             "file": ".dockerignore", "lines": ["coverage"] },
    "docs": "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB010.md"
  }],
  "consequences": { "rerunSteps": [8, 9, 10, 11, 12] },
  "estimatedLoss": { "duration": "PT6M40S", "durationMs": 400000, "method": "rerun-step-durations" },
  "findings": []
}
```

Later releases add `introducedBy` (blame, v0.3) and `estimatedLoss.cost` (v0.3, ADR-0020).

Contract rules:

- **Step numbering**: `step` is the 1-based index of the instruction among all
  instructions of the stages that contribute to the built target, in Dockerfile
  order; `of` is their total. `stage` and `stageStep` (index within the stage)
  are also given. BuildKit's `#N` vertex numbers are never exposed as steps.

- **Findings vs causes**: `causes[]` explains an observed miss; static lint
  results live in a separate `findings[]` array, each with a `severity`
  (`error`, `warning`, `note`). `lint` reports carry only `findings`; `explain`
  reports carry both (first-run lint results go to `findings`).
- **Exit codes**: `0` no miss, or misses within policy · `1` cacheblame error ·
  `2` miss violating `--fail-on` policy · `3` miss with unknown cause (CB900) when
  `--fail-on unknown` is set · `4` the wrapped build itself failed (a report is
  still written, `status: "build-failed"`). Precedence when several apply:
  1 > 4 > 2 > 3.
- **Compatibility**: within a `schemaVersion`, fields are only added, never removed
  or retyped. Removal requires a new `schemaVersion` and one minor release of overlap.
- **Fix kinds** are an enumerated set (`dockerignore-append`, `pin-base-image`,
  `reorder-copy`, `move-arg-later`, `configure-cache-import`, …) so agents can apply
  them mechanically. Fixes also carry `safe` and, unless the kind is `manual`,
  whole-line `edits`; fixes without a mechanical edit are marked `manual`.
- **Confidence**: `confirmed` (deep mode proof), `likely` (fingerprint diff),
  `possible` (heuristic or lint).

## 7. Deep mode and the debug API risk

BuildKit's `--save-cache-debug` (added mid-2025) writes every cache key and the raw
inputs that produced it to `cache-debug.db`. With `--debugaddr` set, records are
served as JSON from `/debug/cache/lookup?digest=…` and `/debug/cache/all`
(`/debug/cache/store` and `POST /debug/cache/load` also exist). Record types:
`json`, `string`, `string-list`, `digest-list`, `file-list`, `file`. Source:
`cmd/buildkitd/debug.go`, `util/cachedigest/`.

**This is a debug interface, not a supported API.** It can change or disappear in
any BuildKit release. Mitigations:

1. **Isolation.** All access goes through `pkg/debugdb`, behind an interface. No
   other package sees the wire format.
2. **Version adapters.** The BuildKit version is detected first; each supported
   range has an adapter. Unknown versions are refused for deep mode with a clear
   message, never parsed optimistically — unless `--deep-experimental` is passed,
   which the canary job uses against BuildKit `master`.
3. **Graceful degradation.** If deep mode is unavailable or fails, cacheblame
   falls back to simple mode and says so in the report (`mode: "simple"`,
   `deepModeUnavailable: "<reason>"`).
4. **Recorded fixtures.** Golden responses captured from every supported BuildKit
   release are checked in and replayed in unit tests.
5. **Canary CI.** A scheduled workflow runs the deep-mode integration suite against
   BuildKit `master` and the latest release, opening an issue on breakage before
   users hit it.
6. **Upstream engagement.** Once the format is understood, propose a documented,
   stable way to query cache-key provenance (e.g. via the control API or build
   history) to BuildKit maintainers. If accepted, the adapter switches to it.
7. **Getting at the endpoint.** With the `docker-container` driver, the debug
   address is inside the builder container; cacheblame reaches it via
   `docker exec` rather than asking users to publish the port. For `remote` and
   `kubernetes` drivers the user supplies the endpoint (`--debug-url`, e.g. through
   `kubectl port-forward`).
8. **Deep mode is optional.** It requires a builder configured with
   `--save-cache-debug`; everything else works without any builder change.
9. **Ephemeral runners.** `cache-debug.db` lives in the builder's local state and
   is not carried by imported remote cache, so a fresh CI runner has no previous
   keys to diff. cacheblame therefore persists the relevant debug records next to
   the baseline fingerprint (exported via `/debug/cache/store` or
   `/debug/cache/all`, filtered to the build's keys) and, on the next run, either
   loads them into the new builder (`POST /debug/cache/load`) or diffs them
   offline. The exported records are treated like fingerprints: size-capped,
   values redacted, never posted to PRs. The exact mechanism is decided by the
   v0.5 experiment.

## 8. Security and privacy model

| Concern | Measure |
|---|---|
| Build secrets (`--secret`, `RUN --mount=type=secret`) | Not part of cache keys; cacheblame never reads secret mounts. |
| Build-arg and env values | Stored only as digests; never printed. Reports name the argument and say "value changed". BuildKit build history records arg values in plain text; `explain` digests them immediately in memory. |
| Low-entropy values and digest guessing | Keyed hashing (HMAC-SHA256) for every persisted digest (ADR-0019): locally with a random per-store key, in CI with a key provided via environment variable. When no key is available (e.g. fork PRs, which receive no secrets), privacy wins: arg digests are not written to artifacts readable by the PR, and `predict` reports arg changes as "not evaluated" rather than storing guessable digests. |
| Values that look like credentials | Detected by pattern (tokens, keys, URLs with userinfo) and always redacted, even locally. |
| File paths in public PR comments | `--redact auto` masks paths outside the repository and home-directory prefixes; on public repositories PR comments show repository-relative paths only. |
| Debug port | Must be bound to `127.0.0.1`/a Unix socket. The same listener exposes `pprof`, traces and a GC trigger; cacheblame warns loudly if it detects a non-loopback `--debugaddr`. |
| Untrusted PR code (forks) | Prediction runs on `pull_request` with a read-only token and never builds the PR. The PR comment is posted by a separate `workflow_run` workflow that only reads the report artifact (treated as untrusted data) and never checks out or executes PR code with a write token. |
| Telemetry | None. |
| Supply chain | Signed releases (cosign keyless), SBOM, pinned Action dependencies by SHA, OpenSSF Scorecard. |

## 9. Testing strategy

| Layer | What |
|---|---|
| Unit | Pure functions in `pkg/*`; table-driven; written test-first. |
| Golden files | Renderers and reports compared against checked-in expected output (`-update` flag to regenerate). |
| Scenario catalog | `testdata/scenarios/<CBxxx>-<name>/`: a minimal project, a mutation script, and the expected report. Each scenario builds twice against a real BuildKit (testcontainers / `docker buildx`), and asserts the cause. Doubles as documentation and as the accuracy benchmark. Static lint scenarios live in `testdata/scenarios/lint/` and need no build. |
| Deep-mode contract | Recorded debug-endpoint fixtures per BuildKit version + canary job against BuildKit `master`. |
| Fuzz | Dockerfile and `.dockerignore` parsing paths, fingerprint decoding. |

## 10. Compatibility targets (initial)

- Go: latest two stable releases.
- OS/arch for the CLI: linux, macOS, windows × amd64, arm64.
- BuildKit: simple mode on releases supported by current Docker Engine; deep mode
  on releases that include `--save-cache-debug` (exact minimum confirmed in the
  v0.5 spike).
- Docker drivers: all drivers for simple mode; deep mode on `docker-container`
  (automatic access) and `remote`/`kubernetes` (user-supplied `--debug-url`).
