# cacheblame

> Explain why your Docker build cache missed — in a sentence a human can read and a schema an agent can act on.

[![CI](https://github.com/omerozkilic/cacheblame/actions/workflows/ci.yml/badge.svg)](https://github.com/omerozkilic/cacheblame/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/omerozkilic/cacheblame/badge)](https://securityscorecards.dev/viewer/?uri=github.com/omerozkilic/cacheblame)
[![Release](https://img.shields.io/github/v/release/omerozkilic/cacheblame?include_prereleases&sort=semver)](https://github.com/omerozkilic/cacheblame/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/omerozkilic/cacheblame.svg)](https://pkg.go.dev/github.com/omerozkilic/cacheblame)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

![cacheblame build: a first build, then a second build that names the changed file, the coverage directory and the stage that re-ran](docs/assets/demo.gif)

**Status: pre-alpha — `cacheblame build` and `cacheblame explain` (v0.2) explain
context-driven cache misses on a developer machine; `cacheblame lint` (v0.1) finds
cache-hostile patterns without building.** See the [roadmap](docs/ROADMAP.md).

## Why

A Docker build that normally takes 2 minutes suddenly takes 15. BuildKit tells you
*which* step was not served from cache, but never *why*: a file that should have
been in `.dockerignore`, a changed build argument, a moved base-image tag, or a CI
cache that was never imported. cacheblame finds the input that changed, the commit
that changed it, and the fix.

## What it looks like

A source file and a coverage report changed since the last build:

```
$ cacheblame build -t myapp .
#1 [internal] load build definition from Dockerfile
…                                        (build progress on stderr)
cache miss at step 5 of 6 (stage stage-0), Dockerfile:5  COPY . .
  compared with the previous build of this target on builder default (2026-12-09 22:16 UTC)

Dockerfile:5  note  CB001  File content changed (likely)
  COPY . . on line 5 missed because the content of 1 file changed: src/main.txt
  docs: https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB001.md

Dockerfile:5  note  CB010  Likely-ignorable path in the build context (likely)
  COPY . . on line 5 also missed because coverage changed (1 file changed); there is no ignore file to exclude it
  fix (dockerignore-append): Create .dockerignore excluding "coverage"
  docs: https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB010.md

re-ran 2 steps in 1 stage (5, 6); estimated loss up to 3s
```

Every cause is also available as versioned JSON with stable cause codes, so
AI coding agents and CI automation can act on it.

## Install

Pre-built binaries for Linux, macOS and Windows (amd64, arm64) are on the
[releases page](https://github.com/omerozkilic/cacheblame/releases).

Homebrew (macOS, Linux):

```bash
brew install omerozkilic/tap/cacheblame
```

Scoop (Windows):

```bash
scoop bucket add omerozkilic https://github.com/omerozkilic/scoop-bucket
scoop install cacheblame
```

The Homebrew and Scoop packages are published from v0.2.0 on.

From source (Go 1.26.8 or newer):

```bash
go install github.com/omerozkilic/cacheblame/cmd/cacheblame@latest
```

```bash
docker run --rm ghcr.io/omerozkilic/cacheblame:latest version
```

### Verify a download

Every release publishes `checksums.txt`, signed keylessly with
[cosign](https://github.com/sigstore/cosign) by the release workflow, and an SBOM
for each archive.

```bash
VERSION=v0.2.0
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/omerozkilic/cacheblame/.github/workflows/release.yml@refs/tags/${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --ignore-missing -c checksums.txt
```

Container images are signed as well:

```bash
cosign verify ghcr.io/omerozkilic/cacheblame:v0.2.0 \
  --certificate-identity "https://github.com/omerozkilic/cacheblame/.github/workflows/release.yml@refs/tags/v0.2.0" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Usage

### Explain a cache miss: `cacheblame build`

```
cacheblame build [flags] [--] <docker buildx build arguments>
```

`build` runs `docker buildx build` with your arguments, re-renders its progress
on stderr and then explains the build's cache misses on stdout: the first step
that missed, why (a cause with a `CBnnn` code), which steps re-ran because of
it and the time they took. Your build is otherwise unchanged: the image, tags,
outputs and buildx's exit status are the same as without cacheblame.

The build is compared with the previous build of the same context, Dockerfile,
target and platform recorded on this machine. The first build has nothing to
compare with: it is recorded and reported with its [`lint`](#cacheblame-lint)
findings, and the next build is explained against it.

```bash
cacheblame build -t myapp .
cacheblame build --format json -- -t myapp --target test . > report.json
```

**Flag placement.** cacheblame's own flags (`--format`, `--fail-on`, `--redact`,
`--store`, `--no-hash-cache`, `--price-per-minute`, `--currency`) come first; everything from the first other
argument, or after `--`, goes to `docker buildx build` unchanged. A cacheblame
flag written after a buildx argument must use `=`: `cacheblame build -t myapp
--format=json .` works, while `cacheblame build -t myapp --format json .` exits
1, because `json` would be taken for the build context.

What `build` cannot analyse yet it still builds, and reports without causes and
without recording: a context from a URL, a Git repository or stdin, `-f -`, and
multi-platform builds. When buildx writes the image to stdout (`-q`, `-o -`, or
a `tar`/`oci` exporter without `dest`), the text report goes to stderr and
`--format json` is rejected before the build starts. With `--no-cache` every
step re-runs by request, so no cause is reported.

### Explain a build that already ran: `cacheblame explain`

```
cacheblame explain [--ref REF] [-f FILE] [CONTEXT] [flags]
```

`explain` reads a build from BuildKit's build history, so the build command
stays unchanged: run `docker buildx build` as usual, then `cacheblame explain`
in the same directory.

```
$ docker buildx build -t myapp .
…
$ cacheblame explain
cache miss at step 3 of 6 (stage stage-0), Dockerfile:3  COPY package.txt ./
  compared with the previous build of this target on builder default (2026-12-09 22:17 UTC)

Dockerfile:3  note  CB001  File content changed (likely)
  COPY package.txt ./ on line 3 missed because the content of 1 file changed: package.txt
  docs: https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB001.md

re-ran 4 steps in 1 stage (3, 4, 5, 6); estimated loss up to 6s
```

- **Which build.** Without `--ref`, `explain` takes the newest build record whose
  context is `CONTEXT`, else the current directory; it inspects up to 20 of the
  builder's newest finished records. `--ref` takes a record id,
  `<builder>/<node>/<id>`, or `^N`, the N-th newest record of the builder
  whatever its context (`^0` is the newest), as `docker buildx history ls` lists
  them.
- **Inputs.** Target, platform, build args and the Dockerfile come from the
  record (`-f` points at the Dockerfile when it moved). The context is read from
  the working tree: `CONTEXT`, else the record's context directory if it
  exists, else `.`. When cacheblame already recorded that build (it ran through
  `cacheblame build` or was explained before), the record is used instead of the
  working tree, so explaining a build again gives the same answer after later
  edits.
- **Retention.** BuildKit keeps a builder's newest 50 build records and every
  record younger than 48 hours. An older build can only be explained when
  cacheblame recorded it; otherwise `explain` exits 1.
- A failed build's record holds no build args, so `explain` of a failed build
  says the analysis is incomplete when the Dockerfile declares `ARG`s.

### Minimum versions

| Component | Minimum |
|---|---|
| `docker buildx` for `build` | v0.13.0 |
| `docker buildx` for `explain` | v0.21.0 (build history commands) |
| Docker builder | any driver; tested with `docker` and `docker-container` (BuildKit v0.35.1) |

`lint` needs neither Docker nor buildx.

### Where data is stored

cacheblame keeps two things on your machine and sends nothing anywhere (there
is no telemetry).

**Build records** (the store), in the state directory:

| OS | Default location |
|---|---|
| Linux and other Unix | `$XDG_STATE_HOME/cacheblame`, else `~/.local/state/cacheblame` |
| macOS | `~/Library/Application Support/cacheblame` (or `$XDG_STATE_HOME/cacheblame` when set) |
| Windows | `%LocalAppData%\cacheblame` |

`--store DIR` (or `file://DIR`, or the `CACHEBLAME_STORE` environment variable)
puts the store elsewhere; `--store none` disables it: no earlier build is read
and nothing is recorded, so every build is reported as having no baseline.

The store holds a random 32-byte digest key (`key`, mode 0600) and one
directory per context, Dockerfile, target and platform, keeping its newest 20
gzip-compressed records; directories unused for 90 days are removed. A record
holds the build's steps and their instructions (with build-arg references as
written, never their values), the context's relative paths, file modes,
sizes and symlink targets, the builder's name and BuildKit version, and keyed
digests (HMAC-SHA256 with that key) of file contents, build
args and other inputs. Build-arg and environment values, their plain hashes,
absolute paths, BuildKit logs and error messages are never stored.

**Hash cache**, in the user cache directory (`$XDG_CACHE_HOME/cacheblame/hashcache`
or `~/.cache/cacheblame/hashcache` on Linux, `~/Library/Caches/cacheblame/hashcache`
on macOS, `%LocalAppData%\cacheblame\hashcache` on Windows): one file per
context directory with the relative path, size, timestamps, inode and SHA-256
of each file, so that a later build reads only the files that changed. Entries
unused for 30 days are dropped. `--no-hash-cache` hashes every file of the
context again (use it if you suspect the cache); deleting the directory is
always safe.

**Redaction.** Reports and records never contain build-arg or environment
values, and credentials (URL user info, tokens, private keys) are always masked.
`--redact auto|on|off` (default `auto`) controls only the re-rendered build
progress on stderr: `on` also masks known build-arg values (four characters or
longer) in progress and build logs and shortens paths and builder endpoints;
`off` shows the progress as buildx would; `auto` is `on` when `CI` is set or
stderr is not a terminal.

### `cacheblame lint`

```
cacheblame lint [CONTEXT] [-f Dockerfile] [--format text|json|sarif|markdown] [--fail-on TERM[,TERM...]]
```

`lint` reads a Dockerfile and its build context and reports patterns that make
the build cache miss more often than it needs to. It needs no Docker daemon and
no build history. `CONTEXT` defaults to the current directory and `-f` to
`CONTEXT/Dockerfile`; `.dockerignore` (or `<Dockerfile>.dockerignore`) is looked
up the way BuildKit does.

Given this Dockerfile, with no `.dockerignore` next to it:

```dockerfile
FROM golang:1.26
WORKDIR /src
COPY . .
RUN go mod download
RUN go build -o /out/app ./cmd/app
```

```
$ cacheblame lint
Dockerfile:1  note  CB502  Unpinned base image
  FROM golang:1.26 is not pinned by digest; the tag can move to a new image and invalidate the cache
  fix (pin-base-image, review required): Pin the image by digest: run docker buildx imagetools inspect golang:1.26 --format '{{json .Manifest.Digest}}' and write the reference as image:tag@sha256:<digest>
  docs: https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB502.md

Dockerfile:3  warning  CB500  Whole build context copied before dependency install
  COPY . . on line 3 precedes 'go mod download' on line 4; any source change reinstalls dependencies
  fix (reorder-copy, review required): Copy only the dependency manifests, install, then copy the rest
  docs: https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB500.md

Dockerfile:3  note  CB501  Missing .dockerignore
  no .dockerignore found; COPY . . on line 3 sends the whole build context
  fix (manual, review required): Create .dockerignore listing files the image does not need
  docs: https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB501.md

3 findings (1 warning, 2 notes) in Dockerfile
```

Build-arg and environment values never appear in the output, not even
Dockerfile defaults: references are shown as written (`golang:${GO_VERSION}`).

### Output formats

`--format` selects the output on stdout:

- `text` (default): the human-readable form above, coloured when stdout is a
  terminal and `NO_COLOR` is not set.
- `json`: the versioned report (`kind: "cacheblame.report"`, `schemaVersion: 1`),
  described by the JSON Schema at
  <https://omerozkilic.github.io/cacheblame/schema/report-v1.json>
  ([ADR-0013](docs/adr/0013-report-schema-v1.md)). Fields and codes are a public
  contract: changes within a `schemaVersion` are additive only.
- `sarif`: SARIF 2.1.0 for GitHub code scanning and other SARIF viewers
  (`lint` only).
- `markdown`: GitHub-flavoured Markdown for job summaries and pull request
  comments. Text that comes from a repository is escaped or put in code spans.

`build` and `explain` reports add `mode`, `build`, `baseline`, `trace`,
`firstMiss`, `failedStep`, `causes`, `consequences` and `estimatedLoss`; the
schema describes each field.

An excerpt of `cacheblame lint --format json` for the example above:

```json
{
  "kind": "cacheblame.report",
  "schemaVersion": 1,
  "command": "lint",
  "status": "findings",
  "inputs": {
    "context": ".",
    "dockerfile": "Dockerfile"
  },
  "summary": {
    "findings": 3,
    "bySeverity": {
      "error": 0,
      "warning": 1,
      "note": 2
    }
  },
  "findings": [
    {
      "code": "CB500",
      "title": "Whole build context copied before dependency install",
      "severity": "warning",
      "confidence": "possible",
      "summary": "COPY . . on line 3 precedes 'go mod download' on line 4; any source change reinstalls dependencies",
      "location": {
        "file": "Dockerfile",
        "line": 3,
        "endLine": 3
      },
      "related": [
        {
          "file": "Dockerfile",
          "line": 4,
          "endLine": 4,
          "role": "invalidated-step"
        }
      ],
      "evidence": {
        "copy": "COPY . .",
        "install": {
          "ecosystem": "go",
          "command": "go mod download"
        },
        "manifests": [
          "go.mod"
        ]
      },
      "fix": {
        "kind": "reorder-copy",
        "safe": false,
        "description": "Copy only the dependency manifests, install, then copy the rest",
        "edits": [
          {
            "file": "Dockerfile",
            "startLine": 3,
            "endLine": 3,
            "replacement": [
              "COPY go.mod ./",
              "RUN go mod download",
              "COPY . ."
            ]
          },
          {
            "file": "Dockerfile",
            "startLine": 4,
            "endLine": 4,
            "replacement": []
          }
        ]
      },
      "docs": "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/CB500.md"
    }
  ]
}
```

Every code (CB010, CB500–CB503) has a page in [docs/codes/](docs/codes/README.md)
explaining the cause, its `evidence` fields, the fix and known false positives.

### What a miss costs: `--price-per-minute`

`build` and `explain` show how long the re-run steps took. With a runner price
they show the money too, as an upper bound like the time:

```bash
cacheblame explain --price-per-minute 0.008 --currency USD
# re-ran 3 steps in 2 stages (5, 6, 8); estimated loss up to 1m30s (up to 0.012 USD at 0.008 USD per minute)
```

The JSON report gets `estimatedLoss.cost` (`amount`, `currency`,
`pricePerMinute`). The currency is only a label; nothing is converted.

### Failing a pipeline: `--fail-on` and exit codes

By default findings and causes are reported and the run exits 0. `--fail-on`
makes them fail the run; it takes comma-separated terms and can be repeated. In
`build` and `explain` it applies to causes as well as findings:

| Term | Fails when |
|---|---|
| `never` | never (default) |
| `any` | there is at least one finding or cause |
| `severity:<note\|warning\|error>` | a finding or cause has this severity or a higher one |
| `code:CBnnn` | a finding or cause has this code |
| `unknown` | a CB900 cause (cache miss whose cause was not determined) is reported (`build`, `explain`) |
| `miss-before-step:N` | the first cache miss is at a step earlier than N (`build`, `explain`) |

```bash
cacheblame lint --fail-on severity:warning
cacheblame lint --fail-on code:CB500,code:CB501
cacheblame build --fail-on code:CB010 -- -t myapp .
```

Exit codes ([ADR-0014](docs/adr/0014-cli-conventions.md),
[ADR-0017](docs/adr/0017-cli-conventions-for-build-and-explain.md)):

| Exit code | Meaning |
|---|---|
| `0` | the command ran and nothing violates `--fail-on` |
| `1` | cacheblame error: missing, unreadable or unparsable Dockerfile, bad flag or `--fail-on` term, `docker` or `docker buildx` missing or too old, Docker daemon unreachable, a build that failed before it started, a build record that is neither in the history nor stored, internal error; stdout is empty |
| `2` | at least one finding or cause violates `--fail-on`; the report is still printed |
| `3` | only `unknown` matched: the violations are CB900 causes (`build`, `explain`) |
| `4` | the build failed (`build`, or `explain` of a failed build); the report is still printed and names the failed step |
| `130`, `143` | interrupted by SIGINT or SIGTERM (`build`); nothing is reported or recorded |

When several apply, the first of 4, 2, 3 wins. stdout carries only the requested
report; progress, errors and the `--fail-on` message go to stderr, so
`cacheblame build --format json -- -t myapp . > report.json` is safe to parse.

### GitHub code scanning

Upload the SARIF output so findings appear as code-scanning alerts on the
Dockerfile lines:

```yaml
name: cacheblame

on:
  push:
    branches: [main]
  pull_request:

permissions:
  contents: read

jobs:
  lint:
    runs-on: ubuntu-latest
    permissions:
      security-events: write
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version: stable
      - run: go install github.com/omerozkilic/cacheblame/cmd/cacheblame@latest
      - run: cacheblame lint --format sarif > cacheblame.sarif
      - uses: github/codeql-action/upload-sarif@915412ff23e8b7659517e607487dbeae018f2934 # v4.39.5
        with:
          sarif_file: cacheblame.sarif
          category: cacheblame
```

Keep the default `--fail-on never` in this job so the upload step always runs;
the alerts carry the findings.

## Learn more

- [Vision](docs/VISION.md) · [Architecture](docs/ARCHITECTURE.md) · [Roadmap](docs/ROADMAP.md) · [Decision records](docs/adr/) · [Codes](docs/codes/README.md)

## Contributing

Contributions are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Apache License 2.0 — see [LICENSE](LICENSE) and [NOTICE](NOTICE).
