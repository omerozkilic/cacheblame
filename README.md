# cacheblame

> Explain why your Docker build cache missed — in a sentence a human can read and a schema an agent can act on.

[![CI](https://github.com/omerozkilic/cacheblame/actions/workflows/ci.yml/badge.svg)](https://github.com/omerozkilic/cacheblame/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/omerozkilic/cacheblame/badge)](https://securityscorecards.dev/viewer/?uri=github.com/omerozkilic/cacheblame)
[![Release](https://img.shields.io/github/v/release/omerozkilic/cacheblame?include_prereleases&sort=semver)](https://github.com/omerozkilic/cacheblame/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/omerozkilic/cacheblame.svg)](https://pkg.go.dev/github.com/omerozkilic/cacheblame)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**Status: pre-alpha — `cacheblame lint` (v0.1) finds cache-hostile patterns without
building; build analysis arrives in later releases.** See the [roadmap](docs/ROADMAP.md).

## Why

A Docker build that normally takes 2 minutes suddenly takes 15. BuildKit tells you
*which* step was not served from cache, but never *why*: a file that should have
been in `.dockerignore`, a changed build argument, a moved base-image tag, or a CI
cache that was never imported. cacheblame finds the input that changed, the commit
that changed it, and the fix.

## What it will look like

```
$ cacheblame build -t myapp .
✗ Cache missed at step 7/12:  COPY . /app
  Cause CB001: 3 files in the build context changed
    • coverage/report.html   ← likely belongs in .dockerignore (CB010)
    • src/main.go
    • .git/index             ← the .git directory is part of the context (CB010)
  Steps 8–12 reran as a consequence (~6m40s lost)
  Introduced by: a1b2c3d (PR #482)
```

Every finding is also available as versioned JSON with stable cause codes, so
AI coding agents and CI automation can act on it.

## Install

> v0.0.x releases only provide `cacheblame version`; `cacheblame lint` ships with v0.1.

Pre-built binaries for Linux, macOS and Windows (amd64, arm64) are on the
[releases page](https://github.com/omerozkilic/cacheblame/releases).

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
VERSION=v0.0.1
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/omerozkilic/cacheblame/.github/workflows/release.yml@refs/tags/${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --ignore-missing -c checksums.txt
```

Container images are signed as well:

```bash
cosign verify ghcr.io/omerozkilic/cacheblame:v0.0.1 \
  --certificate-identity "https://github.com/omerozkilic/cacheblame/.github/workflows/release.yml@refs/tags/v0.0.1" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Usage

### `cacheblame lint`

```
cacheblame lint [CONTEXT] [-f Dockerfile] [--format text|json|sarif] [--fail-on TERM[,TERM...]]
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
- `sarif`: SARIF 2.1.0 for GitHub code scanning and other SARIF viewers.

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

### Failing a pipeline: `--fail-on` and exit codes

By default `lint` reports findings and exits 0. `--fail-on` makes findings fail
the run; it takes comma-separated terms and can be repeated:

| Term | Fails when |
|---|---|
| `never` | never (default) |
| `any` | there is at least one finding |
| `severity:<note\|warning\|error>` | a finding has this severity or a higher one |
| `code:CBnnn` | a finding has this code |

```bash
cacheblame lint --fail-on severity:warning
cacheblame lint --fail-on code:CB500,code:CB501
```

Exit codes ([ADR-0014](docs/adr/0014-cli-conventions.md)):

| Exit code | Meaning |
|---|---|
| `0` | `lint` ran and no finding violates `--fail-on` |
| `1` | cacheblame error: missing, unreadable or unparsable Dockerfile, bad flag or `--fail-on` term, internal error; stdout is empty |
| `2` | at least one finding violates `--fail-on`; the report is still printed |

stdout carries only the requested report; errors and the `--fail-on` message go
to stderr, so `cacheblame lint --format json > report.json` is safe to parse.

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
