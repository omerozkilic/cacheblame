# Build scenarios

Each directory here is a small project that `cacheblame build` or
`cacheblame explain` analyses against real BuildKit: it is built, changed and
built again, and the report of one step is checked against the causes it must
hold and a golden file. `internal/scenario` runs one subtest per directory.
Adding a scenario is adding a directory; the runner needs no change.

## Layout

```text
<CODE>-<kebab-description>/
  scenario.json   description, steps and expected causes
  project/        the build context: Dockerfile and files (_dot_git → .git)
  expected.json   the normalized JSON report of the expect step (golden)
```

`scenario.json`:

```json
{
  "description": "Editing a copied file is a content change.",
  "steps": [
    {"cacheblame": ["build", "--format", "json", "--redact", "on", "--", "--build-arg", "CB_SENTINEL=@SENTINEL@", "-o", "type=cacheonly", "."], "exitCode": 0},
    {"mutate": [{"op": "write", "path": "app/a.txt", "content": "v2\n"}]},
    {"cacheblame": ["build", "--format", "json", "--redact", "on", "--", "--build-arg", "CB_SENTINEL=@SENTINEL@", "-o", "type=cacheonly", "."], "exitCode": 0, "expect": true}
  ],
  "expectCauses": [{"code": "CB001", "step": 5, "confidence": "likely"}]
}
```

Unknown fields are rejected. Each step has exactly one of:

| Step | What it does |
|---|---|
| `cacheblame` | Runs cacheblame in process with these arguments and production effects. `exitCode` is the expected exit code (default 0). |
| `docker` | Runs `docker` with these arguments: a plain `buildx build` without cacheblame, or `buildx prune`. `exitCode` as above. |
| `mutate` | Changes the project, in order. Ops: `write` and `append` (`path`, `content`), `remove` (`path`), `rename` (`path`, `to`), `chmod` (`path`, octal `mode`), `mkdir` (`path`), `symlink` (`path`, target `to`). Paths are slash-separated and relative to the project. |

Exactly one `cacheblame` step has `"expect": true` and writes a JSON report
(`--format json`). Its causes must be exactly `expectCauses`, in any order:
`code`, `step` and `confidence` must match, and `reason` (optional) must
equal the cause's `evidence.reason` (CB900). An empty list expects no cause.

## Placeholders and isolation

In project files, step arguments and mutation contents:

- `@NONCE@` becomes `<random>-<directory name>`, new for every run;
- `@SENTINEL@` becomes a random `cbsentinel-<hex>`.

Every stage built from an image starts with `RUN echo @NONCE@`, so its cache
records belong to this run of this scenario only, never to another scenario or
an earlier run. One stage declares `ARG CB_SENTINEL` and uses it in a `RUN`,
and every build step (`cacheblame build` and `docker buildx build`) passes
`--build-arg CB_SENTINEL=@SENTINEL@`. The sentinel must appear on no stdout or
stderr of a cacheblame step (pass `--redact on`) and in no file under the
state, cache and store directories, gunzipped where compressed.
`TestBuildScenarioFilesValid` checks these rules without Docker.

## What the runner does

For each directory it copies `project/` to `<temp>/<directory name>`,
replaces the placeholders, changes into it, points `XDG_STATE_HOME`,
`XDG_CACHE_HOME` and `CACHEBLAME_STORE` at empty temporary directories, sets
`CI=true` and runs the steps in order against the builder that
`BUILDX_BUILDER` names (else the current one). For the expect step it checks
the causes, validates the report against the report schema and compares the
normalized report with `expected.json`.

Project files are copied with mode `0600` and directories with `0750`,
whatever their mode in the repository; a scenario that needs another mode
sets it with a `chmod` mutation before the first build.

## Normalization

Values that differ between runs, machines and builders are replaced before
the comparison:

| Value | Becomes |
|---|---|
| RFC 3339 timestamps | `"<time>"` |
| `duration`, `wallClock` | `"<duration>"` |
| every number whose key ends in `Ms` | `0` |
| `build.ref`, `baseline.buildRef` | `"<ref>"` |
| `build.fingerprint`, `baseline.id` | `"<id>"` |
| `name`, `node`, `driver`, `buildkitVersion` of a `builder` | `"<builder>"`, `"<node>"`, `"<driver>"`, `"<version>"` |
| `name` of a `cacheSource` of type `builder` | `"<builder>"` |
| `source` objects | `{"vcs": "<vcs>"}` |
| the nonce, inside any string | `@NONCE@` |
| `sha256:` and 64 hex digits, inside any string | `sha256:<digest>` |

Steps, causes, evidence, consequences and `estimatedLoss.steps` stay exact.
The builder is normalized so that the same goldens hold for the pinned
`docker-container` builder of CI and for the `docker` driver.

## Running locally

The scenarios need Docker with buildx v0.39.0 or later and skip unless
`CACHEBLAME_BUILD_SCENARIOS=1` is set. CI pins BuildKit v0.35.1 in a builder
of its own; to run them the same way:

```sh
docker buildx create --name cacheblame-scenarios --driver docker-container \
  --driver-opt image=moby/buildkit:v0.35.1
CACHEBLAME_BUILD_SCENARIOS=1 BUILDX_BUILDER=cacheblame-scenarios \
  go test ./internal/scenario/ -run TestBuildScenarios -count=1 -v
```

## Adding a scenario

1. Create `<CODE>-<kebab-description>/` with `scenario.json` and `project/`.
   The directory name starts with the code the scenario is about; a negative
   scenario (no cause expected) says so in its name, e.g.
   `CB001-negative-touch`.
2. Check the files without Docker: `go test ./internal/scenario/ -run TestBuildScenarioFilesValid`.
3. Generate `expected.json`:

   ```sh
   CACHEBLAME_BUILD_SCENARIOS=1 BUILDX_BUILDER=cacheblame-scenarios \
     go test ./internal/scenario/ -run 'TestBuildScenarios/<directory>' -count=1 -update
   ```

4. Review `expected.json` before committing it: the causes, evidence,
   consequences and notices must be what the design says for this case.
