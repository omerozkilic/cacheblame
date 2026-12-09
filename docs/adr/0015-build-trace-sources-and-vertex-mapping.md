# 0015. Build trace sources and vertex mapping

- Status: Accepted
- Date: 2026-12-09

## Context

Decision IDs (Dn) refer to the [v0.2 design](../plans/v0.2-design.md#10-decisions).

Simple mode needs, for every Dockerfile step of a build:
- whether BuildKit served it from cache;
- when it ran;
- which instruction it belongs to.

Two sources exist: the `docker buildx build --progress=rawjson` stream, and
BuildKit's build history, read through `docker buildx history`. A research
spike on 2026-12-08 compared them with real builds. It used the `docker` driver
(BuildKit v0.34.2) and `docker-container` builders (v0.35.1 and v0.27.0).

**Where the data comes from**
- Both drivers produce the same rawjson schema, history record and provenance.
- `history logs <ref> --progress=rawjson` replays the build's stream after the
  fact.

**Finding the first miss**
- The stream is not in dependency order, so the first non-cached vertex in the
  stream is often not the first miss.
- A dependency-graph rule found the first miss in 18 of 18 captures.

**Mapping vertices to instructions**
- The rawjson stream has no source locations.
- History provenance is always SLSA mode=max. It carries `digestMapping`,
  per-step source line ranges and the Dockerfile, and it mapped 57 of 57 steps
  with the built-in frontend.
- With a `# syntax=` gateway frontend it mapped 0 of 10 steps.
- Failed builds have no provenance.
- Converting the Dockerfile locally with `dockerfile2llb` reproduces only
  context-independent digests. It also grows the binary from 7.2 to 18.3 MB.
- Vertex names follow `[stage i/n] INSTRUCTION` with BuildKit-specific
  counting rules. They contain **expanded build-arg values**.

**Retention, versions and cost**
- History keeps records that are within the newest 50 or younger than 48 h. The
  limit is shared per builder.
- rawjson and `buildx.build.ref` exist since buildx v0.13.0; `history --format
  json` since v0.21.0.
- Overhead is within noise.

## Decision

1. **`build`** runs the user's command with `--progress=rawjson`,
   `--metadata-file` and `BUILDX_METADATA_PROVENANCE=disabled` (D1).
   - It parses the stream live, skipping lines that are not JSON and keeping
     warning lines.
   - It then reads the history record by `buildx.build.ref` for provenance.
   - For a failed build, the ref comes from buildx's local state.
2. **`explain`** reads the history record, its provenance attachment and the
   logs replay (D2).
   - Build args, target, platform, Dockerfile and cache imports come from the
     record.
   - The context comes from the working tree.
3. **Mapping** (D3) tries two methods in order, and records the method per step:
   - provenance `digestMapping` with source locations;
   - otherwise, cacheblame's own Dockerfile model matched against vertex names.
     This replicates BuildKit's step counting, expands values in memory only,
     and lowers confidence to `possible`.

   Unmapped steps make the analysis incomplete; they are not guessed.
4. **First miss** (D4): the miss roots are step vertices that are not cached and
   not canceled, and whose inputs are all cached step vertices or source
   vertices. Internal, source and cache-import vertices are excluded. Every root
   is reported, and `firstMiss` is the one with the lowest step number. Step
   numbers come from the Dockerfile model, never from BuildKit's counter.
5. **Minimum versions** (D5):
   - `build` requires buildx v0.13.0.
   - `explain` requires buildx v0.21.0 and BuildKit v0.11.
   - Both SLSA v0.2 and v1 provenance shapes are parsed.
   - All drivers are supported.
6. **Persistence** (D6): only a normalized trace (step, stage, cached, times,
   error flag, mapping method) is persisted. Raw streams, logs, vertex names,
   error messages, values and cache source paths are not.

## Alternatives considered

- **rawjson only, mapped by vertex names:** the simplest option. It breaks on
  named contexts and BuildKit's counting rules, and it spreads values through
  the code.
- **History only, also for `build`:** misses client-side signals, such as the
  warning for a missing local cache. It gives nothing for evicted records.
- **Local `dockerfile2llb` conversion:** exact only for context-independent
  operations, sensitive to every build input, and +11 MB of binary and 54
  modules.
- **Driving builds through the BuildKit client:** would give exact digests, but
  turns cacheblame into a build tool. Rejected for v0.2.

## Consequences

- `explain` works without changing the build command, but only within history
  retention and on the machine that ran the build, where buildx keeps the
  context path.
- cacheblame depends on BuildKit's provenance format and on buildx's history
  JSON. Recorded fixtures per BuildKit version guard both.
- Builds with a gateway frontend, and failed builds, get `possible` mappings.
- Detecting a missing local cache source (v0.4, CB400–CB403) is possible only
  in `build` mode.
- `pkg/trace` consumes bytes only. Running buildx stays in `internal/`
  (ADR-0010).
