# 0012. Dockerfile and ignore-file parsing dependencies

- Status: Accepted
- Date: 2026-12-08

## Context

Decision IDs (Dn) refer to the [v0.1 design](../plans/v0.1-design.md#7-decisions).

`lint` (v0.1) and every later command need a Dockerfile model and the exact
`.dockerignore` semantics BuildKit applies. Writing our own parser would drift
from BuildKit on escape directives, heredocs, line continuations and new
instruction flags (`COPY --exclude`, `COPY --parents`), and every drift becomes a
wrong explanation. ARCHITECTURE §2 already names BuildKit's parser and
`moby/patternmatcher`; this record fixes versions, scope and obligations.

Research on 2026-12-08 (scratch module, Go 1.27.4):

- `github.com/moby/buildkit` v0.35.1 is the latest release. Its `go.mod` declares
  `go 1.26.8`.
- `frontend/dockerfile/parser` gives 1-based line ranges (no column information),
  heredocs, the escape token, `# syntax=` detection and parser warnings.
  `frontend/dockerfile/instructions` gives typed commands without variable
  expansion; it accepts a nil linter. Errors from `instructions.Parse` hide the
  line in an unexported type; `instructions.ParseInstruction` per AST node keeps
  it.
- `parser` + `instructions` (+ `shell`) compile 10 modules / 46 non-standard
  packages, all Apache-2.0, MIT, BSD-2-Clause or BSD-3-Clause. The stripped
  static binary grows from 1.2 MB to 4.6 MB, mostly `google.golang.org/protobuf`.
- `github.com/moby/patternmatcher` v0.6.1 (Apache-2.0, ships a `NOTICE`) has no
  dependencies. `ignorefile.ReadAll` returns cleaned patterns without line numbers.
- BuildKit v0.35.1 looks for `<Dockerfile path>.dockerignore` first and falls back
  to `.dockerignore` at the context root.

## Decision

- Depend on `github.com/moby/buildkit` **v0.35.1**, packages
  `frontend/dockerfile/parser`, `frontend/dockerfile/instructions` and
  `frontend/dockerfile/shell` only, and on `github.com/moby/patternmatcher`
  **v0.6.1** (`patternmatcher`, `ignorefile`).
- Raise the `go` directive in `go.mod` from `1.26.0` to `1.26.8`. CI keeps testing
  Go `1.26.x` and `1.27.x`.
- Parse per AST node with `instructions.ParseInstruction` so every error carries a
  line. Pass no linter: cacheblame does not re-publish BuildKit's style checks,
  only cache-related codes. Parser warnings become report notices.
- **Wrap, do not expose** (D20): BuildKit and patternmatcher types never appear
  in exported signatures of `pkg/`. `pkg/dockerfile` and `pkg/buildcontext`
  map them into cacheblame's own model, so BuildKit upgrades cannot break library
  users and the model can later be fed from LLB or source maps.
- Reproduce BuildKit's ignore-file lookup order exactly in `pkg/buildcontext`, and
  keep our own line index next to `ignorefile.ReadAll` so findings can point at
  `.dockerignore` lines.
- When a `# syntax=` directive selects a frontend other than
  `docker/dockerfile:1[.x]`, report a notice that parsing may differ.
- Track the latest BuildKit minor release through Dependabot. Parser behaviour
  changes are caught by the corpus golden reports.
- Add a "Third-party notices" section to `NOTICE` carrying the attribution
  notices of compiled Apache-2.0 dependencies that ship a `NOTICE` file
  (`moby/patternmatcher`, `agext/levenshtein`), as Apache-2.0 §4(d) requires for
  the distributed binary. `.goreleaser.yaml` already packs `NOTICE`.

## Alternatives considered

- **Own parser:** no dependency growth, but guaranteed divergence from BuildKit on
  every edge case the tool exists to explain.
- **`parser` package only:** 36 instead of 46 packages, but we would re-implement
  flag parsing for `COPY`/`ADD`/`RUN`/`FROM`, again risking divergence.
- **Expose BuildKit types in `pkg/`:** less mapping code, but BuildKit's API
  becomes part of cacheblame's public API.
- **Our own `.dockerignore` matcher:** small, but the matching rules (negation,
  `**`, parent matches) are subtle and already implemented upstream.

## Consequences

- The binary grows to about 4.6 MB and `go mod graph` lists about 229 module nodes
  (requirements only; 10 modules are compiled). All licences are on the ADR-0004
  allow-list, so the `go-licenses` CI job keeps passing.
- Contributors need Go ≥ 1.26.8 (`GOTOOLCHAIN=auto` fetches it).
- Report locations are line ranges only; SARIF columns are computed from the
  source text.
- `NOTICE` must be reviewed whenever a compiled dependency with a `NOTICE` file is
  added.

## Update (2026-12-08)

The binary-size figures above came from a scratch module. Measured on the
repository with `CGO_ENABLED=0 go build -trimpath -ldflags='-s -w'
./cmd/cacheblame` (Go 1.27.4, linux/amd64):

| Revision | Size |
|---|---|
| `v0.0.1` | 3,338,400 bytes (3.2 MiB) |
| `f5f5cc1`, the last commit before `cmd/cacheblame` linked BuildKit | 4,772,000 bytes (4.6 MiB) |
| `cff080b`, `lint` with BuildKit and patternmatcher linked | 7,225,504 bytes (6.9 MiB) |

The binary grew by 3,887,104 bytes (+116 %) from `v0.0.1`. Linking BuildKit,
patternmatcher and the `lint` command added 2,453,504 bytes (+51 %). Of the other
1,433,600 bytes, 1,417,216 came without a new dependency from the CLI changes in
`b4a758c` (root `--version`, replaced help command), where the number of linked
functions roughly doubled. The decision is unchanged; the
"about 4.6 MB" in Context and Consequences should be read as about 7 MB.

The `b4a758c` growth came from `SetVersionTemplate`: with a custom template,
cobra executes `text/template`, whose `reflect.Value.MethodByName` call makes
the linker keep every exported method of every reachable type. Replacing it with
a plain `--version` flag brings `lint` to 5,722,272 bytes (5.5 MiB), and
`cmd/cacheblame` has a test that fails if template execution is linked again.
