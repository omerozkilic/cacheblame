# 0013. Report schema v1

- Status: Accepted
- Date: 2026-12-08

## Context

Decision IDs (Dn) refer to the [v0.1 design](../plans/v0.1-design.md#7-decisions).

ADR-0007 makes the JSON report a public API with a published JSON Schema and
additive-only changes within a `schemaVersion`. v0.1 ships the first producer
(`lint`) and must fix the shape before anyone depends on it. ARCHITECTURE §6
sketches a report for `explain` with `causes[]`; lint results are not causes of
an observed miss.

## Decision

- **Two arrays.** Lint results live in `findings[]`, separate from `causes[]`
  (D1). `explain` reports will carry both: `causes` for the observed miss,
  `findings` for first-run lint results. Both arrays are always present when
  their command produces them, emitted as `[]` rather than `null`.
- **Envelope.** `kind: "cacheblame.report"`, `schemaVersion: 1`, `tool`,
  `command` (`lint` now; `build`, `explain`, `predict` later), `status` (`clean`
  and `findings` for lint; `miss` and `build-failed` reserved), `inputs`,
  `summary`, `findings`, `notices`. No timestamps in lint reports.
- **Severity.** Every finding has `severity` (`error`, `warning`, `note`) with a
  per-code default and per-instance tiers (D2). It maps 1:1 to SARIF `level` and
  to `--fail-on severity:…`.
- **Fix representation** (D3): `kind`, `safe`, `description` and generic
  whole-line `edits[]` (`file`, `startLine`, `endLine`, `replacement`, `create`).
  `dockerignore-append` additionally keeps the semantic `file` and `lines` fields
  from ARCHITECTURE §6. `safe: true` means an agent may apply the edits without
  review; `manual` fixes have no edits.
- **Openness** (D5): no `additionalProperties: false`. `fix.kind`, `status` and
  `notice.kind` are open strings with documented known values; consumers treat
  unknown fix kinds as `manual`. `severity` and `confidence` are closed enums.
  `code` is validated by pattern (`^CB[0-9]{3}$`), not by enum.
- **Privacy.** `evidence` never contains build-arg or env values, including
  Dockerfile defaults; references are shown as written (D8). Paths are relative
  and slash-separated; absolute paths are never emitted.
- **Publication** (D4): JSON Schema draft 2020-12, embedded in `pkg/report`
  (`report.Schema()`), with `$id`
  `https://omerozkilic.github.io/cacheblame/schema/report-v1.json`, published by
  a GitHub Pages workflow.
- **Validation in tests** (D16): `github.com/santhosh-tekuri/jsonschema/v6`
  v6.0.3 (Apache-2.0; only transitive dependency `golang.org/x/text`,
  BSD-3-Clause), imported from test code only. Every JSON golden is validated
  against the schema and also decoded into the Go types with
  `DisallowUnknownFields`.
- **SARIF** is hand-written in `pkg/render` (about 120 lines of structs).
  `github.com/owenrumney/go-sarif/v3` is Unlicense, which is not on the ADR-0004
  allow-list, and pulls in another schema library. The OASIS SARIF schema is not
  vendored (its IPR terms are not allow-listed); a CI job fetches it at a pinned
  commit with a checksum and validates the SARIF goldens (D17). Results carry a
  line-shift-tolerant `partialFingerprints` entry `cacheblameFingerprint/v1`
  (D18) and never `security-severity`.

## Alternatives considered

- **Reuse `causes[]` for lint:** one array, but conflates "why did it miss" with
  "could miss".
- **One `findings[]` with a role field:** single list, but diverges from
  ARCHITECTURE and buries the primary answer of `explain`.
- **Severity only in the code registry:** smaller reports, but no per-instance
  tiers and consumers need the registry.
- **Kind-specific fix payloads only:** semantic, but every new kind is unusable
  until consumers add code for it.
- **Closed schema:** catches more mistakes, but every additive change breaks
  validators built against an older schema.
- **`$id` on raw.githubusercontent.com:** no setup, but ties the URL to the file
  layout and branch. **No `$id` until v1.0:** contradicts ADR-0007's stable URL.
- **No schema validator:** zero dependencies, but the published schema itself
  would never be tested.

## Consequences

- One schema describes every command; new commands and fields are additive.
- Agents can apply most fixes mechanically; line edits can go stale if the file
  changed since the report, so agents apply one fix, then re-run.
- GitHub Pages must be enabled for the repository before the schema URL resolves.
- `go.mod` gains a test-only requirement.

## Update (2026-12-09)

v0.2 adds the `build` and `explain` reports within `schemaVersion: 1`, as
additive fields. All of them are optional in the schema. Decision IDs refer to
the [v0.2 design](../plans/v0.2-design.md#6-report-contract-additions), which
lists the exact shapes.

- **Causes** (D16): `causes[]` items reuse the `finding` definition and add a
  required `step`. Severity, fix, policy and documentation therefore work
  unchanged. `policy.ExitCode` evaluates findings and causes alike. `build` and
  `explain` emit no SARIF in v0.2.
- **Baseline** (D17): `baseline` is an object with a required `kind`, one of
  `none` or `previous-local-build`, with `cache-source` and `base-branch`
  reserved. It is never a bare string.
- **New top-level fields:** `mode`, `build`, `trace`, `firstMiss`,
  `failedStep`, `consequences` and `estimatedLoss`. `failedStep` names the
  step whose command failed when the status is `build-failed`. It can come
  after `firstMiss`, because a step can miss, run and succeed before a later
  step fails.
- **Extended fields:**
  - `inputs` gains `target`, `platform` and `buildArgs` (names only).
  - `summary` gains `causes` and `causesBySeverity`; `bySeverity` keeps
    counting findings only.
  - `status` gains `hit`.
  - New notice kinds are added.
- **Durations** are ISO 8601 whole seconds with an integer `…Ms` twin.
- **Schema structure:** no `additionalProperties: false` is introduced. The new
  `allOf` branches constrain only codes never emitted before. Every v0.1 report
  still validates.
